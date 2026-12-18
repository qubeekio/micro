package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func TestReopenUnique(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "unique.db")
	original := schema()
	original["posts"].Fields["slug"] = core.Field{Type: "string"}
	s, err := Open(path, original)
	if err != nil {
		t.Fatal(err)
	}
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "live"})
	r = write(t, s, "publish", r, 0, nil)
	write(t, s, "patch", r, 0, core.Data{"slug": "draft"})
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, "sqlite", path)
	for _, value := range []string{"live", "draft"} {
		if _, err = reopened.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": value}); !errors.Is(err, core.ErrConflict) {
			t.Errorf("duplicate %s after reopen: %v", value, err)
		}
	}
}

func TestEditorRestoreAndConditionalVisibility(t *testing.T) {
	t.Parallel()
	c := schema()
	c["posts"].Fields["title"] = core.Field{Type: "string", PublicWhen: "active"}
	posts := c["posts"]
	posts.Search = []string{"title"}
	c["posts"] = posts
	s, err := Open(":memory:", c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "first", "active": true, "title": "earlier"})
	r = write(t, s, "patch", r, 0, core.Data{"slug": "second", "active": false, "title": "hidden"})
	r = write(t, s, "publish", r, 0, nil)
	draft := write(t, s, "restore", r, 1, nil)
	if draft.Published || draft.Data["slug"] != "first" {
		t.Fatal("wrong restore draft")
	}
	live, err := s.Get(t.Context(), "posts", r.ID, true)
	if err != nil || live.Revision != r.Revision || live.Data["slug"] != "second" {
		t.Fatalf("restore changed live revision: %v", err)
	}
	if _, ok := live.Data["title"]; ok {
		t.Error("conditional title exposed")
	}
	p, err := s.List(t.Context(), "posts", core.Query{Q: "hidden"}, true)
	if err != nil || p.Total != 0 {
		t.Errorf("conditional title searchable: %v", err)
	}
	write(t, s, "publish", draft, 0, nil)
	p, err = s.List(t.Context(), "posts", core.Query{Q: "earlier"}, true)
	if err != nil || p.Total != 1 {
		t.Errorf("visible conditional title not searchable: %v", err)
	}
}

func TestManifestConflictRollback(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "rollback.db")
	s := openTest(t, "sqlite", path)
	for _, slug := range []string{"a", "b"} {
		write(t, s, "create", core.Record{}, 0, core.Data{"slug": slug, "secret": "same"})
	}
	changed := schema()
	changed["posts"].Fields["secret"] = core.Field{Type: "string", Unique: true, Private: true}
	if wrong, err := Open(path, changed); !errors.Is(err, core.ErrConflict) {
		if wrong != nil {
			wrong.Close()
		}
		t.Fatalf("duplicate on reopen: %v", err)
	}
	if _, err := s.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": "a"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("lost earlier key: %v", err)
	}
	write(t, s, "create", core.Record{}, 0, core.Data{"slug": "c"})
	changed["posts"].Fields["secret"] = core.Field{Type: "string", Private: true}
	changed["posts"].Fields["slug"] = core.Field{Type: "string"}
	updated, err := Open(path, changed)
	if err != nil {
		t.Fatal(err)
	}
	defer updated.Close()
	if _, err := s.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": "different"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("stale writer: %v", err)
	}
	write(t, updated, "create", core.Record{}, 0, core.Data{"slug": "a"})
}
