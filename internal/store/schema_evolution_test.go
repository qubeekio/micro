package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func TestUniqueRejectsInvalidUTF8(t *testing.T) {
	t.Parallel()
	s := openTest(t, "sqlite", ":memory:")
	if _, err := s.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": "\xff"}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("invalid slug: %v", err)
	}
	write(t, s, "create", core.Record{}, 0, core.Data{"slug": "\ufffd"})
}

func TestPublicRepeaterAfterFieldRemoval(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested.db")
	open := func(old bool) *Store {
		leaves := map[string]core.Field{"keep": {Type: "string"}}
		rows := map[string]core.Field{"children": {Type: "repeater", Fields: leaves}}
		if old {
			leaves["removed"] = core.Field{Type: "string"}
			rows["removed"] = core.Field{Type: "string"}
		}
		s, err := Open(path, core.Schema{"posts": {Fields: map[string]core.Field{"rows": {Type: "repeater", Fields: rows}}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	old := open(true)
	data := core.Data{"rows": []any{core.Data{"removed": "hidden", "children": []any{core.Data{"removed": "hidden", "keep": "ok"}}}}}
	r := write(t, old, "create", core.Record{}, 0, data)
	r = write(t, old, "publish", r, 0, nil)
	s := open(false)
	want := core.Data{"rows": []any{core.Data{"children": []any{core.Data{"keep": "ok"}}}}}
	got, err := s.Get(t.Context(), "posts", r.ID, true)
	if err != nil || !reflect.DeepEqual(got.Data, want) {
		t.Errorf("public get: %v %v", got.Data, err)
	}
	preview, err := s.Preview(t.Context(), "posts", r.ID, 1)
	if err != nil || !reflect.DeepEqual(preview.Data, want) {
		t.Errorf("historical preview: %v %v", preview.Data, err)
	}
	page, err := s.List(t.Context(), "posts", core.Query{}, true)
	if err != nil || len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0].Data, want) {
		t.Errorf("public list: %v %v", page, err)
	}
	draft, err := s.Get(t.Context(), "posts", r.ID, false)
	if err != nil || !reflect.DeepEqual(draft.Data, data) {
		t.Errorf("management get: %v %v", draft.Data, err)
	}
	if published := write(t, s, "publish", r, 0, nil); !reflect.DeepEqual(published.Data, want) {
		t.Errorf("republished: %v", published.Data)
	}
}

func TestWriteAfterFieldRemoval(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "evolution.db")
	open := func(old bool) *Store {
		row := map[string]core.Field{"keep": {Type: "string"}}
		fields := map[string]core.Field{"rows": {Type: "repeater", Fields: row}, "secret": {Type: "string", Private: true}, "title": {Type: "string", Localized: true}}
		if old {
			row["gone"] = core.Field{Type: "string"}
			fields["gone"] = core.Field{Type: "string"}
		}
		s, err := Open(path, core.Schema{"posts": {Fields: fields, I18n: &core.I18n{Default: "en", Locales: []string{"en", "fr"}}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	old := open(true)
	data := core.Data{"gone": "old", "secret": "private", "rows": []any{core.Data{"gone": "old", "keep": "ok"}}}
	r := write(t, old, "create", core.Record{}, 0, data)
	r = write(t, old, "publish", r, 0, nil)
	s := open(false)
	for _, patch := range []core.Data{{"gone": "new"}, {"rows": data["rows"]}} {
		if _, err := s.Write(t.Context(), "editor", "patch", "posts", r.ID, r.Revision, 0, patch); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("unknown field accepted: %v", err)
		}
	}
	if _, err := s.Write(core.WithLocale(t.Context(), "fr"), "editor", "translate", "posts", r.ID, r.Revision, 0, core.Data{"title": "bonjour"}); err != nil {
		t.Errorf("translation with historical shared data: %v", err)
	}
	r = write(t, s, "patch", r, 0, core.Data{"title": "updated"})
	want := core.Data{"secret": "private", "rows": []any{core.Data{"keep": "ok"}}, "title": "updated"}
	if !reflect.DeepEqual(r.Data, want) {
		t.Errorf("patch: %v", r.Data)
	}
	r = write(t, s, "publish", r, 0, nil)
	r = write(t, s, "restore", r, 1, nil)
	delete(want, "title")
	if !reflect.DeepEqual(r.Data, want) {
		t.Errorf("restore: %v", r.Data)
	}
	history, err := s.History(t.Context(), "posts", r.ID)
	if err != nil || len(history) != 5 || !reflect.DeepEqual(history[4].Data, data) {
		t.Errorf("history: %v %v", history, err)
	}
}

func TestStaleWriterAfterLocalizationChange(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "localized.db")
	open := func(localized bool) *Store {
		c := core.Collection{I18n: &core.I18n{Default: "en", Locales: []string{"en", "fr"}}, Fields: map[string]core.Field{"title": {Type: "string", Localized: localized}}}
		s, err := Open(path, core.Schema{"posts": c})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	old := open(false)
	r := write(t, old, "create", core.Record{}, 0, core.Data{"title": "first"})
	for _, localized := range []bool{true, false} {
		current := open(localized)
		if _, err := old.Write(t.Context(), "editor", "patch", "posts", r.ID, r.Revision, 0, core.Data{"title": "stale"}); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("localized=%t: stale write: %v", localized, err)
		}
		r = write(t, current, "patch", r, 0, core.Data{"title": "current"})
		old = current
	}
}
