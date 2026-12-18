package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func TestSQLiteI18n(t *testing.T) {
	t.Parallel()
	translations(t, "sqlite", ":memory:")
}

func translations(t *testing.T, driver, dsn string) {
	c := schema()["posts"]
	c.Name = "news"
	c.I18n = &core.I18n{Default: "ru", Locales: []string{"ru", "en", "de"}, Fallback: true}
	c.Fields["slug"] = core.Field{Type: "string", Required: true, Unique: true, Localized: true}
	c.Fields["title"] = core.Field{Type: "string", Localized: true, PublicWhen: "active"}
	c.Fields["rank"] = core.Field{Type: "integer", Required: true}
	single := c
	single.Name = "home"
	single.Singleton = true
	s, err := OpenDSN(driver, dsn, core.Schema{"news": c, "home": single})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	en := core.WithLocale(ctx, "en")
	save := func(locale, action string, r core.Record, target int64, data core.Data) core.Record {
		t.Helper()
		v, err := s.Write(core.WithLocale(ctx, locale), "editor", action, "news", r.ID, r.Revision, target, data)
		if err != nil {
			t.Fatalf("%s %s: %v", locale, action, err)
		}
		return v
	}
	a := save("", "create", core.Record{}, 0, core.Data{"slug": "a", "rank": 1, "active": false, "secret": "hidden"})
	a = save("ru", "publish", a, 0, nil)
	b := save("", "create", core.Record{}, 0, core.Data{"slug": "b", "rank": 2})
	b = save("", "publish", b, 0, nil)
	if _, err := s.Get(en, "news", a.ID, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("editor fallback: %v", err)
	}
	if _, err := s.Write(en, "editor", "translate", "news", a.ID, 1, 0, core.Data{"slug": "b"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("stale translation: %v", err)
	}
	tr := save("en", "translate", a, 0, core.Data{"slug": "z", "title": "embargo"})
	if tr.ID != a.ID || tr.Revision != 1 || tr.Locale != "en" || tr.SourceRevision != 2 {
		t.Fatalf("translation: %+v", tr)
	}
	if _, err := s.Write(en, "editor", "patch", "news", a.ID, 1, 0, core.Data{"rank": 9}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("shared patch: %v", err)
	}
	if _, err := s.Write(en, "editor", "translate", "news", b.ID, 2, 0, core.Data{"slug": "z"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("duplicate translation: %v", err)
	}
	live, err := s.Get(en, "news", a.ID, true)
	if err != nil || live.Locale != "ru" || !slices.Equal(live.AvailableLocales, []string{"ru"}) {
		t.Fatalf("draft fallback: %+v %v", live, err)
	}
	a = save("", "patch", a, 0, core.Data{"rank": 9, "active": true})
	tr = save("en", "publish", tr, 0, nil)
	live, err = s.Get(en, "news", a.ID, true)
	if err != nil || live.Locale != "en" || live.ID != a.ID || live.Data["slug"] != "z" || text(live.Data["rank"]) != "1" || live.Data["secret"] != nil || live.Data["title"] != nil || !slices.Equal(live.AvailableLocales, []string{"ru", "en"}) {
		t.Fatalf("published translation: %+v %v", live, err)
	}
	for _, q := range []core.Query{{Locale: "en", Sort: "slug"}, {Locale: "en", Sort: "-rank"}} {
		page, err := s.List(ctx, "news", q, true)
		if err != nil || page.Total != 2 || page.Items[0].ID != b.ID || page.Items[1].ID != a.ID || page.Items[0].Locale != "ru" {
			t.Fatalf("sort: %+v %v", page, err)
		}
	}
	for _, public := range []bool{true, false} {
		page, err := s.List(en, "news", core.Query{Q: "embargo", Filter: map[string]string{"slug": "z"}}, public)
		if err != nil || public && page.Total != 0 || !public && page.Total != 1 {
			t.Fatalf("search: %+v %v", page, err)
		}
	}
	// A fallback and an exact translation may own the same slug in different locales.
	de := save("de", "translate", b, 0, core.Data{"slug": "a"})
	de = save("de", "publish", de, 0, nil)
	for _, sort := range []string{"rank", "-rank"} {
		q := core.Query{Locale: "de", Filter: map[string]string{"slug": "a"}, Sort: sort, Limit: 1}
		page, err := s.List(ctx, "news", q, true)
		if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != b.ID {
			t.Fatalf("exact locale must win: %+v %v", page, err)
		}
		q.Offset = 1
		page, err = s.List(ctx, "news", q, true)
		if err != nil || page.Total != 1 || len(page.Items) != 0 {
			t.Fatalf("offset after locale selection: %+v %v", page, err)
		}
	}
	de = save("de", "unpublish", de, 0, nil)
	save("de", "delete", de, 0, nil)
	a = save("", "unpublish", a, 0, nil)
	live, err = s.Get(en, "news", a.ID, true)
	if err != nil || text(live.Data["rank"]) != "1" || live.Data["title"] != nil || !slices.Equal(live.AvailableLocales, []string{"en"}) {
		t.Fatalf("independent publish: %+v %v", live, err)
	}
	if _, err := s.Get(core.WithLocale(ctx, "de"), "news", a.ID, true); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("fallback to unpublished original: %v", err)
	}
	tr = save("en", "patch", tr, 0, core.Data{"slug": "a"})
	if tr.SourceRevision != a.Revision {
		t.Fatalf("source revision: %+v", tr)
	}
	tr = save("en", "restore", tr, 1, nil)
	if tr.SourceRevision != 2 || tr.Data["slug"] != "z" {
		t.Fatalf("restore: %+v", tr)
	}
	tr = save("en", "unpublish", tr, 0, nil)
	save("en", "delete", tr, 0, nil)
	hist, err := s.History(en, "news", a.ID)
	if err != nil || len(hist) != 6 || hist[0].ID != a.ID || hist[0].Action != "delete" || hist[5].Action != "translate" || hist[5].Locale != "en" {
		t.Fatalf("history: %+v %v", hist, err)
	}
	if _, err := s.Get(en, "news", a.ID, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted translation: %v", err)
	}
	if _, err := s.Write(en, "editor", "translate", "news", a.ID, a.Revision-1, 0, core.Data{"slug": "new"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("stale retranslation: %v", err)
	}
	tr = save("en", "translate", a, 0, core.Data{"slug": "new"})
	if tr.Revision != 7 || tr.SourceRevision != a.Revision || tr.Published || tr.Data["title"] != nil {
		t.Fatalf("fresh draft: %+v", tr)
	}
	hist, err = s.History(en, "news", a.ID)
	if err != nil || len(hist) != 7 || hist[0].Action != "translate" || hist[1].Action != "delete" || hist[6].Revision != 1 {
		t.Fatalf("retranslation history: %+v %v", hist, err)
	}
	if _, err := s.Get(en, "news", a.ID, true); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("public draft: %v", err)
	}
	if _, err := s.Write(en, "editor", "translate", "news", a.ID, a.Revision, 0, core.Data{"slug": "duplicate"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("duplicate draft: %v", err)
	}
	a = save("", "patch", a, 0, core.Data{"title": "Заголовок"})
	if _, err := s.Write(core.WithSourceRevision(en, 0), "editor", "patch", "news", a.ID, tr.Revision, 0, core.Data{"title": "invalid"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("zero source revision: %v", err)
	}
	if _, err := s.Write(core.WithSourceRevision(en, tr.SourceRevision), "editor", "patch", "news", a.ID, tr.Revision, 0, core.Data{"title": "stale"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("stale source: %v", err)
	}
	tr = save("en", "patch", tr, 0, core.Data{"slug": "unrelated"})
	if tr.SourceRevision != a.Revision-1 || tr.Data["title"] != nil {
		t.Fatalf("unrelated patch advanced source: %+v", tr)
	}
	tr, err = s.Write(core.WithSourceRevision(en, a.Revision), "editor", "patch", "news", a.ID, tr.Revision, 0, core.Data{"title": "Title"})
	if err != nil || tr.SourceRevision != a.Revision || tr.Data["slug"] != "unrelated" {
		t.Fatalf("covered changes: %+v %v", tr, err)
	}
	// A translation published before its original cannot borrow draft data.
	first := save("", "create", core.Record{}, 0, core.Data{"slug": "first", "rank": 71})
	other := save("en", "translate", first, 0, core.Data{"slug": "other"})
	save("en", "publish", other, 0, nil)
	live, err = s.Get(en, "news", first.ID, true)
	if err != nil || live.Data["rank"] != nil || live.Data["slug"] != "other" {
		t.Fatalf("no published shared: %+v %v", live, err)
	}
	first = save("", "delete", first, 0, nil)
	if _, err = s.Get(en, "news", first.ID, true); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("orphan: %v", err)
	}
	hist, err = s.History(en, "news", first.ID)
	if err != nil || len(hist) != 3 || hist[0].Action != "delete" {
		t.Fatalf("cascade history: %+v %v", hist, err)
	}
	save("", "restore", first, 1, nil)
	if _, err = s.Get(en, "news", first.ID, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("implicitly restored translation: %v", err)
	}
	save("en", "translate", b, 0, core.Data{"slug": "other"})
	if _, err := s.Write(ctx, "editor", "create", "home", 0, 0, 0, core.Data{"slug": "a", "rank": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(ctx, "editor", "create", "home", 0, 0, 0, core.Data{"slug": "b", "rank": 2}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("singleton: %v", err)
	}
}

func TestLegacyI18n(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE content_heads(id integer PRIMARY KEY AUTOINCREMENT,collection text NOT NULL,head integer,live integer);
 CREATE TABLE content_revisions(record_id integer,revision integer,data text NOT NULL,actor text,action text,target integer,created_at datetime,PRIMARY KEY(record_id,revision));
 INSERT INTO content_heads VALUES (4,'posts',2,1);
 INSERT INTO content_revisions(record_id,revision,data,action) VALUES (4,1,'{"slug":"original","rank":1}','publish'),(4,2,'{"slug":"draft","rank":9}','patch');`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	c := schema()["posts"]
	c.I18n = &core.I18n{Default: "ru", Locales: []string{"ru", "en"}}
	c.Fields["slug"] = core.Field{Type: "string", Localized: true, Unique: true}
	s, err := Open(path, core.Schema{"posts": c})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	en := core.WithLocale(ctx, "en")
	orig, err := s.Get(ctx, "posts", 4, true)
	if err != nil || orig.Locale != "ru" || orig.Data["slug"] != "original" {
		t.Fatalf("legacy: %+v %v", orig, err)
	}
	if _, err = s.Get(en, "posts", 4, true); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("disabled fallback: %v", err)
	}
	tr, err := s.Write(en, "editor", "translate", "posts", 4, 2, 0, core.Data{"slug": "translation"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(ctx, "posts", 5, false); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("physical ID: %v", err)
	}
	if _, err = s.Write(en, "editor", "publish", "posts", 4, tr.Revision, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Write(ctx, "editor", "unpublish", "posts", 4, 2, 0, nil); err != nil {
		t.Fatal(err)
	}
	live, err := s.Get(en, "posts", 4, true)
	if err != nil || text(live.Data["rank"]) != "1" {
		t.Fatalf("legacy shared: %+v %v", live, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	// The old translation still has a stored slug; changing ownership must
	// select the last published original, not either draft or the old slug.
	c.Fields["slug"] = core.Field{Type: "string", Unique: true}
	s, err = Open(path, core.Schema{"posts": c})
	if err != nil {
		t.Fatal(err)
	}
	live, err = s.Get(en, "posts", 4, true)
	if err != nil || live.Data["slug"] != "original" {
		t.Fatalf("new shared ownership: %+v %v", live, err)
	}
	if _, err = s.Write(ctx, "editor", "create", "posts", 0, 0, 0, core.Data{"slug": "original"}); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("published shared key: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	c.I18n.Default = "en"
	if bad, err := Open(path, core.Schema{"posts": c}); !errors.Is(err, core.ErrInvalid) {
		if bad != nil {
			bad.Close()
		}
		t.Fatalf("default reassignment: %v", err)
	}
}
