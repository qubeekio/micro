//go:build integration

package store

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestMySQL(t *testing.T)   { mysqlSuite(t, "mysql", "MICRO_TEST_MYSQL_DSN") }
func TestMariaDB(t *testing.T) { mysqlSuite(t, "mariadb", "MICRO_TEST_MARIADB_DSN") }

func mysqlSuite(t *testing.T, name, env string) {
	t.Helper()
	dsn := os.Getenv(env)
	if dsn == "" {
		t.Skip("requires " + env + " for a disposable database server")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.DBName != "" {
		t.Fatal("expected test DSN without a database name")
	}
	admin, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal("invalid test connection")
	}
	t.Cleanup(func() { admin.Close() })
	var nonce [12]byte
	rand.Read(nonce[:])
	ns := fmt.Sprintf("micro_test_%x", nonce)
	if _, err := admin.Exec("CREATE DATABASE " + ns); err != nil {
		t.Fatal("cannot initialize isolated database")
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP DATABASE " + ns); err != nil {
			t.Error("cannot remove isolated database")
		}
	})
	cfg.DBName = ns
	dsn = cfg.FormatDSN()
	s := openTest(t, name, dsn)
	translations(t, name, dsn)
	lifecycle(t, s)
	queries(t, s)
	concurrent(t, s, openTest(t, name, dsn))
	testOutboxDialect(t, name, dsn)
}
