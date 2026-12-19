package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qubeekio/micro/core"
)

func TestRebuild(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fr := core.WithLocale(ctx, "fr")
	dir := t.TempDir()
	cfg := &core.Config{SchemaDir: dir, DataDir: t.TempDir()}
	schema := `name: articles
fields:
  title: {type: string, localized: true}
  slug: {type: string}
  notes: {type: string, private: true}
`
	put := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("i18n.yaml", "i18n: {default: en, locales: [en, fr], fallback: true}")
	put("articles.yaml", schema)
	open := func() *core.Runtime {
		r, err := core.OpenWith(cfg, core.WithOutbox(core.OutboxConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	defer func() { r.Close() }()
	write := func(ctx context.Context, action string, prev core.Record, data core.Data) core.Record {
		t.Helper()
		m := core.Mutation{Actor: "admin", Action: action, Collection: "articles", ID: prev.ID, Revision: prev.Revision, Data: data}
		if action == "restore" {
			m.Target = 2
		}
		rec, err := r.Write(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	draft := write(ctx, "create", core.Record{}, core.Data{"title": "guide", "slug": "old", "notes": "never index"})
	live := write(ctx, "publish", draft, nil)
	tr := write(fr, "translate", live, core.Data{"title": "manuel"})
	write(fr, "publish", tr, nil)
	idx, sub, err := rebuild(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	k := key{"fr", live.ID}
	if idx.docs[k].text != "manuel old" {
		t.Fatal(idx.docs)
	}
	// The scan has read this ID. Simulate a commit before switching the index.
	next := write(ctx, "patch", live, core.Data{"slug": "new"})
	next = write(ctx, "publish", next, nil)
	mark, err := sub.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := sub.CaughtUp(ctx, mark); err != nil || done {
		t.Fatal(done, err)
	}
	drain := func() {
		t.Helper()
		if err := idx.catchUp(ctx, sub); err != nil {
			t.Fatal(err)
		}
	}
	drain()
	if idx.docs[k].text != "manuel new" {
		t.Fatal(idx.docs)
	}
	off := write(ctx, "unpublish", next, nil)
	// The projection is stale but the handler must not expose the old document.
	w := httptest.NewRecorder()
	idx.ServeHTTP(w, httptest.NewRequest("GET", "/search?locale=en&q=guide", nil))
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal(w.Body)
	}
	drain()
	deleted := write(ctx, "delete", off, nil)
	drain()
	idx.put(k, mark, "stale")
	if idx.docs[k].text != "" {
		t.Fatal(idx.docs)
	}
	restored := write(ctx, "restore", deleted, nil)
	drain()
	if idx.docs[k].text != "" {
		t.Fatal(idx.docs)
	}
	write(ctx, "publish", restored, nil)
	drain()
	if idx.docs[k].text != "guide old" {
		t.Fatal(idx.docs)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	put("articles.yaml", strings.Replace(schema, "localized: true", "localized: true, private: true", 1))
	r = open()
	idx, _, err = rebuild(ctx, r)
	if err != nil || idx.docs[k].text != "old" {
		t.Fatal(err, idx)
	}
}
