package core_test

import (
	"errors"
	"testing"

	"github.com/qubeekio/micro/core"
)

func TestBatchReads(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := openSDK(t)
	a := mutate(t, ctx, r, "create", core.Record{}, core.Data{"slug": "old", "note": "hidden"})
	a = mutate(t, ctx, r, "publish", a, nil)
	mutate(t, ctx, r, "patch", a, core.Data{"slug": "new"})
	b := mutate(t, ctx, r, "create", core.Record{}, core.Data{"slug": "draft"})
	c := mutate(t, ctx, r, "create", core.Record{}, core.Data{"slug": "last"})
	mutate(t, ctx, r, "publish", c, nil)
	ids := []int64{a.ID, b.ID, c.ID, a.ID, 999}
	got, err := r.Public().GetMany(ctx, "posts", ids)
	if err != nil || len(got) != 2 || got[a.ID].Data["note"] != nil || got[a.ID].Data["slug"] != "old" {
		t.Fatal(got, err)
	}
	drafts, err := r.Trusted().GetMany(ctx, "posts", ids)
	if err != nil || len(drafts) != 3 || drafts[a.ID].Data["slug"] != "new" {
		t.Fatal(drafts, err)
	}
	if _, err := r.Public().Lookup(ctx, "posts", "slug", "new"); !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := r.Trusted().Lookup(ctx, "posts", "slug", "old"); !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
	fr := core.WithLocale(ctx, "fr")
	rec, err := r.Public().Lookup(fr, "posts", "slug", "old")
	if err != nil || rec.ID != a.ID || rec.Locale != "en" {
		t.Fatal(rec, err)
	}
	ref := core.Ref{Collection: "posts", ID: a.ID}
	resolved, err := r.Public().Resolve(fr, []core.Ref{ref, ref, {Collection: "posts", ID: b.ID}})
	if err != nil || len(resolved) != 1 || resolved[ref].Revision != 2 {
		t.Fatal(resolved, err)
	}
	page, err := r.Public().Scan(ctx, "posts", core.ScanOptions{Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Next != a.ID {
		t.Fatal(page, err)
	}
	page, err = r.Public().Scan(ctx, "posts", core.ScanOptions{Limit: 1, AfterID: page.Next})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != c.ID || page.Next != 0 {
		t.Fatal(page, err)
	}
	for _, bad := range [][]int64{{0}, {-1}, make([]int64, 4097)} {
		if _, err := r.Public().GetMany(ctx, "posts", bad); !errors.Is(err, core.ErrInvalid) {
			t.Fatal(err)
		}
	}
}
