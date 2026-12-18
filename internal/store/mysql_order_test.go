//go:build integration

package store

import (
	"database/sql"
	"os"
	"testing"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm/clause"
)

func TestMySQLFamilyJSONNullOrder(t *testing.T) {
	for _, env := range []string{"MICRO_TEST_MYSQL_DSN", "MICRO_TEST_MARIADB_DSN"} {
		t.Run(env, func(t *testing.T) {
			dsn := os.Getenv(env)
			if dsn == "" {
				t.Skip("requires " + env)
			}
			cfg, err := mysql.ParseDSN(dsn)
			if err != nil || cfg.DBName != "" {
				t.Fatal("expected test DSN without a database name")
			}
			db, err := sql.Open("mysql", dsn)
			if err != nil {
				t.Fatal("invalid test connection")
			}
			defer db.Close()
			// Use constant rows only; no database or schema is needed.
			const query = `SELECT h.id FROM (
				SELECT 1 AS id, '{"rank":null,"title":null}' AS data
				UNION ALL SELECT 2, '{}'
				UNION ALL SELECT 3, '{"rank":0,"title":"null"}'
				UNION ALL SELECT 4, '{"rank":-1,"title":"a"}'
			) h ORDER BY `
			for _, key := range []string{"rank", "title"} {
				for _, desc := range []bool{false, true} {
					order := dialect("mysql").order("h.data", key, key == "rank", desc).Expression.(clause.Expr)
					rows, err := db.QueryContext(t.Context(), query+order.SQL, order.Vars...)
					if err != nil {
						t.Fatal(err)
					}
					defer rows.Close()
					want := []int{4, 3, 1, 2}
					if desc {
						want[0], want[1] = 3, 4
					}
					for _, id := range want {
						var got int
						if !rows.Next() || rows.Scan(&got) != nil || got != id {
							t.Fatalf("%s desc=%t: got %d want %d", key, desc, got, id)
						}
					}
					if rows.Next() || rows.Err() != nil {
						t.Fatalf("unexpected result: %v", rows.Err())
					}
				}
			}
		})
	}
}
