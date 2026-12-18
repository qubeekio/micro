package store

import (
	"errors"
	"reflect"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/translation"
	"gorm.io/gorm"
)

func reportFixture(t testing.TB, count int) (*Store, core.Collection) {
	t.Helper()
	c := core.Collection{Name: "notes", I18n: &core.I18n{Default: "ru", Locales: []string{"ru", "en"}, Fallback: true}, Fields: map[string]core.Field{"title": {Type: "string", Localized: true}}}
	s, err := Open(":memory:", core.Schema{c.Name: c})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	save := func(locale, action string, r core.Record, title string) core.Record {
		t.Helper()
		out, err := s.Write(core.WithLocale(t.Context(), locale), "editor", action, c.Name, r.ID, r.Revision, 0, core.Data{"title": title})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for i := range count {
		r := save("ru", "create", core.Record{}, "first")
		if i%3 == 0 {
			continue
		}
		if i%2 == 0 {
			r = save("ru", "patch", r, "second")
		}
		save("en", "translate", r, "translation")
		if i%3 == 1 {
			save("ru", "patch", r, "changed")
		}
	}
	return s, c
}

func TestStatusBatchesOnlyRequiredRevisions(t *testing.T) {
	t.Parallel()
	s, c := reportFixture(t, 105)
	var rows []int64
	err := s.db.Callback().Query().After("gorm:query").Register("test:report-queries", func(tx *gorm.DB) { rows = append(rows, tx.RowsAffected) })
	if err != nil {
		t.Fatal(err)
	}
	got, err := translation.Status(t.Context(), s, c, "en", "outdated", 32, 10)
	if err != nil || got["total"] != 35 || len(got["items"].([]core.Data)) != 3 {
		t.Fatalf("batch: %v %v", got, err)
	}
	// Count, originals, targets, stale bases per page; no per-ID lookups.
	if !reflect.DeepEqual(rows, []int64{1, 100, 66, 33, 1, 5, 4, 2}) {
		t.Fatalf("query row counts: %v", rows)
	}
	legacy := struct{ translation.Reader }{s}
	want, err := translation.Status(t.Context(), legacy, c, "en", "outdated", 32, 10)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Reader: %v %v", want, err)
	}
}

func TestMissingTranslationBaseIsConflict(t *testing.T) {
	t.Parallel()
	s, c := reportFixture(t, 2)
	// Simulate a dangling source revision in an existing database.
	if err := s.db.Exec("UPDATE content_revisions SET source_revision=99 WHERE action='translate'").Error; err != nil {
		t.Fatal(err)
	}
	for _, db := range []translation.Reader{s, struct{ translation.Reader }{s}} {
		if _, err := translation.Status(t.Context(), db, c, "en", "all", 0, 10); !errors.Is(err, core.ErrConflict) {
			t.Fatalf("missing base: %v", err)
		}
	}
}

func BenchmarkTranslationStatus(b *testing.B) {
	s, c := reportFixture(b, 300)
	for _, tc := range []struct {
		name string
		db   translation.Reader
	}{{"batch", s}, {"reader", struct{ translation.Reader }{s}}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				got, err := translation.Status(b.Context(), tc.db, c, "en", "outdated", 0, 20)
				if err != nil || got["total"] != 100 {
					b.Fatalf("status: %v %v", got, err)
				}
			}
		})
	}
}
