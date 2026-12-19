package core_test

import (
	"context"
	"errors"
	"testing"

	"github.com/qubeekio/micro/core"
)

func TestTransactionPolicy(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	var changes []core.Change
	reject := false
	policy := func(ctx context.Context, v *core.WriteView, c core.Change) error {
		changes = append(changes, c)
		got, err := v.Revision(ctx, c.Collection, c.ID, c.Revision)
		if err != nil || got.Action != c.Action {
			t.Fatalf("read own write: %+v %v", got, err)
		}
		if c.After.Head != nil {
			c.After.Head.Data["note"] = "ignored"
		}
		if reject {
			return core.ErrForbidden
		}
		return nil
	}
	ext := core.Extension{BeforeWrite: func(_ context.Context, m core.Mutation) error {
		if m.Action == "create" {
			m.Data["note"] = "prepared"
		}
		return nil
	}}
	r := openSDK(t, core.WithExtension(ext), core.WithPolicy(policy))
	draft := mutate(t, ctx, r, "create", core.Record{}, core.Data{"slug": "original"})
	if changes[0].Before.Head != nil || changes[0].After.Live != nil || draft.Data["note"] != "prepared" {
		t.Fatal(changes, draft)
	}
	live := mutate(t, ctx, r, "publish", draft, nil)
	if changes[1].After.Live.Data["note"] != "prepared" {
		t.Fatal(changes)
	}
	reject = true
	_, err := r.Write(ctx, core.Mutation{Actor: "editor", Action: "patch", Collection: "posts", ID: live.ID, Revision: live.Revision, Data: core.Data{"slug": "rejected"}})
	if !errors.Is(err, core.ErrForbidden) {
		t.Fatal(err)
	}
	patch := changes[2]
	if patch.Before.Head.Revision != 2 || patch.Before.Live.Revision != 2 || patch.After.Head.Revision != 3 || patch.After.Live.Revision != 2 {
		t.Fatal(patch)
	}
	if _, err := r.Trusted().Revision(ctx, "posts", live.ID, 3); !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
	reject = false
	mutate(t, ctx, r, "create", core.Record{}, core.Data{"slug": "rejected"})
	fr := core.WithLocale(ctx, "fr")
	mutate(t, fr, r, "translate", live, core.Data{"title": "bonjour"})
	if c := changes[4]; c.Before.Live != nil || c.After.Live != nil || c.Locale != "fr" || c.ID != live.ID {
		t.Fatal(c)
	}
	off := mutate(t, ctx, r, "unpublish", live, nil)
	if c := changes[5]; c.Before.Live == nil || c.After.Live != nil {
		t.Fatal(c)
	}
	deleted := mutate(t, ctx, r, "delete", off, nil)
	if changes[6].After.Head != nil {
		t.Fatal(changes[6])
	}
	_, err = r.Write(ctx, core.Mutation{Actor: "editor", Action: "restore", Collection: "posts", ID: live.ID, Revision: deleted.Revision, Target: 2})
	if err != nil || changes[7].Before.Head != nil || changes[7].After.Live != nil || changes[7].Target != 2 {
		t.Fatal(changes, err)
	}
}
