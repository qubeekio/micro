package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/media"
	"github.com/qubeekio/micro/internal/store"
)

func moduleRequest(h http.Handler, method, path, body, token, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestModuleRoutes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cfg := &config.Config{SchemaDir: t.TempDir(), DataDir: t.TempDir(), PublicEnabled: true, ManageEnabled: true, MCPEnabled: true, Token: strings.Repeat("a", 32), EditorToken: strings.Repeat("e", 32)}
	if err := os.WriteFile(filepath.Join(cfg.SchemaDir, "posts.yaml"), []byte("name: posts\nfields: {title: {type: string}}"), 0600); err != nil {
		t.Fatal(err)
	}
	var public Reader
	ext := Extension{Public: func(_ *http.ServeMux, reader Reader, schema core.Schema) error {
		if len(schema) != 1 || schema["posts"].Name != "posts" {
			t.Errorf("unexpected host schema: %v", schema)
		}
		public = reader
		return nil
	}}
	var mounted *Runtime
	mod := Module{Collections: map[string]string{"notes": "name: notes\nfields: {title: {type: string}}"}}
	mod.Mount = func(rt *Runtime, routes Routes) error {
		mounted = rt
		if routes.IssuePreview != nil || routes.ReadPreview != nil {
			t.Error("preview enabled without configuration")
		}
		private := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !routes.IsAdmin(r.Context()) {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
		routes.Management("GET /module", private)
		routes.MCP("GET /module", private)
		routes.Public("GET /module", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if routes.IsAdmin(r.Context()) {
				t.Error("public handler got admin privileges")
			}
			w.WriteHeader(http.StatusOK)
		}))
		return nil
	}
	rt, err := OpenWith(cfg, ext, store.Options{}, mod)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	m, err := media.New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	eps, err := runtimeRoutes(cfg, rt, m, []Module{mod})
	if err != nil || mounted == nil || mounted.Storage() != rt.Storage() || public == nil {
		t.Fatalf("expected both hooks on shared storage: %v", err)
	}
	h := map[string]http.Handler{}
	for _, ep := range eps {
		h[ep.name] = ep.handler
	}
	for _, name := range []string{"management", "mcp"} {
		for _, tc := range []struct {
			token, origin string
			status        int
		}{{"", "", 401}, {"wrong", "", 401}, {cfg.Token, "https://example.org", 403}, {cfg.EditorToken, "", 202}, {cfg.Token, "", 204}} {
			w := moduleRequest(h[name], "GET", "/module", "", tc.token, tc.origin)
			if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s: expected %d and no-store, got %d %v", name, tc.status, w.Code, w.Header())
			}
		}
	}
	if w := moduleRequest(h["public"], "GET", "/module", "", "", ""); w.Code != 200 {
		t.Errorf("public handler: %d", w.Code)
	}
	draft, err := mounted.Write(ctx, Mutation{Actor: "admin", Collection: "notes", Action: "create", Data: core.Data{"title": "module-only"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mounted.Write(ctx, Mutation{Actor: "admin", Collection: "notes", Action: "publish", ID: draft.ID, Revision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	for _, reader := range []Reader{rt.Reader(), public} {
		if _, err := reader.Get(ctx, "notes", draft.ID, false); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("host reader fetched a module record: %v", err)
		}
		if _, err := reader.List(ctx, "notes", core.Query{}, true); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("host reader listed module records: %v", err)
		}
	}
	for _, tc := range []struct {
		listener, method, path, body string
		status                       int
	}{
		{"management", "POST", "/manage/posts", `{"title":"draft"}`, 201},
		{"public", "GET", "/api/v1/posts", "", 200},
		{"public", "GET", "/api/v1/notes", "", 404},
		{"public", "GET", fmt.Sprintf("/api/v1/notes/%d", draft.ID), "", 404},
		{"management", "GET", "/manage", "", 200},
		{"management", "GET", "/manage/notes", "", 404},
		{"management", "GET", "/manage/notes/schema", "", 404},
		{"management", "POST", "/manage/notes", `{"title":"blocked"}`, 404},
	} {
		w := moduleRequest(h[tc.listener], tc.method, tc.path, tc.body, cfg.Token, "")
		if w.Code != tc.status || strings.Contains(w.Body.String(), "notes") || strings.Contains(w.Body.String(), "module-only") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
	}
	for tool, args := range map[string]string{"content_list": `{"collection":"notes"}`, "content_create": `{"collection":"notes","data":{"title":"blocked"}}`} {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, args)
		w := moduleRequest(h["mcp"], "POST", "/mcp", body, cfg.Token, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"isError":true`) || !strings.Contains(w.Body.String(), core.ErrNotFound.Error()) {
			t.Errorf("%s: %d %s", tool, w.Code, w.Body)
		}
	}
	if page, err := rt.Storage().List(ctx, "notes", core.Query{}, false); err != nil || page.Total != 1 {
		t.Fatalf("unexpected module contents: %+v, %v", page, err)
	}
}

func TestModuleRouteConflict(t *testing.T) {
	t.Parallel()
	m, err := media.New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	cfg := &config.Config{PublicEnabled: true}
	for _, patterns := range [][]string{{"GET /module", "GET /module"}, {"GET /healthz"}} {
		mod := Module{Mount: func(_ *Runtime, r Routes) error {
			for _, pattern := range patterns {
				r.Public(pattern, http.NotFoundHandler())
			}
			return nil
		}}
		if eps, err := runtimeRoutes(cfg, &Runtime{}, m, []Module{mod}); eps != nil || !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("registration conflict %v: %v, %v", patterns, eps, err)
		}
	}
}
