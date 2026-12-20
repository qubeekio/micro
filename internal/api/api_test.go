package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

type fake struct {
	public               bool
	locale               string
	items                []core.Record
	query                core.Query
	actor, action, name  string
	id, revision, target int64
	data                 core.Data
	err                  error
}

func (f *fake) List(ctx context.Context, name string, q core.Query, public bool) (core.Page, error) {
	f.locale = core.Locale(ctx)
	f.name, f.query, f.public = name, q, public
	return core.Page{Items: append([]core.Record{}, f.items...), Total: len(f.items)}, f.err
}
func (f *fake) Get(ctx context.Context, name string, id int64, public bool) (core.Record, error) {
	f.locale = core.Locale(ctx)
	f.name, f.id, f.public = name, id, public
	return core.Record{ID: id, Revision: 3, Published: public, Data: core.Data{}}, f.err
}
func (f *fake) History(ctx context.Context, name string, id int64) ([]core.Record, error) {
	f.locale = core.Locale(ctx)
	f.name, f.id = name, id
	return []core.Record{}, f.err
}
func (f *fake) Write(ctx context.Context, actor, action, name string, id, revision, target int64, data core.Data) (core.Record, error) {
	f.locale = core.Locale(ctx)
	f.actor, f.action, f.name, f.id, f.revision, f.target, f.data = actor, action, name, id, revision, target, data
	return core.Record{ID: 5, Revision: revision + 1, Data: data, Actor: actor, Action: action}, f.err
}
func (f *fake) Call(_ context.Context, action string, data core.Data) (core.Data, error) {
	f.action, f.data = action, data
	return core.Data{"id": "img"}, f.err
}
func handlers(f *fake) (*http.ServeMux, *http.ServeMux, *http.ServeMux) {
	return New(core.Schema{"posts": {Name: "posts"}}, f, f, "a", "e")
}
func request(h http.Handler, method, path, token, revision, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if revision != "" {
		r.Header.Set("If-Match", revision)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func rpc(h http.Handler, token, name, args string) *httptest.ResponseRecorder {
	return request(h, "POST", "/mcp", token, "", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args))
}
func TestMuxIsolation(t *testing.T) {
	t.Parallel()
	public, manage, mcp := handlers(new(fake))
	for _, tc := range []struct {
		name      string
		h         http.Handler
		rest, rpc int
	}{
		{"public", public, 404, 404},
		{"manage", manage, 200, 404},
		{"mcp", mcp, 404, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if w := request(tc.h, "GET", "/manage", "a", "", ""); w.Code != tc.rest {
				t.Errorf("GET /manage returned %d, want %d", w.Code, tc.rest)
			}
			if w := rpc(tc.h, "a", "site_describe", `{}`); w.Code != tc.rpc {
				t.Errorf("POST /mcp returned %d, want %d", w.Code, tc.rpc)
			}
		})
	}
}

func TestReads(t *testing.T) {
	t.Parallel()
	f := new(fake)
	p, m, mcp := handlers(f)
	for path, want := range map[string]string{"/manage": `"collections":`, "/manage/posts/schema": `"collection":`, "/manage/posts/5/history": `"items":[]`, "/manage/posts/5": `"published":false`, "/manage/posts": `"total":0`} {
		if w := request(m, "GET", path, "e", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), want) || f.public {
			t.Fatal(path, w)
		}
	}
	if w := request(p, "GET", "/api/v1/posts/5", "a", "", ""); w.Code != 200 || !f.public || f.id != 5 || w.Header().Get("ETag") != `"3"` {
		t.Fatal(w)
	}
	w := request(p, "GET", "/api/v1/posts?q=test&sort=-title&filter[tag]=foo&limit=2&offset=8", "", "", "")
	if w.Code != 200 || !f.public || f.query.Q != "test" || f.query.Sort != "-title" || f.query.Filter["tag"] != "foo" || f.query.Offset != 8 || f.query.Limit != 2 {
		t.Fatal(w, f)
	}
	w = rpc(mcp, "e", "content_list", `{"collection":"posts","filter":{"tag":"foo"},"limit":3}`)
	if !strings.Contains(w.Body.String(), `"structuredContent"`) || f.public || f.query.Filter["tag"] != "foo" || f.query.Limit != 3 {
		t.Fatal(w, f)
	}
}
func TestMutations(t *testing.T) {
	t.Parallel()
	f := new(fake)
	_, m, mcp := handlers(f)
	w := request(m, "POST", "/manage/posts", "e", "", `{"title":"draft"}`)
	if w.Code != 201 || f.actor != "editor" || f.data["title"] != "draft" || f.action != "create" || w.Header().Get("ETag") != `"1"` {
		t.Fatal(w, f)
	}
	w = request(m, "PATCH", "/manage/posts/5", "e", `"3"`, `{"title":"new"}`)
	if w.Code != 200 || f.id != 5 || f.revision != 3 || f.action != "patch" || f.data["title"] != "new" {
		t.Fatal(w, f)
	}
	w = request(m, "POST", "/manage/posts/5/restore", "e", "4", `{"target":2}`)
	if w.Code != 200 || f.target != 2 || f.revision != 4 || f.action != "restore" {
		t.Fatal(w, f)
	}
	w = rpc(mcp, "e", "content_restore", `{"collection":"posts","id":5,"revision":8,"target":3}`)
	if !strings.Contains(w.Body.String(), `"revision":9`) || f.actor != "editor" || f.target != 3 || f.revision != 8 {
		t.Fatal(w, f)
	}
}
func TestAuthenticate(t *testing.T) {
	t.Parallel()
	if IsAdmin(t.Context()) {
		t.Fatal("anonymous context has admin rights")
	}
	h := Authenticate("a", "e", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if IsAdmin(r.Context()) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	for token, want := range map[string]int{"": 401, "invalid": 401, "e": 403, "a": 204} {
		if w := request(h, "GET", "/", token, "", ""); w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("got %d, want %d with no-store", w.Code, want)
		}
	}
}

