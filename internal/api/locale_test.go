package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

func localizedSchema() core.Schema {
	return core.Schema{"posts": {Name: "posts", Singleton: true, I18n: &core.I18n{Default: "ru", Locales: []string{"ru", "en"}}, Fields: map[string]core.Field{"title": {Type: "string", Localized: true}}}}
}

func TestLocaleTransport(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tool, method, path, body, args string
		code                           int
	}{
		{"list", "GET", "", "", ``, 200},
		{"get", "GET", "/5", "", `,"id":5`, 200},
		{"history", "GET", "/5/history", "", `,"id":5`, 200},
		{"create", "POST", "", `{"title":"Hi"}`, `,"data":{"title":"Hi"}`, 201},
		{"patch", "PATCH", "/5", `{"title":"Hi"}`, `,"id":5,"revision":3,"data":{"title":"Hi"}`, 200},
		{"restore", "POST", "/5/restore", `{"target":1}`, `,"id":5,"revision":3,"target":1`, 200},
		{"publish", "POST", "/5/publish", "", `,"id":5,"revision":3`, 200},
		{"unpublish", "POST", "/5/unpublish", "", `,"id":5,"revision":3`, 200},
		{"delete", "DELETE", "/5", "", `,"id":5,"revision":3`, 200},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			t.Parallel()
			f := new(fake)
			_, m, h := New(localizedSchema(), f, nil, "a", "e")
			w := request(m, tc.method, "/manage/posts"+tc.path+"?locale=en", "a", "3", tc.body)
			if w.Code != tc.code || f.locale != "en" || tc.tool == "list" && f.query.Locale != "en" {
				t.Fatal(w, f)
			}
			*f = fake{}
			w = rpc(h, "a", "content_"+tc.tool, `{"collection":"posts","locale":"en"`+tc.args+`}`)
			if !strings.Contains(w.Body.String(), `"structuredContent"`) || f.locale != "en" || tc.tool == "list" && f.query.Locale != "en" {
				t.Fatal(w, f)
			}
		})
	}
}

func TestPublicSingleton(t *testing.T) {
	t.Parallel()
	f := new(fake)
	p, _, _ := New(localizedSchema(), f, nil, "a", "e")
	const path = "/api/v1/posts?locale=en"
	if w := request(p, "GET", path, "", "", ""); w.Code != 404 {
		t.Fatal(w)
	}
	f.items = []core.Record{{ID: 5, Revision: 3, Locale: "en", AvailableLocales: []string{"ru", "en"}, SourceRevision: 2}}
	w := request(p, "GET", path, "", "", "")
	if w.Code != 200 || !f.public || f.locale != "en" || f.query.Locale != "en" || w.Header().Get("ETag") == "" || strings.Contains(w.Body.String(), `"items"`) {
		t.Fatal(w, f)
	}
	for _, key := range []string{`"locale":"en"`, `"available_locales":["ru","en"]`, `"source_revision":2`} {
		if !strings.Contains(w.Body.String(), key) {
			t.Fatal(key, w.Body)
		}
	}
	etag := w.Header().Get("ETag")
	if again := request(p, "GET", path, "", "", ""); again.Header().Get("ETag") != etag {
		t.Fatal("unstable ETag")
	}
	f.items[0].Data = core.Data{"shared": "updated"}
	if changed := request(p, "GET", path, "", "", ""); changed.Header().Get("ETag") == etag {
		t.Fatal("stale ETag")
	}
	if w := request(p, "GET", "/api/v1/posts/5?locale=en", "", "", ""); w.Code != 200 || f.locale != "en" || !f.public {
		t.Fatal(w, f)
	}
}

func TestTranslations(t *testing.T) {
	t.Parallel()
	f := new(fake)
	_, m, h := New(localizedSchema(), f, nil, "a", "e")
	const path = "/manage/posts/5/translations?locale=en"
	const body = `{"title":"Hi"}`
	for _, tc := range []struct {
		token, revision, url string
		code                 int
	}{
		{"", "3", path, 401}, {"e", "", path, 428}, {"e", "3", path + "&locale=ru", 400}, {"e", "3", "/manage/posts/5/translations?locale=ru", 400},
	} {
		if w := request(m, "POST", tc.url, tc.token, tc.revision, body); w.Code != tc.code || f.action != "" {
			t.Fatal(w, f)
		}
	}
	w := request(m, "POST", path, "e", `"3"`, body)
	if w.Code != 201 || f.action != "translate" || f.id != 5 || f.revision != 3 || f.locale != "en" || f.actor != "editor" || f.data["title"] != "Hi" {
		t.Fatal(w, f)
	}
	*f = fake{}
	w = rpc(h, "e", "translation_create", `{"collection":"posts","locale":"en","id":5,"revision":3,"data":`+body+`}`)
	if !strings.Contains(w.Body.String(), `"structuredContent"`) || f.action != "translate" || f.id != 5 || f.revision != 3 || f.locale != "en" || f.data["title"] != "Hi" {
		t.Fatal(w, f)
	}
	if w := rpc(h, "e", "locales_list", `{}`); !strings.Contains(w.Body.String(), `"locales":["ru","en"]`) {
		t.Fatal(w)
	}
	for _, url := range []string{"/manage/posts/translations", "/manage/posts/5/diff"} {
		if w := request(m, "GET", url+"?locale=en", "", "", ""); w.Code != 401 {
			t.Fatal(w)
		}
		for _, suffix := range []string{"", "?locale=ru", "?locale=en&locale=ru"} {
			if w := request(m, "GET", url+suffix, "e", "", ""); w.Code != 400 {
				t.Fatal(w)
			}
		}
	}
}

