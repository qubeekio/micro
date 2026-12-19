package store

import (
	"fmt"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

func TestRelationQueryBudget(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sc := schema()
	sc["posts"].Fields["next"] = core.Field{Type: "relation:posts", PublicWhen: "active"}
	s, err := Open(":memory:", sc)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	create := func(data core.Data) core.Record {
		return write(t, s, "publish", write(t, s, "create", core.Record{}, 0, data), 0, nil)
	}
	target := create(core.Data{"slug": "target"})
	var refs []Ref
	for i := range 80 {
		rec := create(core.Data{"slug": fmt.Sprint(i), "active": true, "next": target.ID})
		refs = append(refs, Ref{"posts", rec.ID})
	}
	hidden := create(core.Data{"slug": "hidden", "active": false, "next": target.ID})
	got, err := s.Preview(ctx, "posts", hidden.ID, hidden.Revision)
	if err != nil || got.Data["next"] != nil {
		t.Fatal(got, err)
	}
	queries := 0
	if err := s.db.Callback().Query().After("gorm:query").Register("test:edges", func(*gorm.DB) { queries++ }); err != nil {
		t.Fatal(err)
	}
	edges, err := s.Edges(ctx, refs, RelationQuery{}, true, false)
	if err != nil || len(edges) != 80 || queries != 2 {
		t.Fatal(len(edges), queries, err)
	}
	queries = 0
	edges, err = s.Edges(ctx, []Ref{{"posts", target.ID}}, RelationQuery{}, true, true)
	if err != nil || len(edges) != 80 || queries != 3 {
		t.Fatal(len(edges), queries, err)
	}
	write(t, s, "unpublish", target, 0, nil)
	got, err = s.Preview(ctx, "posts", refs[0].ID, 2)
	if err != nil || got.Data["next"] != nil {
		t.Fatal(got, err)
	}
	for _, q := range []core.Query{{Limit: 100}, {Limit: 100, Q: "target"}} {
		page, err := s.List(ctx, "posts", q, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Items {
			if r.Data["next"] != nil {
				t.Fatal(r)
			}
		}
	}
}
