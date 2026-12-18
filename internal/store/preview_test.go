package store

import (
	"errors"
	"reflect"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func TestPreviewExactRevision(t *testing.T) {
	t.Parallel()
	s := openTest(t, "sqlite", ":memory:")
	ctx := t.Context()
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "draft", "secret": "hidden"})
	r = write(t, s, "patch", r, 0, core.Data{"slug": "live"})
	r = write(t, s, "publish", r, 0, nil)
	r = write(t, s, "patch", r, 0, core.Data{"slug": "next"})
	got, err := s.Preview(ctx, "posts", r.ID, 1)
	want := core.Record{ID: r.ID, Revision: 1, Data: core.Data{"slug": "draft"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("draft: %+v %v", got, err)
	}
	for _, n := range []int64{0, -1} {
		if _, err := s.Preview(ctx, "posts", r.ID, n); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("revision %d: %v", n, err)
		}
		if _, err := s.Preview(ctx, "posts", n, 1); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("ID %d: %v", n, err)
		}
	}
	if _, err := s.Preview(ctx, "posts", r.ID, r.Revision+1); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("missing revision: %v", err)
	}
	deleted := write(t, s, "delete", r, 0, nil)
	if _, err := s.Preview(ctx, "posts", r.ID, 1); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("deleted record: %v", err)
	}
	restored := write(t, s, "restore", deleted, 1, nil)
	for _, rev := range []int64{1, deleted.Revision} {
		if _, err := s.Preview(ctx, "posts", r.ID, rev); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("revived revision %d: %v", rev, err)
		}
	}
	if got, err := s.Preview(ctx, "posts", r.ID, restored.Revision); err != nil || got.Data["slug"] != "draft" {
		t.Errorf("restore: %+v %v", got, err)
	}
}

func TestPreviewTranslation(t *testing.T) {
	t.Parallel()
	c := schema()["posts"]
	c.I18n = &core.I18n{Default: "ru", Locales: []string{"ru", "en", "de"}, Fallback: true}
	c.Fields["title"] = core.Field{Type: "string", Localized: true, PublicWhen: "active"}
	c.Fields["label"] = core.Field{Type: "string", Localized: true}
	s, err := Open(":memory:", core.Schema{"posts": c})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	en := core.WithLocale(ctx, "en")
	save := func(action string, r core.Record, data core.Data) core.Record {
		t.Helper()
		out, err := s.Write(en, "editor", action, "posts", r.ID, r.Revision, 0, data)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "published", "active": false, "secret": "hidden"})
	r = write(t, s, "publish", r, 0, nil)
	r = write(t, s, "patch", r, 0, core.Data{"slug": "first"})
	tr := save("translate", r, core.Data{"label": "old", "title": "embargo"})
	r = write(t, s, "patch", r, 0, core.Data{"slug": "new", "active": true})
	patched := save("patch", tr, core.Data{"label": "updated"})
	got, err := s.Preview(en, "posts", r.ID, tr.Revision)
	want := core.Record{ID: r.ID, Locale: "en", Revision: tr.Revision, Data: core.Data{"slug": "first", "active": false, "label": "old"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("historical translation: %+v %v", got, err)
	}
	if _, err := s.Preview(core.WithLocale(ctx, "de"), "posts", r.ID, 2); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("unexpected fallback: %v", err)
	}
	if _, err := s.Preview(core.WithLocale(ctx, "xx"), "posts", r.ID, 1); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("unsupported locale: %v", err)
	}
	save("delete", patched, nil)
	fresh := save("translate", r, core.Data{"label": "fresh"})
	if _, err := s.Preview(en, "posts", r.ID, tr.Revision); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("recreated translation revived old preview: %v", err)
	}
	if got, err := s.Preview(en, "posts", r.ID, fresh.Revision); err != nil || got.Data["label"] != "fresh" {
		t.Fatalf("new translation: %+v %v", got, err)
	}
	// Simulate a deleted original without a matching translation tombstone.
	if err := s.db.Exec("UPDATE content_revisions SET action='delete' WHERE record_id=? AND revision=?", r.ID, r.Revision).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Preview(en, "posts", r.ID, fresh.Revision); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("deleted original: %v", err)
	}
}
