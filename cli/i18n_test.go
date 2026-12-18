package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qubeekio/micro/internal/api"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

func runI18n(op, input string) (string, error) {
	cmd := I18nCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(input))
	cmd.SetArgs([]string{op, "--collection", "posts", "--locale", "en"})
	err := cmd.Execute()
	return out.String(), err
}

func TestI18nStates(t *testing.T) {
	t.Setenv("APP_EDITOR_TOKEN", "")
	t.Setenv("APP_TOKEN", "test-admin")
	for op, state := range map[string]string{"status": "all", "missing": "missing", "outdated": "outdated"} {
		t.Run(op, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.Method != "GET" || r.URL.Path != "/manage/posts/translations" || q.Get("locale") != "en" || q.Get("limit") != "100" || q.Get("state") != state || r.Header.Get("Authorization") != "Bearer test-admin" {
					t.Error("bad list request")
				}
				switch q.Get("offset") {
				case "0":
					io.WriteString(w, `{"items":[{"id":1,"status":"missing"}],"total":2}`)
				case "1":
					io.WriteString(w, `{"items":[{"id":2,"status":"missing"}],"total":2}`)
				default:
					t.Error("wrong offset")
					w.WriteHeader(400)
				}
			}))
			defer s.Close()
			t.Setenv("APP_MANAGE_ADDR", s.Listener.Addr().String())
			out, err := runI18n(op, "")
			var list translationList
			if err != nil || json.Unmarshal([]byte(out), &list) != nil || len(list.Items) != 2 || list.Items[1].ID != 2 || list.Total != 2 {
				t.Fatalf("list %s %v", out, err)
			}
		})
	}
}

func TestI18nDraftRoundTrip(t *testing.T) {
	var writes atomic.Int32
	var changed atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-editor" {
			t.Error("wrong authorization")
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /manage/posts/translations?locale=en&state=all&offset=0&limit=100":
			io.WriteString(w, `{"items":[{"id":1,"source_revision":7,"revision":0,"status":"missing"},{"id":2,"source_revision":7,"revision":3,"status":"outdated"}],"total":2}`)
		case "GET /manage/posts/schema":
			io.WriteString(w, `{"collection":{"i18n":{"default":"ru","locales":["ru","en"]},"fields":{"title":{"localized":true},"notes":{"private":true}}}}`)
		case "GET /manage/posts/1", "GET /manage/posts/2":
			if changed.Load() {
				io.WriteString(w, `{"revision":8}`)
				return
			}
			io.WriteString(w, `{"revision":7,"data":{"title":"Привет","notes":"private"}}`)
		case "GET /manage/posts/2?locale=en":
			io.WriteString(w, `{"revision":3,"data":{"title":"Old","notes":"private"}}`)
		case "POST /manage/posts/1/translations?locale=en", "PATCH /manage/posts/2?locale=en":
			match, source := "7", ""
			if r.Method == "PATCH" {
				match, source = "3", "7"
			}
			body, _ := io.ReadAll(r.Body)
			if r.Header.Get("If-Match") != match || r.Header.Get("If-Source-Match") != source || r.Header.Get("Content-Type") != "application/json" || string(body) != `{"title":"Hello"}` {
				t.Error("wrong draft payload or precondition")
			}
			writes.Add(1)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(400)
		}
	}))
	defer s.Close()
	t.Setenv("APP_MANAGE_ADDR", s.URL)
	t.Setenv("APP_EDITOR_TOKEN", "test-editor")
	t.Setenv("APP_TOKEN", "")
	out, err := runI18n("export", "")
	if err != nil || strings.Contains(out, "private") || !strings.Contains(out, "Привет") || !strings.Contains(out, "Old") {
		t.Fatal(out, err)
	}
	if _, err := runI18n("import", out); err != nil || writes.Load() != 0 {
		t.Fatal("unchanged import touched outdated translation", err)
	}
	input := strings.Replace(out, `"data": {}`, `"data": {"title":"Hello"}`, 1)
	input = strings.Replace(input, "Old", "Hello", 1)
	for _, bad := range []string{input + "{}", strings.Replace(input, "\"en\"", "\"de\"", 1), strings.ReplaceAll(input, "title", "notes"), strings.Replace(input, `"data":`, `"published":true,"data":`, 1)} {
		if _, err := runI18n("import", bad); err == nil {
			t.Error("accepted bad import")
		}
	}
	for _, locale := range []string{"ru", "de"} {
		client, err := newTranslationClient("posts", locale)
		if err != nil {
			t.Fatal(err)
		}
		defer client.http.CloseIdleConnections()
		matching := strings.Replace(input, `"en"`, `"`+locale+`"`, 1)
		if _, err := client.importDrafts(t.Context(), strings.NewReader(matching)); err == nil || !strings.Contains(err.Error(), "non-default") || writes.Load() != 0 {
			t.Fatal("invalid target locale", locale, err)
		}
	}
	changed.Store(true)
	if _, err := runI18n("import", input); err == nil || writes.Load() != 0 {
		t.Fatal("wrote stale data")
	}
	if out, err := runI18n("export", ""); err == nil || out != "" && json.Valid([]byte(out)) {
		t.Fatal("exported stale data")
	}
	changed.Store(false)
	if out, err := runI18n("import", input); err != nil || writes.Load() != 2 {
		t.Fatal(out, err)
	}
}

