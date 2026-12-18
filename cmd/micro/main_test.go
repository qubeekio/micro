package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolatedEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"CONFIG": "", "DATA_DIR": t.TempDir(), "SCHEMA_DIR": "../../examples/collections", "DB_DRIVER": "sqlite", "DB_DSN": "", "SITE": "", "LOG_LEVEL": "info", "TOKEN": "", "EDITOR_TOKEN": "", "CLAM_ADDR": "",
		"PUBLIC_ENABLED": "false", "MANAGE_ENABLED": "false", "MCP_ENABLED": "false", "PUBLIC_ADDR": ":0", "MANAGE_ADDR": ":0", "MCP_ADDR": ":0",
	} {
		t.Setenv("APP_"+k, v)
	}
}

func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := command()
	cmd.SetArgs(args)
	var out bytes.Buffer
	cmd.SetOut(&out)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestValidateAndServe(t *testing.T) {
	isolatedEnv(t)
	previous := slog.Default()
	defer slog.SetDefault(previous)
	if out, err := execute(t, "validate"); err != nil || !strings.Contains(out, "Validated") {
		t.Fatalf("%q: %v", out, err)
	}
	if _, err := execute(t, "serve"); err == nil || !strings.Contains(err.Error(), "listener") {
		t.Fatal(err)
	}
	t.Setenv("APP_SITE", "custom")
	if _, err := execute(t, "serve"); err == nil || !strings.Contains(err.Error(), "APP_SITE") {
		t.Fatal(err)
	}
	t.Setenv("APP_LOG_LEVEL", "bogus")
	if _, err := execute(t, "serve"); err == nil || !strings.Contains(err.Error(), "APP_LOG_LEVEL") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("APP_DATA_DIR"), "micro.db")); !os.IsNotExist(err) {
		t.Fatalf("unexpected database: %v", err)
	}
}

func TestHealthcheckCommand(t *testing.T) {
	isolatedEnv(t)
	t.Setenv("APP_TOKEN", strings.Repeat("a", 32))
	if _, err := execute(t, "healthcheck"); err == nil {
		t.Fatal("accepted empty listener set")
	}
	for _, name := range []string{"PUBLIC", "MANAGE", "MCP"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/readyz" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected probe")
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()
		t.Setenv("APP_"+name+"_ENABLED", "true")
		t.Setenv("APP_"+name+"_ADDR", strings.TrimPrefix(srv.Listener.Addr().String(), "127.0.0.1"))
	}
	if _, err := execute(t, "healthcheck"); err != nil {
		t.Fatal(err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "private", http.StatusServiceUnavailable) }))
	defer bad.Close()
	for _, name := range []string{"MCP", "MANAGE", "PUBLIC"} {
		t.Setenv("APP_"+name+"_ADDR", bad.Listener.Addr().String())
		if _, err := execute(t, "healthcheck"); err == nil || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "private") {
			t.Fatalf("%s: %v", name, err)
		}
		t.Setenv("APP_"+name+"_ENABLED", "false")
		if name != "PUBLIC" {
			if _, err := execute(t, "healthcheck"); err != nil {
				t.Fatal(err)
			}
		}
	}
}
