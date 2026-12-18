package mcp_test

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/api"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

func TestRepeaterLifecycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	doc := `name: posts
fields:
  blocks: {type: repeater, fields: {title: {type: string, required: true}, content: {type: markdown}}}
  notes: {type: repeater, private: true, fields: {text: {type: string}}}`
	if err := os.WriteFile(filepath.Join(dir, "posts.yaml"), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	schema, err := core.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:", schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	public, _, rpc := api.New(schema, db, nil, "test", "")
	call := func(name, args string) core.Data {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/mcp", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer test")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		rpc.ServeHTTP(w, r)
		var msg core.Data
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &msg) != nil || msg["result"] == nil {
			t.Fatal(w.Body)
		}
		return msg["result"].(core.Data)
	}
	result := call("collection_describe", `{"collection":"posts"}`)
	collection := result["structuredContent"].(core.Data)["collection"].(core.Data)
	blocks := collection["fields"].(core.Data)["blocks"].(core.Data)
	fields := blocks["fields"].(core.Data)
	if blocks["type"] != "repeater" || blocks["max"] != float64(100) || fields["title"].(core.Data)["required"] != true || fields["content"].(core.Data)["type"] != "markdown" {
		t.Fatal(blocks)
	}
	created := call("content_create", `{"collection":"posts","data":{"blocks":[{"title":"visible"}],"notes":[{"text":"hidden"}]}}`)
	if created["structuredContent"] == nil {
		t.Fatal(created)
	}
	invalid := call("content_patch", `{"collection":"posts","id":1,"revision":1,"data":{"blocks":[{"content":"missing title"}]}}`)
	if invalid["isError"] != true {
		t.Fatal(invalid)
	}
	published := call("content_publish", `{"collection":"posts","id":1,"revision":1}`)
	if published["structuredContent"] == nil {
		t.Fatal(published)
	}
	w := httptest.NewRecorder()
	public.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/posts/1", nil))
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "visible") || strings.Contains(body, "notes") || strings.Contains(body, "hidden") {
		t.Fatal(body)
	}
}
