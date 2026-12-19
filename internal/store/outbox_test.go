package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/qubeekio/micro/internal/core"
)

func TestOutboxDefaultsAndLegacyFence(t *testing.T) {
	t.Parallel()
	testOutboxDialect(t, "sqlite", ":memory:")
}

func testOutboxDialect(t *testing.T, driver, dsn string) {
	t.Helper()
	ctx := t.Context()
	sc := schema()
	sc["posts"].Fields["next"] = core.Field{Type: "relation:posts"}
	s, err := OpenWith(driver, dsn, sc, Options{Outbox: &OutboxConfig{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.db.Where("collection=?", "posts").Delete(&contentManifest{}).Error; err == nil {
		t.Fatal("legacy manifest replacement was allowed")
	}
	sub, err := s.Subscribe(ctx, "search")
	if err != nil {
		t.Fatal(err)
	}
	a := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "projection-target"})
	a = write(t, s, "publish", a, 0, nil)
	b := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "projection-source", "next": a.ID})
	b = write(t, s, "publish", b, 0, nil)
	rows, err := s.GetMany(ctx, "posts", []int64{a.ID, b.ID}, true)
	if err != nil || len(rows) != 2 || rows[b.ID].Data["next"] != float64(a.ID) {
		t.Fatal(rows, err)
	}
	edges, err := s.Edges(ctx, []Ref{{"posts", a.ID}}, RelationQuery{}, true, true)
	if err != nil || len(edges) != 1 || edges[0].Source.ID != b.ID {
		t.Fatal(edges, err)
	}
	if err := s.View(ctx, func(v *Store) error {
		got, err := v.Lookup(ctx, "posts", "slug", "projection-source", true)
		if err != nil || got.ID != b.ID {
			t.Fatal(got, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildRelations(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, err := sub.ProcessNext(ctx, func(ctx context.Context, e Event) error {
		if e.RecordID != a.ID || e.Action != "create" {
			t.Fatal(e)
		}
		return ctx.Err()
	}); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if n, err := sub.Pending(ctx); err != nil || n != 3 {
		t.Fatal(n, err)
	}
}

func TestDeliveryLease(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := OpenWith("sqlite", ":memory:", schema(), Options{Outbox: &OutboxConfig{Lease: time.Minute, RetryDelay: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sub, err := s.Subscribe(ctx, "search")
	if err != nil {
		t.Fatal(err)
	}
	write(t, s, "create", core.Record{}, 0, core.Data{"slug": "one"})
	ok, err := sub.ProcessNext(ctx, func(ctx context.Context, e Event) error {
		if claimed, err := sub.ProcessNext(ctx, func(context.Context, Event) error { return nil }); err != nil || claimed {
			t.Fatal(claimed, err)
		}
		// Simulate process suspension and another worker reclaiming the expired lease.
		if err := s.db.Exec("UPDATE outbox_deliveries SET lease_until=0 WHERE generation=?", e.ID).Error; err != nil {
			t.Fatal(err)
		}
		claimed, err := sub.ProcessNext(ctx, func(_ context.Context, again Event) error {
			if e != again {
				t.Fatal(e, again)
			}
			return core.ErrUnavailable
		})
		if !claimed || !errors.Is(err, core.ErrUnavailable) {
			t.Fatal(claimed, err)
		}
		return nil
	})
	if !ok || !errors.Is(err, core.ErrConflict) {
		t.Fatal(ok, err)
	}
	if n, err := sub.Pending(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestDeliveryFailureRollsBackWrite(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := OpenWith("sqlite", ":memory:", schema(), Options{Outbox: &OutboxConfig{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Subscribe(ctx, "search"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Exec(`CREATE TRIGGER reject_outbox BEFORE INSERT ON outbox_deliveries BEGIN SELECT RAISE(ABORT,'full'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(ctx, "editor", "create", "posts", 0, 0, 0, core.Data{"slug": "one"}); err == nil {
		t.Fatal("write committed without delivery")
	}
	page, err := s.List(ctx, "posts", core.Query{}, false)
	if err != nil || page.Total != 0 {
		t.Fatal(page, err)
	}
}

func BenchmarkOutboxWrite(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		b.Run(fmt.Sprint(enabled), func(b *testing.B) {
			opts := Options{}
			if enabled {
				opts.Outbox = &OutboxConfig{}
			}
			s, err := OpenWith("sqlite", ":memory:", schema(), opts)
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			if enabled {
				if _, err := s.Subscribe(b.Context(), "search"); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				i++
				if _, err := s.Write(b.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": fmt.Sprint(i)}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
