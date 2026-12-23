package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMediaCLIUploadRenderPublish(t *testing.T) {
	var seen []struct {
		path, auth string
		body       map[string]any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, struct {
			path, auth string
			body       map[string]any
		}{r.URL.Path, r.Header.Get("Authorization"), body})
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/manage/media/upload":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "11111111111111111111111111111111", "published": false})
		case "/manage/media/render":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "22222222222222222222222222222222", "format": "webp"})
		case "/manage/media/publish":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "22222222222222222222222222222222", "url": "/media/22222222222222222222222222222222", "published": true})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)

	t.Setenv("APP_MANAGE_ADDR", srv.URL)
	t.Setenv("APP_EDITOR_TOKEN", "editor-secret-token")
	t.Setenv("APP_TOKEN", "")

	dir := t.TempDir()
	file := filepath.Join(dir, "sample.png")
	sample := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0}
	if err := os.WriteFile(file, sample, 0600); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (string, error) {
		cmd := MediaCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		return out.String(), cmd.Execute()
	}

	if _, err := run("upload", file); err != nil {
		t.Fatalf("upload file failed: %v", err)
	}
	if _, err := run("upload", "--url", "https://cdn.example.com/cover.png"); err != nil {
		t.Fatalf("upload url failed: %v", err)
	}
	if _, err := run("render", "--id", "11111111111111111111111111111111", "--format", "webp", "--resize", "512"); err != nil {
		t.Fatalf("render failed: %v", err)
	}
	// Publish must reject editor-only credentials.
	if _, err := run("publish", "--id", "22222222222222222222222222222222"); err == nil || strings.Contains(err.Error(), "editor-secret") {
		t.Fatalf("publish should require APP_TOKEN without leaking secrets, got %v", err)
	}
	t.Setenv("APP_TOKEN", "admin-secret-token")
	if _, err := run("publish", "--id", "22222222222222222222222222222222"); err != nil {
		t.Fatalf("publish failed: %v", err)
	}

	if len(seen) != 4 {
		t.Fatalf("expected 4 requests, got %d", len(seen))
	}
	if seen[0].auth != "Bearer editor-secret-token" || seen[0].body["base64"] != base64.StdEncoding.EncodeToString(sample) {
		t.Fatalf("unexpected file upload request: %+v", seen[0])
	}
	if seen[1].body["url"] != "https://cdn.example.com/cover.png" || seen[1].body["base64"] != nil {
		t.Fatalf("unexpected url upload request: %+v", seen[1])
	}
	if seen[2].body["format"] != "webp" || seen[2].body["resize"] != float64(512) {
		t.Fatalf("unexpected render request: %+v", seen[2])
	}
	if seen[3].auth != "Bearer admin-secret-token" {
		t.Fatalf("publish must use APP_TOKEN: %+v", seen[3])
	}
}

func TestMediaCLIValidationAndNoLeak(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://other.example/evil", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("APP_MANAGE_ADDR", srv.URL)
	t.Setenv("APP_EDITOR_TOKEN", "super-secret-editor")

	run := func(args ...string) error {
		cmd := MediaCommand()
		cmd.SetOut(new(bytes.Buffer))
		cmd.SetErr(new(bytes.Buffer))
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	if err := run("upload"); err == nil {
		t.Fatal("expected error with neither file nor --url")
	}
	dir := t.TempDir()
	big := filepath.Join(dir, "big.png")
	if err := os.WriteFile(big, make([]byte, maxMediaBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run("upload", big); err == nil {
		t.Fatal("expected error for oversized file")
	}
	if err := run("upload", "--url", "https://example.com/a.png", big); err == nil {
		t.Fatal("expected error when both file and --url provided")
	}
	if err := run("upload", "--url", "https://example.com/a.png"); err == nil || strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), "other.example") {
		t.Fatalf("redirect should fail cleanly without leaking token/target: %v", err)
	}
}
