package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

func TestBatchQueryBudget(t *testing.T) {
	t.Parallel()
	s := openTest(t, "sqlite", ":memory:")
	r := write(t, s, "create", core.Record{}, 0, core.Data{"slug": "foo"})
	var queries []string
	if err := s.db.Callback().Query().After("gorm:query").Register("test:batch", func(tx *gorm.DB) { queries = append(queries, tx.Statement.SQL.String()) }); err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 501)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	for _, tc := range []struct{ n, want int }{{0, 0}, {80, 1}, {500, 1}, {501, 2}} {
		queries = nil
		rows, err := s.GetMany(t.Context(), "posts", ids[:tc.n], false)
		if err != nil || len(queries) != tc.want || tc.n > 0 && rows[r.ID].Data["slug"] != "foo" {
			t.Fatal(tc, queries, err)
		}
		for _, sql := range queries {
			if !strings.Contains(sql, "h.id IN") {
				t.Fatal(sql)
			}
		}
	}
	queries = nil
	if _, err := s.Scan(t.Context(), "posts", ScanOptions{}, false); err != nil || len(queries) != 1 || strings.Contains(queries[0], "OFFSET") {
		t.Fatal(queries, err)
	}
}

func BenchmarkReadIDs(b *testing.B) {
	s, err := Open(":memory:", schema())
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ids := make([]int64, 500)
	for i := range ids {
		r, err := s.Write(b.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": fmt.Sprint(i), "title": strings.Repeat("a", 1024)})
		if err != nil {
			b.Fatal(err)
		}
		ids[i] = r.ID
	}
	for _, n := range []int{1, 10, 80, 500} {
		b.Run(fmt.Sprintf("single/%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for _, id := range ids[:n] {
					if _, err := s.Get(b.Context(), "posts", id, false); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
		b.Run(fmt.Sprintf("batch/%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows, err := s.GetMany(b.Context(), "posts", ids[:n], false)
				if err != nil || len(rows) != n {
					b.Fatal(len(rows), err)
				}
			}
		})
	}
}
