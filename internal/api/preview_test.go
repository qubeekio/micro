package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

func TestPreviewLink(t *testing.T) {
	t.Parallel()
	fields := map[string]core.Field{"title": {Type: "string"}, "notes": {Type: "string", Private: true}}
	schema := core.Schema{"posts": {Name: "posts", Fields: fields}}
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := PreviewConfig{URL: "https://site.test/review", Secret: strings.Repeat("s", 32)}
	pub, manage, mcp := New(schema, db, nil, "a", "e", cfg)
	const issue = "/manage/posts/1/preview"
	const read = "/api/v1/preview/content"
	check := func(h http.Handler, method, path, token, rev, body string, want int) string {
		t.Helper()
		w := request(h, method, path, token, rev, body)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, path, w.Code, want)
		}
		if path == read && (!strings.Contains(w.Header().Get("Cache-Control"), "no-store") || !strings.Contains(w.Header().Get("X-Robots-Tag"), "noindex")) {
			t.Fatal("cache or indexing permitted")
		}
		return w.Body.String()
	}
	check(manage, "POST", "/manage/posts", "e", "", `{"title":"first","notes":"secret"}`, 201)
	check(manage, "POST", issue, "", "1", "", 401)
	check(manage, "POST", issue, "e", "", "", 428)
	check(manage, "POST", issue, "e", "1", `{"url":"https://evil.test"}`, 400)
	check(manage, "POST", issue, "e", "2", "", 404)
	var link struct {
		URL, Token string
		Expires    time.Time `json:"expires_at"`
	}
	before := time.Now()
	body := check(manage, "POST", issue, "e", "1", "", 200)
	if json.Unmarshal([]byte(body), &link) != nil || link.Token == "" || link.URL != cfg.URL+"#preview="+link.Token || link.Expires.Before(before.Add(previewTTL-time.Second)) || link.Expires.After(time.Now().Add(previewTTL)) {
		t.Fatal("invalid preview link")
	}
	if _, ok := cfg.verify(link.Token, link.Expires); ok {
		t.Fatal("expired token accepted")
	}
	if _, ok := cfg.verify(link.Token, link.Expires.Add(-time.Second)); !ok {
		t.Fatal("valid token rejected")
	}
	check(manage, "PATCH", "/manage/posts/1", "e", "1", `{"title":"second"}`, 200)
	check(pub, "GET", "/api/v1/posts/1", "", "", "", 404)
	check(manage, "GET", "/manage/posts/1", link.Token, "", "", 401)
	for _, bad := range []string{"", "a", "e", link.Token + "x", "x" + link.Token} {
		check(pub, "GET", read, bad, "", "", 401)
	}
	check(pub, "GET", read+"?locale=other", link.Token, "", "", 400)
	if got := check(pub, "GET", read, link.Token, "", "", 200); strings.TrimSpace(got) != `{"collection":"posts","data":{"title":"first"},"id":1,"revision":1}` {
		t.Fatal("unexpected preview shape or data")
	}
	if got := rpc(mcp, "e", "content_preview", `{"collection":"posts","id":1,"revision":1}`); got.Code != 200 || !strings.Contains(got.Body.String(), cfg.URL+"#preview=") {
		t.Fatal("MCP preview failed")
	}
	rotated := cfg
	rotated.Secret = strings.Repeat("r", 32)
	other, _, _ := New(schema, db, nil, "a", "e", rotated)
	check(other, "GET", read, link.Token, "", "", 401)
	_, off, _ := New(schema, db, nil, "a", "e")
	check(off, "POST", issue, "a", "1", "", 404)
	fields["notes"] = core.Field{Type: "string"}
	check(pub, "GET", read, link.Token, "", "", 404)
	fields["notes"] = core.Field{Type: "string", Private: true}
	check(manage, "DELETE", "/manage/posts/1", "a", "2", "", 200)
	check(pub, "GET", read, link.Token, "", "", 404)
}

func TestSharedStoreIsolation(t *testing.T) {
	t.Parallel()
	fields := map[string]core.Field{"title": {Type: "string"}}
	posts := core.Collection{Name: "posts", Fields: fields}
	pages := core.Collection{Name: "pages", Fields: fields}
	all := core.Schema{"posts": posts, "pages": pages}
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), all)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := PreviewConfig{URL: "https://site.test/review", Secret: strings.Repeat("s", 32)}
	if issue, read := NewPreview(all, db, PreviewConfig{}, "a", "e"); issue != nil || read != nil {
		t.Fatal("disabled preview returned handlers")
	}
	seedPublic, seed, _ := New(all, db, nil, "a", "e", cfg)
	if w := request(seed, "POST", "/manage/pages", "a", "", `{"title":"draft"}`); w.Code != 201 {
		t.Fatalf("seed page: %d", w.Code)
	}
	if w := request(seed, "POST", "/manage/pages/1/publish", "a", "1", ""); w.Code != 200 {
		t.Fatalf("publish: %d", w.Code)
	}
	if w := request(seedPublic, "GET", "/api/v1/pages/1", "", "", ""); w.Code != 200 {
		t.Fatalf("published page: %d", w.Code)
	}
	post, err := db.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"title": "post"})
	if err != nil {
		t.Fatal(err)
	}
	pub, manage, mcp := New(core.Schema{"posts": posts}, db, nil, "a", "e", cfg)
	issue, read := NewPreview(core.Schema{"pages": pages}, db, cfg, "a", "e")
	if issue == nil || read == nil {
		t.Fatal("missing preview handlers")
	}
	if _, err := issue(t.Context(), "posts", post.ID, 1); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("foreign collection: %v", err)
	}
	link, err := issue(t.Context(), "pages", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := link["token"].(string)
	if token == "" || link["url"] != cfg.URL+"#preview="+token || link["expires_at"] == nil {
		t.Fatal("invalid preview response")
	}
	if w := request(read, "GET", "/review", token, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"title":"draft"`) {
		t.Fatalf("own preview: %d", w.Code)
	}
	w := request(manage, "POST", fmt.Sprintf("/manage/posts/%d/preview", post.ID), "e", "1", "")
	var postLink struct{ Token string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &postLink) != nil || postLink.Token == "" {
		t.Fatal("missing post link")
	}
	for name, status := range map[string]int{
		"foreign post link":  request(read, "GET", "/review", postLink.Token, "", "").Code,
		"foreign page link":  request(pub, "GET", "/api/v1/preview/content", token, "", "").Code,
		"public read":        request(pub, "GET", "/api/v1/pages/1", "", "", "").Code,
		"management read":    request(manage, "GET", "/manage/pages/1", "a", "", "").Code,
		"management write":   request(manage, "POST", "/manage/pages", "a", "", `{"title":"new"}`).Code,
		"management preview": request(manage, "POST", "/manage/pages/1/preview", "a", "1", "").Code,
	} {
		if status != 404 {
			t.Errorf("%s: got %d, want 404", name, status)
		}
	}
	for tool, args := range map[string]string{
		"content_get":     `{"collection":"pages","id":1}`,
		"content_create":  `{"collection":"pages","data":{"title":"new"}}`,
		"content_preview": `{"collection":"pages","id":1,"revision":1}`,
	} {
		if w := rpc(mcp, "a", tool, args); w.Code != 200 || !strings.Contains(w.Body.String(), `"isError":true`) {
			t.Errorf("%s: expected tool error", tool)
		}
	}
}
