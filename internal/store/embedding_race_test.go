package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func TestConcurrentRelationAndSubscription(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := filepath.Join(t.TempDir(), "concurrent.db") + "?_journal_mode=WAL&_busy_timeout=5000"
	sc := schema()
	sc["posts"].Fields["next"] = core.Field{Type: "relation:posts"}
	open := func() *Store {
		s, err := OpenWith("sqlite", dsn, sc, Options{Outbox: &OutboxConfig{}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	a, b := open(), open()
	for i := range 10 {
		target := write(t, a, "create", core.Record{}, 0, core.Data{"slug": fmt.Sprintf("target%d", i)})
		start := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			<-start
			_, err := b.Write(ctx, "admin", "delete", "posts", target.ID, target.Revision, 0, nil)
			done <- err
		}()
		close(start)
		_, linkErr := a.Write(ctx, "editor", "create", "posts", 0, 0, 0, core.Data{"slug": fmt.Sprintf("source%d", i), "next": target.ID})
		deleteErr := <-done
		if !(linkErr == nil && errors.Is(deleteErr, core.ErrConflict) || deleteErr == nil && errors.Is(linkErr, core.ErrInvalid)) {
			t.Fatalf("link=%v delete=%v", linkErr, deleteErr)
		}
	}
	// A concurrent publication must be visible either in the initial snapshot
	// or in the queue, even when the writer wins the registration race.
	draft := write(t, a, "create", core.Record{}, 0, core.Data{"slug": "pending"})
	done := make(chan error, 1)
	go func() {
		_, err := b.Write(ctx, "admin", "publish", "posts", draft.ID, draft.Revision, 0, nil)
		done <- err
	}()
	sub, err := a.Subscribe(ctx, "bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := a.Get(ctx, "posts", draft.ID, true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	processed, err := sub.ProcessNext(ctx, func(_ context.Context, e Event) error {
		if e.RecordID != draft.ID || e.Action != "publish" {
			t.Fatal(e)
		}
		return nil
	})
	if err != nil || readErr != nil && (!errors.Is(readErr, core.ErrNotFound) || !processed) {
		t.Fatal(readErr, processed, err)
	}
}
