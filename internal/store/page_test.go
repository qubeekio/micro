package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

func TestSQLPageKeepsCountSnapshot(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "page.db") + "?_journal_mode=WAL"
	s := openTest(t, "sqlite", path)
	writer := openTest(t, "sqlite", path)
	for _, slug := range []string{"a", "b", "c"} {
		write(t, s, "create", core.Record{}, 0, core.Data{"slug": slug})
	}
	var queries []string
	err := s.db.Callback().Query().After("gorm:query").Register("test:between-count-and-page", func(tx *gorm.DB) {
		queries = append(queries, tx.Statement.SQL.String())
		if len(queries) == 1 {
			// Shift the requested page after the count, on a separate connection.
			write(t, writer, "create", core.Record{}, 0, core.Data{"slug": "0"})
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	q := core.Query{Sort: "slug", Q: "  ", Limit: 1, Offset: 1}
	page, err := s.List(t.Context(), "posts", q, false)
	if err != nil || page.Total != 3 || len(page.Items) != 1 || page.Items[0].Data["slug"] != "b" {
		t.Fatalf("inconsistent page: %+v %v", page, err)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "count(*)") || !strings.Contains(queries[1], "LIMIT") || !strings.Contains(queries[1], "OFFSET") {
		t.Fatalf("expected count and SQL pagination: %v", queries)
	}
	q.Offset = 10
	page, err = s.List(t.Context(), "posts", q, false)
	if err != nil || page.Total != 4 || page.Items == nil || len(page.Items) != 0 {
		t.Fatalf("past end: %+v %v", page, err)
	}
}

func BenchmarkListSQLPage(b *testing.B) {
	for _, size := range []int{100, 1000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			s, err := Open(":memory:", schema())
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			body := strings.Repeat("a", 4096)
			for i := range size {
				if _, err := s.Write(b.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"slug": fmt.Sprint(i), "title": body}); err != nil {
					b.Fatal(err)
				}
			}
			q := core.Query{Limit: 10, Offset: size / 2}
			b.ReportAllocs()
			for b.Loop() {
				page, err := s.List(b.Context(), "posts", q, false)
				if err != nil || page.Total != size || len(page.Items) != q.Limit {
					b.Fatalf("total=%d items=%d err=%v", page.Total, len(page.Items), err)
				}
			}
		})
	}
}
