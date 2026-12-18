package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func schema() core.Schema {
	return core.Schema{"posts": {Name: "posts", Fields: map[string]core.Field{
		"slug": {Type: "string", Required: true, Unique: true}, "title": {Type: "markdown"}, "secret": {Type: "string", Private: true}, "tags": {Type: "strings"}, "rank": {Type: "integer"}, "active": {Type: "boolean"}, "date": {Type: "date"}, "meta": {Type: "json"},
	}, Search: []string{"title", "tags"}, Filters: []string{"tags", "slug", "rank", "active", "date"}, Sort: []string{"rank", "slug"}, DefaultSort: "-rank"}}
}

func openTest(t *testing.T, driver, dsn string) *Store {
	t.Helper()
	s, err := OpenDSN(driver, dsn, schema())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestSQLite(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "store.db")
	s := openTest(t, "sqlite", path)
	lifecycle(t, s)
	queries(t, s)
	concurrent(t, s, openTest(t, "sqlite", path))
}

func write(t *testing.T, s *Store, action string, r core.Record, target int64, data core.Data) core.Record {
	t.Helper()
	out, err := s.Write(t.Context(), "editor", action, "posts", r.ID, r.Revision, target, data)
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	if out.Revision != r.Revision+1 {
		t.Fatalf("%s revision: %d", action, out.Revision)
	}
	return out
}

func lifecycle(t *testing.T, s *Store) {
	ctx := t.Context()
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "old", "secret": "hidden"})
	if _, err := s.Get(ctx, "posts", r.ID, true); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("public draft: %v", err)
	}
	r = write(t, s, "publish", r, 0, nil)
	r = write(t, s, "patch", r, 0, core.Data{"slug": "new"})
	if r.Published || r.Data["secret"] != "hidden" {
		t.Fatal("patch did not merge into draft")
	}
	for _, slug := range []string{"old", "new"} {
		if _, err := s.Write(ctx, "editor", "create", "posts", 0, 0, 0, core.Data{"slug": slug}); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("duplicate %s: %v", slug, err)
		}
	}
	live, err := s.Get(ctx, "posts", r.ID, true)
	if err != nil || live.Data["slug"] != "old" || live.Revision != 2 || !live.Published || live.Actor != "" || live.Action != "" || live.Data["secret"] != nil {
		t.Fatalf("public snapshot: %+v %v", live, err)
	}
	for _, action := range []string{"patch", "publish", "unpublish", "delete", "restore"} {
		var data core.Data
		var target int64
		if action == "patch" {
			data = core.Data{"title": "rejected"}
		}
		if action == "restore" {
			target = 1
		}
		if _, err := s.Write(ctx, "editor", action, "posts", r.ID, 2, target, data); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("stale %s: %v", action, err)
		}
	}
	if _, err = s.Write(ctx, "editor", "patch", "posts", r.ID, 3, 0, core.Data{"slug": nil}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("invalid patch: %v", err)
	}
	r = write(t, s, "unpublish", r, 0, nil)
	if _, err = s.Get(ctx, "posts", r.ID, true); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unpublished: %v", err)
	}
	r = write(t, s, "delete", r, 0, nil)
	if _, err = s.Get(ctx, "posts", r.ID, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	r = write(t, s, "restore", r, 1, nil)
	if r.Published || r.Data["slug"] != "old" {
		t.Fatal("restore did not produce historical draft")
	}
	h, err := s.History(ctx, "posts", r.ID)
	if err != nil || len(h) != 6 || h[0].Actor != "editor" || h[1].Action != "delete" || h[5].Action != "create" {
		t.Fatalf("history: %+v %v", h, err)
	}
}

func queries(t *testing.T, s *Store) {
	ctx := t.Context()
	for i, slug := range []string{"first", "second"} {
		r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": slug, "title": "Ёжик", "tags": []string{"go", "sql", "R&D", `say "hi"`}, "date": "2026-01-03", "active": true, "rank": 2 + i*8, "secret": "hidden", "meta": map[string]any{"a": 1}})
		write(t, s, "publish", r, 0, nil)
	}
	for term, want := range map[string]int{"r&d": 2, `say "hi"`: 2, `go","sql`: 0} {
		page, err := s.List(ctx, "posts", core.Query{Q: term}, true)
		if err != nil || page.Total != want {
			t.Fatalf("array search %q: total %d, want %d, err %v", term, page.Total, want, err)
		}
	}
	q := core.Query{Q: "ёЖ", Filter: map[string]string{"tags": "go", "active": "true"}, Limit: 1}
	for i, want := range []string{"second", "first"} {
		q.Offset = i
		p, err := s.List(ctx, "posts", q, true)
		if err != nil || p.Total != 2 || len(p.Items) != 1 || p.Items[0].Data["slug"] != want || p.Items[0].Data["secret"] != nil {
			t.Fatalf("list: %+v %v", p, err)
		}
	}
	// Exceed MySQL TEXT's 64 KiB limit and exercise four-byte Unicode.
	body := strings.Repeat("🧩", 17000)
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "Blank", "title": body})
	write(t, s, "publish", r, 0, nil)
	for sort, want := range map[string][]string{"rank": {"first", "second", "Blank"}, "-rank": {"second", "first", "Blank"}, "slug": {"Blank", "first", "second"}} {
		p, err := s.List(ctx, "posts", core.Query{Sort: sort}, true)
		if err != nil || len(p.Items) != len(want) {
			t.Fatalf("sort %s: %v, %d items", sort, err, len(p.Items))
		}
		for i, slug := range want {
			if p.Items[i].Data["slug"] != slug || slug == "Blank" && p.Items[i].Data["title"] != body {
				t.Fatalf("sort %s: expected %s at %d with intact data", sort, slug, i)
			}
		}
	}
	for _, q := range []core.Query{{Q: "hidden"}, {Filter: map[string]string{"tags": "g"}}} {
		p, err := s.List(ctx, "posts", q, true)
		if err != nil || p.Total != 0 {
			t.Fatalf("unexpected match: %+v %v", p, err)
		}
	}
	for _, q := range []core.Query{{Limit: 101}, {Limit: -1}, {Offset: -1}, {Sort: "--rank"}, {Sort: "slug DESC"}, {Filter: map[string]string{"secret": "hidden"}}, {Filter: map[string]string{"active": "1"}}, {Filter: map[string]string{"date": "2026-02-31"}}, {Filter: map[string]string{"rank": "3.5"}}} {
		if _, err := s.List(ctx, "posts", q, true); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("accepted %+v: %v", q, err)
		}
	}
}

func concurrent(t *testing.T, a, b *Store) {
	ctx := t.Context()
	r := write(t, a, "create", core.Record{}, 0, core.Data{"slug": "race"})
	for _, action := range []string{"patch", "create"} {
		start := make(chan struct{})
		results := make(chan error, 8)
		if action == "create" {
			r = core.Record{}
		}
		for i := range cap(results) {
			go func(s *Store) {
				<-start
				_, err := s.Write(ctx, "worker", action, "posts", r.ID, r.Revision, 0, core.Data{"slug": "race-" + action})
				results <- err
			}([]*Store{a, b}[i%2])
		}
		close(start)
		success := 0
		for range cap(results) {
			err := <-results
			if err == nil {
				success++
			} else if !errors.Is(err, core.ErrConflict) {
				t.Errorf("%s race: %v", action, err)
			}
		}
		if success != 1 {
			t.Fatalf("%s: %d successes", action, success)
		}
	}
}
