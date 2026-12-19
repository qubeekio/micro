package core_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qubeekio/micro/core"
)

func relationConfig(t *testing.T) *core.Config {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"authors.yaml": "name: authors\nfields:\n  name: {type: string}\n",
		"posts.yaml": `name: posts
fields:
  title: {type: string}
  author: {type: relation, collection: authors, required: true}
  related: {type: relation, collection: posts, multiple: true, max: 3}
  reviewer: {type: relation, collection: authors, private: true}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return &core.Config{SchemaDir: dir, DataDir: t.TempDir()}
}

func author(t *testing.T, r *core.Runtime, name string, live bool) core.Record {
	t.Helper()
	rec, err := r.Write(t.Context(), core.Mutation{Actor: "editor", Action: "create", Collection: "authors", Data: core.Data{"name": name}})
	if err != nil {
		t.Fatal(err)
	}
	if live {
		rec, err = r.Write(t.Context(), core.Mutation{Actor: "admin", Action: "publish", Collection: "authors", ID: rec.ID, Revision: rec.Revision})
		if err != nil {
			t.Fatal(err)
		}
	}
	return rec
}

func TestRelationIntegrity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cfg := relationConfig(t)
	open := func() *core.Runtime {
		r, err := core.Open(cfg, core.Extension{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}
	r := open()
	if target, many := r.Schema()["posts"].Fields["related"].Relation(); target != "posts" || !many {
		t.Fatal(target, many)
	}
	a := author(t, r, "first", false)
	b := author(t, r, "second", true)
	for _, data := range []core.Data{{"author": 999}, {"author": -1}, {"author": a.ID, "related": []int64{1, 1}}, {"author": a.ID, "related": []any{1.5}}, {"author": a.ID, "related": []any{1, 2, 3, 4}}} {
		if _, err := r.Write(ctx, core.Mutation{Actor: "editor", Collection: "posts", Action: "create", Data: data}); !errors.Is(err, core.ErrInvalid) {
			t.Fatal(data, err)
		}
	}
	post := mutate(t, ctx, r, "create", core.Record{}, core.Data{"author": a.ID})
	if _, err := r.Write(ctx, core.Mutation{Actor: "admin", Collection: "posts", Action: "publish", ID: post.ID, Revision: post.Revision}); !errors.Is(err, core.ErrConflict) {
		t.Fatal(err)
	}
	a, err := r.Write(ctx, core.Mutation{Actor: "admin", Collection: "authors", Action: "publish", ID: a.ID, Revision: a.Revision})
	if err != nil {
		t.Fatal(err)
	}
	post = mutate(t, ctx, r, "publish", post, nil)
	post = mutate(t, ctx, r, "patch", post, core.Data{"author": b.ID, "related": []int64{post.ID}})
	r = open()
	if err := r.RebuildRelations(ctx); err != nil {
		t.Fatal(err)
	}
	remove := func(a core.Record) error {
		_, err := r.Write(ctx, core.Mutation{Actor: "admin", Collection: "authors", Action: "delete", ID: a.ID, Revision: a.Revision})
		return err
	}
	for _, target := range []core.Record{a, b} {
		if err := remove(target); !errors.Is(err, core.ErrConflict) {
			t.Fatal(target, err)
		}
	}
	post = mutate(t, ctx, r, "publish", post, nil)
	if err := remove(a); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write(ctx, core.Mutation{Actor: "admin", Collection: "posts", Action: "restore", ID: post.ID, Revision: post.Revision, Target: 2}); !errors.Is(err, core.ErrInvalid) {
		t.Fatal(err)
	}
	mutate(t, ctx, r, "delete", post, nil)
	if err := remove(b); err != nil {
		t.Fatal(err)
	}
}
