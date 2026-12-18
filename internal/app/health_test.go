package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/media"
	"github.com/qubeekio/micro/internal/store"
)

func TestReadinessRequiresDatabaseOnEveryListener(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "probe.db")
	m, err := media.New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	cfg := &config.Config{PublicEnabled: true, ManageEnabled: true, MCPEnabled: true}
	for _, name := range []string{"fresh", "reopened"} {
		t.Run(name, func(t *testing.T) {
			db, err := store.Open(path, core.Schema{})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			eps, err := routes(cfg, core.Schema{}, db, m, Extension{})
			if err != nil || len(eps) != 3 {
				t.Fatalf("listeners=%d, err=%v", len(eps), err)
			}
			check := func(want int) {
				t.Helper()
				for _, ep := range eps {
					w := httptest.NewRecorder()
					ep.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
					if w.Code != want || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("%s: %d body %q", ep.name, w.Code, w.Body.String())
					}
				}
			}
			check(http.StatusNoContent)
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			check(http.StatusServiceUnavailable)
			for _, ep := range eps {
				path := map[string]string{"management": "/manage", "mcp": "/mcp", "public": "/healthz"}[ep.name]
				w := httptest.NewRecorder()
				ep.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
				want := http.StatusUnauthorized
				if ep.name == "public" {
					want = http.StatusOK
				}
				if w.Code != want {
					t.Fatalf("%s: got %d want %d", path, w.Code, want)
				}
			}
		})
	}
}
