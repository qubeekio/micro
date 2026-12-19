package core_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qubeekio/micro/core"
)

func TestRelationVisibility(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cfg := relationConfig(t)
	if err := os.WriteFile(filepath.Join(cfg.SchemaDir, "i18n.yaml"), []byte("i18n: {default: en, locales: [en, fr], fallback: true}"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := core.Open(cfg, core.Extension{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	a := author(t, r, "author", true)
	b := author(t, r, "reviewer", true)
	create := func() core.Record { return mutate(t, ctx, r, "create", core.Record{}, core.Data{"author": a.ID}) }
	first := create()
	frCtx := core.WithLocale(ctx, "fr")
	early := mutate(t, frCtx, r, "translate", first, core.Data{})
	mutate(t, frCtx, r, "publish", early, nil)
	if rec, err := r.Public().Get(frCtx, "posts", first.ID); err != nil || rec.Data["author"] != nil {
		t.Fatal("translation borrowed a draft relation", rec, err)
	}
	hidden := create()
	child := mutate(t, ctx, r, "publish", create(), nil)
	root := mutate(t, ctx, r, "create", core.Record{}, core.Data{"author": a.ID, "reviewer": b.ID, "related": []int64{hidden.ID, child.ID}})
	root = mutate(t, ctx, r, "publish", root, nil)
	updated := mutate(t, ctx, r, "patch", root, core.Data{"author": b.ID, "related": []int64{hidden.ID}})
	refs := []core.Ref{{Collection: "posts", ID: root.ID}}
	fr := core.WithLocale(ctx, "fr")
	translated := mutate(t, fr, r, "translate", updated, core.Data{})
	mutate(t, fr, r, "publish", translated, nil)
	err = r.Public().View(fr, func(v *core.PublicView) error {
		rows, err := v.Resolve(fr, refs)
		if err != nil {
			return err
		}
		row := rows[refs[0]]
		ids, err := r.Schema()["posts"].Fields["related"].RelationIDs(row.Data["related"])
		if err != nil || len(ids) != 1 || ids[0] != child.ID || row.Data["reviewer"] != nil {
			t.Fatal(row, err)
		}
		edges, err := v.Outgoing(fr, refs, core.RelationQuery{})
		if err != nil {
			return err
		}
		if len(edges) != 2 || edges[0].Target.ID != a.ID || edges[1].Target.ID != child.ID || edges[1].Position != 0 || edges[1].SourceRevision != root.Revision || edges[1].TargetRevision != child.Revision {
			t.Fatal(edges)
		}
		back, err := v.Incoming(fr, []core.Ref{edges[1].Target}, core.RelationQuery{FromCollection: "posts"})
		if err != nil || len(back) != 1 || back[0] != edges[1] {
			t.Fatal(back, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	private := []core.Ref{{Collection: "authors", ID: b.ID}}
	back, err := r.Public().Incoming(ctx, private, core.RelationQuery{})
	if err != nil || len(back) != 0 {
		t.Fatal(back, err)
	}
	back, err = r.Trusted().Incoming(ctx, private, core.RelationQuery{Fields: []string{"author", "reviewer"}, Offset: 1, Limit: 1})
	if err != nil || len(back) != 1 || back[0].Field != "reviewer" {
		t.Fatal(back, err)
	}
	mutate(t, ctx, r, "unpublish", child, nil)
	edges, err := r.Public().Outgoing(ctx, refs, core.RelationQuery{Fields: []string{"related"}})
	if err != nil || len(edges) != 0 {
		t.Fatal(edges, err)
	}
	row, err := r.Reader().Get(ctx, "posts", root.ID, false)
	if err != nil || len(row.Data["related"].([]any)) != 0 {
		t.Fatal(row, err)
	}
}