func TestTranslationReportsSQLite(t *testing.T) {
	t.Parallel()
	schema := localizedSchema()
	db, err := store.Open(":memory:", schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, m, h := New(schema, db, nil, "a", "e")
	rest := func(method, path, revision, body string, want int, fragment string) {
		t.Helper()
		w := request(m, method, "/manage/posts"+path, "e", revision, body)
		if w.Code != want || !strings.Contains(w.Body.String(), fragment) {
			t.Fatal(path, w.Code, w.Body)
		}
	}
	report := func(tool, args, fragment string) {
		t.Helper()
		w := rpc(h, "e", "translation_"+tool, `{"collection":"posts","locale":"en"`+args+`}`)
		if !strings.Contains(w.Body.String(), fragment) {
			t.Fatal(tool, w.Body)
		}
	}
	rest("POST", "", "", `{"title":"Первый"}`, 201, `"id":1`)
	rest("GET", "/translations?locale=en&state=missing&offset=0&limit=100", "", "", 200, `"status":"missing"`)
	rest("GET", "/translations?locale=en&state=invalid", "", "", 400, "")
	report("missing", "", `"total":1`)
	report("outdated", "", `"total":0`)
	rest("POST", "/1/translations?locale=en", "2", `{"title":"First"}`, 409, "")
	rest("POST", "/1/translations?locale=en", "1", `{"title":"First"}`, 201, `"source_revision":1`)
	report("status", "", `"status":"draft"`)
	rest("PATCH", "/1", "1", `{"title":"Второй"}`, 200, `"revision":2`)
	report("missing", "", `"total":0`)
	report("outdated", "", `"status":"outdated"`)
	rest("GET", "/translations?locale=en&state=outdated&offset=1", "", "", 200, `"items":[]`)
	rest("GET", "/1/diff?locale=en", "", "", 200, `"before":"Первый"`)
	report("diff", `,"id":1`, `"after":"Второй"`)
	const path = "/manage/posts/1?locale=en"
	if w := request(m, "GET", path, "e", "", ""); w.Code != 200 || w.Header().Get("ETag") != "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w)
	}
	patch := func(url string, want int, source ...string) {
		t.Helper()
		r := httptest.NewRequest("PATCH", url, strings.NewReader(`{"title":"Second"}`))
		r.Header.Set("Authorization", "Bearer e")
		r.Header.Set("If-Match", `"1"`)
		r.Header["If-Source-Match"] = source
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %v: got %d, want %d", url, source, w.Code, want)
		}
	}
	for _, bad := range []string{"", "0", "-1", "*", "1,2", `W/"2"`} {
		patch(path, 400, bad)
	}
	patch(path, 400, "2", "2")
	patch("/manage/posts/1?locale=ru", 400, "2")
	patch(path, 409, "1")
	invalid := rpc(h, "e", "content_patch", `{"collection":"posts","locale":"en","id":1,"revision":1,"source_revision":0,"data":{"title":"Invalid"}}`)
	if !strings.Contains(invalid.Body.String(), core.ErrInvalid.Error()) {
		t.Fatal(invalid.Body)
	}
	w := rpc(h, "e", "content_patch", `{"collection":"posts","locale":"en","id":1,"revision":1,"source_revision":1,"data":{"title":"Stale"}}`)
	if !strings.Contains(w.Body.String(), core.ErrConflict.Error()) {
		t.Fatal(w.Body)
	}
	patch(path, 200, `"2"`)
	w = rpc(h, "e", "content_patch", `{"collection":"posts","locale":"en","id":1,"revision":2,"source_revision":2,"data":{"title":"Second!"}}`)
	if !strings.Contains(w.Body.String(), `"revision":3`) {
		t.Fatal(w.Body)
	}
}
