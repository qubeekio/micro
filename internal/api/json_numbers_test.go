package api

import (
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

func TestUnsafeJSONNumbers(t *testing.T) {
	t.Parallel()
	schema := core.Schema{"posts": {Name: "posts", Fields: map[string]core.Field{"meta": {Type: "json"}}, Filters: []string{"meta"}}}
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pub, manage, mcp := New(schema, db, nil, "a", "e")
	for _, n := range []string{"9007199254740993", "-9007199254740992", "1.00000000000000001", "1e-500"} {
		meta := `[{"n":` + n + `}]`
		data := `{"meta":` + meta + `}`
		if w := request(manage, "POST", "/manage/posts", "e", "", data); w.Code != 400 {
			t.Errorf("REST accepted %s: %d", n, w.Code)
		}
		if w := rpc(mcp, "e", "content_create", `{"collection":"posts","data":`+data+`}`); !strings.Contains(w.Body.String(), `"code":-32602`) {
			t.Errorf("MCP accepted %s: %s", n, w.Body)
		}
		if w := request(pub, "GET", "/api/v1/posts?filter[meta]="+url.QueryEscape(meta), "", "", ""); w.Code != 400 {
			t.Errorf("filter accepted %s: %d", n, w.Code)
		}
		if _, err := db.Write(t.Context(), "editor", "create", "posts", 0, 0, 0, core.Data{"meta": json.RawMessage(meta)}); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("store accepted %s: %v", n, err)
		}
	}
	if page, err := db.List(t.Context(), "posts", core.Query{}, false); err != nil || page.Total != 0 {
		t.Fatalf("unexpected write: %+v %v", page, err)
	}
	const meta = `[{"n":9007199254740991,"price":0.1}]`
	if w := request(manage, "POST", "/manage/posts", "e", "", `{"meta":`+meta+`}`); w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	if page, err := db.List(t.Context(), "posts", core.Query{Filter: map[string]string{"meta": meta}}, false); err != nil || page.Total != 1 {
		t.Fatalf("safe filter: %+v %v", page, err)
	}
}
