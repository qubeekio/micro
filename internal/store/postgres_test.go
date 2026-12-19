//go:build integration

package store

import (
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPostgres(t *testing.T) {
	dsn := os.Getenv("MICRO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires MICRO_TEST_POSTGRES_DSN pointing to an isolated test database")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("expected PostgreSQL test URL")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal("cannot connect to test database")
	}
	pool, err := admin.DB()
	if err != nil {
		t.Fatal("no pool")
	}
	t.Cleanup(func() { pool.Close() })
	var nonce [12]byte
	rand.Read(nonce[:])
	ns := fmt.Sprintf("micro_test_%x", nonce)
	if admin.Exec("CREATE SCHEMA "+ns).Error != nil {
		t.Fatal("cannot initialize isolated schema")
	}
	t.Cleanup(func() {
		if admin.Exec("DROP SCHEMA "+ns+" CASCADE").Error != nil {
			t.Error("cannot remove isolated schema")
		}
	})
	q := u.Query()
	q.Set("search_path", ns)
	u.RawQuery = q.Encode()
	s := openTest(t, "postgres", u.String())
	translations(t, "postgres", u.String())
	lifecycle(t, s)
	queries(t, s)
	concurrent(t, s, openTest(t, "postgres", u.String()))
	testOutboxDialect(t, "postgres", u.String())
}