func TestPermissions(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"publish", "unpublish", "delete", "media_publish"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f := new(fake)
			_, m, mcp := handlers(f)
			method, path, body := "POST", "/manage/posts/5/"+action, ""
			tool, args := "content_"+action, `{"collection":"posts","id":5,"revision":3}`
			if action == "delete" {
				method, path = "DELETE", "/manage/posts/5"
			}
			if action == "media_publish" {
				path, tool, args = "/manage/media/publish", action, `{"id":"img"}`
				body = args
			}
			if w := request(m, method, path, "e", "3", body); w.Code != 403 || f.action != "" {
				t.Fatal(w.Code, f.action)
			}
			if w := rpc(mcp, "e", tool, args); !strings.Contains(w.Body.String(), `"isError":true`) || f.action != "" {
				t.Fatal(w, f)
			}
			if w := request(m, method, path, "a", "3", body); w.Code != 200 || f.action != action {
				t.Fatal(w, f)
			}
			f.action = ""
			if w := rpc(mcp, "a", tool, args); !strings.Contains(w.Body.String(), `"structuredContent"`) || f.action != action {
				t.Fatal(w, f)
			}
		})
	}
}
func TestReject(t *testing.T) {
	t.Parallel()
	f := new(fake)
	_, m, mcp := handlers(f)
	for _, tc := range []struct {
		h            http.Handler
		method, path string
	}{{m, "GET", "/manage"}, {m, "GET", "/manage/posts"}, {mcp, "POST", "/mcp"}} {
		for _, token := range []string{"", "invalid"} {
			w := request(tc.h, tc.method, tc.path, token, "", "")
			if w.Code != 401 || w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal(tc.path, w)
			}
		}
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Header.Set("Authorization", "Bearer a")
		r.Header.Set("Origin", "null")
		w := httptest.NewRecorder()
		tc.h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(tc.path, w)
		}
	}
	for _, tc := range []struct {
		method, path, revision, body string
		code                         int
	}{
		{"GET", "/manage/posts?offset=-1", "", "", 400}, {"GET", "/manage/posts?limit=1&limit=2", "", "", 400},
		{"PATCH", "/manage/posts/5", "", "{}", 428}, {"DELETE", "/manage/posts/5", "*", "", 400},
		{"POST", "/manage/posts/5/restore", "2", `{"target":0}`, 400}, {"POST", "/manage/posts/5/publish", "", "", 428},
		{"POST", "/manage/posts", "", `{"title":"` + "\xff" + `"}`, 400}, {"POST", "/manage/posts", "", "null", 400}, {"POST", "/manage/posts", "", "{}{}", 400},
		{"POST", "/manage/posts", "", "{}" + strings.Repeat(" ", 1<<20), 413},
	} {
		if w := request(m, tc.method, tc.path, "a", tc.revision, tc.body); w.Code != tc.code || f.name != "" {
			t.Fatal(tc.path, w.Code, f)
		}
	}
	for _, tc := range []struct {
		err    error
		status int
	}{{core.ErrInvalid, 400}, {core.ErrConflict, 409}, {core.ErrNotFound, 404}, {core.ErrUnavailable, 503}, {context.Canceled, 500}} {
		f.err = fmt.Errorf("private diagnostic: %w", tc.err)
		if w := request(m, "GET", "/manage/posts/5", "a", "", ""); w.Code != tc.status || strings.Contains(w.Body.String(), "diagnostic") {
			t.Fatal(w)
		}
		if w := rpc(mcp, "a", "content_get", `{"collection":"posts","id":5}`); strings.Contains(w.Body.String(), "diagnostic") {
			t.Fatal(w)
		}
	}
}
