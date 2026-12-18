package translation_test

import (
	"errors"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
	"github.com/qubeekio/micro/internal/translation"
)

func TestStatusTracksTranslatedContentNotAuditEvents(t *testing.T) {
	c := core.Collection{Name: "notes", I18n: &core.I18n{Default: "ru", Locales: []string{"ru", "en"}, Fallback: true}, Fields: map[string]core.Field{
		"title": {Type: "string", Localized: true, Required: true}, "image": {Type: "string"},
	}}
	db, err := store.Open(":memory:", core.Schema{c.Name: c})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := core.WithLocale(t.Context(), "en")
	write := func(locale, action string, r core.Record, data core.Data) core.Record {
		t.Helper()
		out, err := db.Write(core.WithLocale(ctx, locale), "admin", action, c.Name, r.ID, r.Revision, 0, data)
		if err != nil {
			t.Fatal(action, err)
		}
		return out
	}
	report := func(state string, offset, want int) []core.Data {
		t.Helper()
		result, err := translation.Status(ctx, db, c, "en", state, offset, 1)
		if err != nil || result["total"] != want {
			t.Fatalf("%s: %v %v", state, result, err)
		}
		return result["items"].([]core.Data)
	}
	a := write("ru", "create", core.Record{}, core.Data{"title": "Книга"})
	b := write("ru", "create", core.Record{}, core.Data{"title": "Карта"})
	if report("missing", 1, 2)[0]["id"] != b.ID {
		t.Fatal("wrong page")
	}
	tr := write("en", "translate", a, core.Data{"title": "Book"})
	a = write("ru", "publish", a, nil)
	if report("all", 0, 2)[0]["status"] != "draft" {
		t.Fatal("draft not reported")
	}
	tr = write("en", "publish", tr, nil)
	a = write("ru", "patch", a, core.Data{"image": "cover"})
	report("outdated", 0, 0)
	report("missing", 0, 1)
	a = write("ru", "patch", a, core.Data{"title": "Атлас"})
	if report("outdated", 0, 1)[0]["revision"] != tr.Revision {
		t.Fatal("missing target CAS token")
	}
	diff, err := translation.Diff(ctx, db, c, a.ID, "en")
	if err != nil {
		t.Fatal(err)
	}
	changes := diff["changes"].(core.Data)
	if len(changes) != 1 || changes["title"].(core.Data)["before"] != "Книга" || changes["title"].(core.Data)["after"] != "Атлас" {
		t.Fatal(changes)
	}
	tr = write("en", "patch", tr, core.Data{"title": "Atlas"})
	report("outdated", 0, 0)
	deleted := write("en", "delete", tr, nil)
	for _, reader := range []translation.Reader{db, struct{ translation.Reader }{db}} {
		result, err := translation.Status(ctx, reader, c, "en", "missing", 0, 2)
		if err != nil || result["total"] != 2 {
			t.Fatal(result, err)
		}
		items := result["items"].([]core.Data)
		if items[0]["revision"] != deleted.Revision || items[1]["revision"] != int64(0) {
			t.Fatal("deleted and never translated must have distinct tokens", items)
		}
		if _, err := translation.Diff(ctx, reader, c, a.ID, "en"); !errors.Is(err, core.ErrNotFound) {
			t.Fatal("deleted translation must have no diff", err)
		}
	}
	for _, locale := range []string{"ru", "de", ""} {
		if _, err := translation.Status(ctx, db, c, locale, "all", 0, 1); !errors.Is(err, core.ErrInvalid) {
			t.Fatal(locale, err)
		}
	}
}
