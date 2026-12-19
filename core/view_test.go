package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qubeekio/micro/core"
)

func TestReadView(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	for _, name := range []string{"posts", "authors"} {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte("name: "+name+"\nfields:\n  title: {type: string}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &core.Config{SchemaDir: dir, DBDriver: "sqlite", DBDSN: filepath.Join(dir, "view.db") + "?_journal_mode=WAL"}
	open := func() *core.Runtime {
		r, err := core.Open(cfg, core.Extension{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}
	reader, writer := open(), open()
	post := mutate(t, ctx, writer, "create", core.Record{}, core.Data{"title": "first"})
	post = mutate(t, ctx, writer, "publish", post, nil)
	var escaped *core.PublicView
	err := reader.Public().View(ctx, func(v *core.PublicView) error {
		escaped = v
		if _, err := v.Get(ctx, "posts", post.ID); err != nil {
			return err
		}
		mutate(t, ctx, writer, "unpublish", post, nil)
		author, err := writer.Write(ctx, core.Mutation{Actor: "editor", Action: "create", Collection: "authors", Data: core.Data{"title": "new"}})
		if err != nil {
			return err
		}
		if _, err := writer.Write(ctx, core.Mutation{Actor: "editor", Action: "publish", Collection: "authors", ID: author.ID, Revision: author.Revision}); err != nil {
			return err
		}
		records, err := v.Resolve(ctx, []core.Ref{{Collection: "posts", ID: post.ID}, {Collection: "authors", ID: author.ID}})
		if err != nil {
			return err
		}
		if len(records) != 1 || records[core.Ref{Collection: "posts", ID: post.ID}].Revision != post.Revision {
			t.Fatal(records)
		}
		page, err := v.List(ctx, "authors", core.Query{})
		if err != nil || page.Total != 0 {
			t.Fatal(page, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := escaped.Get(ctx, "posts", post.ID); err == nil {
		t.Fatal("expired view read succeeded")
	}
	if _, err := reader.Public().Get(ctx, "posts", post.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatal(err)
	}
	if err := reader.Trusted().View(ctx, func(v *core.TrustedView) error { return core.ErrForbidden }); !errors.Is(err, core.ErrForbidden) {
		t.Fatal(err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := reader.Trusted().View(canceled, func(v *core.TrustedView) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := reader.Trusted().Get(ctx, "posts", post.ID); err != nil {
		t.Fatal(err)
	}
}
