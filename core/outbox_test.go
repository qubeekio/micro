package core_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/qubeekio/micro/core"
)

func TestOutboxRestart(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := relationConfig(t)
	old, err := core.Open(cfg, core.Extension{})
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	opt := core.WithOutbox(core.OutboxConfig{RetryDelay: time.Hour})
	open := func() *core.Runtime {
		r, err := core.OpenWith(cfg, opt)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	if _, err := old.Write(ctx, core.Mutation{Actor: "editor", Action: "create", Collection: "authors", Data: core.Data{"name": "stale"}}); !errors.Is(err, core.ErrConflict) {
		t.Fatal(err)
	}
	if other, err := core.Open(cfg, core.Extension{}); err == nil {
		other.Close()
		t.Fatal("disabled writer reopened")
	}
	subscribe := func(name string) *core.Subscription {
		sub, err := r.Subscribe(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return sub
	}
	search := subscribe("search")
	web := subscribe("webhooks")
	a := author(t, r, "one", true)
	var failed core.Event
	ok, err := search.ProcessNext(ctx, func(ctx context.Context, e core.Event) error {
		if _, err := r.Public().Get(ctx, "authors", e.RecordID); err != nil {
			t.Fatal(err)
		}
		failed = e
		return core.ErrUnavailable
	})
	if !ok || !errors.Is(err, core.ErrUnavailable) || failed.ID == 0 || failed.RecordID != a.ID || failed.Action != "create" {
		t.Fatal(ok, err, failed)
	}
	if ok, err := search.ProcessNext(ctx, func(context.Context, core.Event) error { return nil }); ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := web.ProcessNext(ctx, func(_ context.Context, e core.Event) error {
		if e != failed {
			t.Fatal(e)
		}
		return nil
	}); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = open()
	defer r.Close()
	search = subscribe("search")
	if n, err := search.Pending(ctx); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if err := search.Retry(ctx); err != nil {
		t.Fatal(err)
	}
	var events []core.Event
	for {
		ok, err := search.ProcessNext(ctx, func(_ context.Context, e core.Event) error { events = append(events, e); return nil })
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	if len(events) != 2 || events[0] != failed || events[1].ID <= failed.ID || events[1].CurrentLive != 2 || events[1].PreviousHead != 1 {
		t.Fatal(events)
	}
	if n, err := subscribe("webhooks").Pending(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestOutboxRollbackAndTranslations(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	reject := true
	r := openSDK(t, core.WithOutbox(core.OutboxConfig{}), core.WithPolicy(func(context.Context, *core.WriteView, core.Change) error {
		if reject {
			return core.ErrForbidden
		}
		return nil
	}))
	sub, err := r.Subscribe(ctx, "search")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write(ctx, core.Mutation{Actor: "editor", Action: "create", Collection: "posts", Data: core.Data{"slug": "one"}}); !errors.Is(err, core.ErrForbidden) {
		t.Fatal(err)
	}
	if n, err := sub.Pending(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	reject = false
	post := mutate(t, ctx, r, "create", core.Record{}, core.Data{"slug": "one"})
	fr := core.WithLocale(ctx, "fr")
	translated := mutate(t, fr, r, "translate", post, core.Data{"title": "bonjour"})
	mutate(t, fr, r, "publish", translated, nil)
	mutate(t, ctx, r, "delete", post, nil)
	var events []core.Event
	for {
		ok, err := sub.ProcessNext(ctx, func(_ context.Context, e core.Event) error { events = append(events, e); return nil })
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
	}
	if len(events) != 5 || events[3].PreviousLive != 2 || events[3].Locale != "fr" || events[3].Action != "delete" || events[4].Locale != "en" || events[4].Action != "delete" {
		t.Fatal(events)
	}
}
