package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func TestManifestFencesStaleWriter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		before, after core.Field
		value         any
	}{
		{"added field", core.Field{}, core.Field{Type: "string", Required: true}, "important"},
		{"new constraint", core.Field{Type: "string"}, core.Field{Type: "string", Required: true}, "important"},
		{"nested addition", core.Field{Type: "repeater", Fields: map[string]core.Field{"a": {Type: "string"}}},
			core.Field{Type: "repeater", Fields: map[string]core.Field{"a": {Type: "string"}, "b": {Type: "string"}}},
			[]any{core.Data{"a": "first", "b": "important"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "posts.db")
			open := func(body core.Field) *Store {
				fields := map[string]core.Field{"title": {Type: "string"}}
				if body.Type != "" {
					fields["body"] = body
				}
				s, err := Open(path, core.Schema{"posts": {Fields: fields}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.Close() })
				return s
			}
			old := open(tc.before)
			current := open(tc.after)
			r := write(t, current, "create", core.Record{}, 0, core.Data{"title": "original", "body": tc.value})
			if _, err := old.Write(t.Context(), "editor", "patch", "posts", r.ID, r.Revision, 0, core.Data{"title": "stale"}); !errors.Is(err, core.ErrConflict) {
				t.Fatalf("stale patch with current revision: %v", err)
			}
			got, err := current.Get(t.Context(), "posts", r.ID, false)
			if err != nil || got.Revision != r.Revision || got.Data["title"] != "original" || got.Data["body"] == nil {
				t.Fatalf("stale write changed head: %+v, %v", got, err)
			}
			r = write(t, current, "patch", r, 0, core.Data{"title": "valid"})
			// A deliberate rollback also fences the previously active writer.
			open(tc.before)
			if _, err := current.Write(t.Context(), "editor", "patch", "posts", r.ID, r.Revision, 0, core.Data{"title": "stale"}); !errors.Is(err, core.ErrConflict) {
				t.Fatalf("stale patch after rollback: %v", err)
			}
		})
	}
}

func TestManifestUpgradeFromLegacySignature(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "existing.db")
	s := openTest(t, "sqlite", path)
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "live"})
	r = write(t, s, "publish", r, 0, nil)
	r = write(t, s, "patch", r, 0, core.Data{"slug": "draft"})
	// Prior binaries compare this exact manifest, with only the unique field names.
	legacy := contentManifest{Collection: "posts", UniqueFields: "slug"}
	if err := s.db.Model(&legacy).Update("unique_fields", legacy.UniqueFields).Error; err != nil {
		t.Fatal(err)
	}
	current := openTest(t, "sqlite", path)
	var active contentManifest
	if err := current.db.Where("collection=?", "posts").Take(&active).Error; err != nil {
		t.Fatal(err)
	}
	if active == legacy {
		t.Fatal("legacy writers would still accept this manifest")
	}
	for _, public := range []bool{false, true} {
		slug := "draft"
		if public {
			slug = "live"
		}
		got, err := current.Get(t.Context(), "posts", r.ID, public)
		if err != nil || got.Data["slug"] != slug {
			t.Fatalf("lost %s snapshot: %+v, %v", slug, got, err)
		}
		if _, err := current.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": slug}); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("lost %s reservation: %v", slug, err)
		}
	}
	write(t, current, "patch", r, 0, core.Data{"title": "updated"})
}