func TestI18nSQLite(t *testing.T) {
	schema := core.Schema{"posts": {Name: "posts", I18n: &core.I18n{Default: "ru", Locales: []string{"ru", "en"}}, Fields: map[string]core.Field{"title": {Type: "string", Localized: true}, "subtitle": {Type: "string", Localized: true}}}}
	db, err := store.Open(":memory:", schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, management, _ := api.New(schema, db, nil, "a", "e")
	req := httptest.NewRequest("POST", "/manage/posts", strings.NewReader(`{"title":"Привет"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer e")
	w := httptest.NewRecorder()
	management.ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatal(w.Code)
	}
	server := httptest.NewServer(management)
	defer server.Close()
	t.Setenv("APP_MANAGE_ADDR", server.URL)
	t.Setenv("APP_EDITOR_TOKEN", "e")
	t.Setenv("APP_TOKEN", "")
	run := func(op, input string) string {
		t.Helper()
		out, err := runI18n(op, input)
		if err != nil {
			t.Fatal(op, err)
		}
		return out
	}
	missing := run("export", "")
	run("import", strings.Replace(missing, `"data": {}`, `"data": {"title":"Hello"}`, 1))
	draft := run("export", "")
	if !strings.Contains(draft, `"status": "draft"`) {
		t.Fatal(draft)
	}
	run("import", strings.Replace(draft, "Hello", "Updated", 1))
	if !strings.Contains(run("export", ""), "Updated") {
		t.Fatal("patch not saved")
	}
	if _, err := runI18n("import", draft); err == nil || !strings.Contains(err.Error(), "revision changed") {
		t.Fatal("expected conflict", err)
	}
	req = httptest.NewRequest("PATCH", "/manage/posts/1", strings.NewReader(`{"title":"Здравствуйте","subtitle":null}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer e")
	req.Header.Set("If-Match", "1")
	w = httptest.NewRecorder()
	management.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	outdated := run("export", "")
	if !strings.Contains(outdated, `"status": "outdated"`) {
		t.Fatal(outdated)
	}
	run("import", outdated)
	if after := run("export", ""); after != outdated {
		t.Fatal("unchanged import changed status or revision", after)
	}
	run("import", strings.Replace(outdated, "Updated", "Greetings", 1))
	if after := run("export", ""); !strings.Contains(after, `"status": "draft"`) {
		t.Fatal("null subtitle blocked translated title", after)
	}
}

func TestI18nImportAfterDeletion(t *testing.T) {
	schema := core.Schema{"posts": {Name: "posts", I18n: &core.I18n{Default: "ru", Locales: []string{"ru", "en"}}, Fields: map[string]core.Field{"title": {Type: "string", Localized: true}}}}
	db, err := store.Open(":memory:", schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, management, _ := api.New(schema, db, nil, "a", "e")
	server := httptest.NewServer(management)
	defer server.Close()
	t.Setenv("APP_MANAGE_ADDR", server.URL)
	t.Setenv("APP_EDITOR_TOKEN", "e")
	original, err := db.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"title": "Привет"})
	if err != nil {
		t.Fatal(err)
	}
	export := func() string {
		t.Helper()
		out, err := runI18n("export", "")
		if err != nil || !strings.Contains(out, `"status": "missing"`) || !strings.Contains(out, `"data": {}`) {
			t.Fatal(out, err)
		}
		return strings.Replace(out, `"data": {}`, `"data": {"title":"Hello"}`, 1)
	}
	ctx := core.WithLocale(t.Context(), "en")
	input := export()
	for _, rev := range []int64{1, 3} {
		if _, err := runI18n("import", input); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Write(ctx, "admin", "delete", "posts", original.ID, rev, 0, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := runI18n("import", input); err == nil || !strings.Contains(err.Error(), "409") {
			t.Fatal("expected conflict when reusing stale export", err)
		}
		input = export()
		if !strings.Contains(input, fmt.Sprintf(`"revision": %d`, rev+1)) {
			t.Fatal("missing deletion revision", input)
		}
	}
}

func TestI18nPrivateClient(t *testing.T) {
	t.Setenv("APP_MANAGE_ADDR", "")
	t.Setenv("APP_TOKEN", "")
	t.Setenv("APP_EDITOR_TOKEN", "")
	if _, err := runI18n("status", ""); err == nil {
		t.Fatal("missing token")
	}
	t.Setenv("APP_TOKEN", "test-private")
	client, err := newTranslationClient("posts", "en")
	if err != nil || client.base != "http://127.0.0.1:8081/manage/posts" {
		t.Fatal("bad default address")
	}
	if _, err := newTranslationClient("../posts", "en"); err == nil {
		t.Fatal("accepted unsafe path")
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manage/posts/translations" {
			t.Error("followed redirect")
		}
		w.Header().Set("Location", "/test-private")
		w.WriteHeader(307)
		io.WriteString(w, "test-private")
	}))
	defer s.Close()
	for _, addr := range []string{s.URL, "http://test-private@example.com"} {
		t.Setenv("APP_MANAGE_ADDR", addr)
		out, err := runI18n("status", "")
		if err == nil || strings.Contains(out+fmt.Sprint(err), "test-private") {
			t.Fatal("expected sanitized failure")
		}
	}
}
