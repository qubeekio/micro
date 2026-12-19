package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qubeekio/micro/core"
)

func openSDK(t testing.TB, opts ...core.Option) *core.Runtime {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"i18n.yaml": "i18n: {default: en, locales: [en, fr], fallback: true}",
		"posts.yaml": `name: posts
fields:
  title: {type: string, localized: true}
  slug: {type: string, unique: true}
  note: {type: string, private: true}
  rows: {type: repeater, fields: {text: {type: string}}}
filters: [slug]
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := core.OpenWith(&core.Config{SchemaDir: dir, DataDir: t.TempDir()}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func mutate(t testing.TB, ctx context.Context, r *core.Runtime, action string, prev core.Record, data core.Data) core.Record {
	t.Helper()
	rec, err := r.Write(ctx, core.Mutation{Actor: "editor", Action: action, Collection: "posts", ID: prev.ID, Revision: prev.Revision, Data: data})
	if err != nil {
		t.Fatal(action, err)
	}
	return rec
}

func TestReadCapabilities(t *testing.T) {
	t.Parallel()
	r := openSDK(t)
	ctx := t.Context()
	fr := core.WithLocale(ctx, "fr")
	c := r.Schema()["posts"]
	c.I18n.Locales[0] = "de"
	c.Filters[0] = "note"
	delete(c.Fields["rows"].Fields, "text")
	delete(c.Fields, "note")
	if fresh := r.Schema()["posts"]; fresh.I18n.Locales[0] != "en" || fresh.Filters[0] != "slug" || !fresh.Fields["note"].Private || fresh.Fields["rows"].Fields["text"].Type != "string" {
		t.Fatal(fresh)
	}
	draft := mutate(t, ctx, r, "create", core.Record{}, core.Data{"slug": "one", "title": "A", "note": "private"})
	if _, err := r.Public().Get(ctx, "posts", draft.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
	live := mutate(t, ctx, r, "publish", draft, nil)
	mutate(t, fr, r, "translate", live, core.Data{"title": "B"})
	next := mutate(t, ctx, r, "patch", live, core.Data{"slug": "two"})
	got, err := r.Public().Get(ctx, "posts", live.ID)
	if err != nil || got.Revision != 2 || got.Data["note"] != nil {
		t.Fatal(got, err)
	}
	got, err = r.Trusted().Get(ctx, "posts", live.ID)
	if err != nil || got.Revision != 3 || got.Data["note"] != "private" {
		t.Fatal(got, err)
	}
	mutate(t, ctx, r, "delete", next, nil)
	got, err = r.Trusted().Revision(fr, "posts", live.ID, 1)
	if err != nil || got.Data["slug"] != "one" || got.Data["title"] != "B" || got.SourceRevision != 2 {
		t.Fatal(got, err)
	}
	page, err := r.Trusted().History(ctx, "posts", live.ID, core.HistoryOptions{Limit: 2})
	if err != nil || page.Next != 3 || len(page.Items) != 2 || page.Items[0].Record.Action != "delete" || page.Items[0].CreatedAt.IsZero() {
		t.Fatal(page, err)
	}
	page, err = r.Trusted().History(ctx, "posts", live.ID, core.HistoryOptions{Before: page.Next, Limit: 2})
	if err != nil || page.Next != 0 || len(page.Items) != 2 || page.Items[0].Record.Revision != 2 {
		t.Fatal(page, err)
	}
	if _, err := r.Trusted().Revision(ctx, "posts", live.ID, 5); !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
}
