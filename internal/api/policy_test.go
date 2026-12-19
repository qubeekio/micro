package api

import (
	"context"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

func TestPolicyAcrossTransports(t *testing.T) {
	t.Parallel()
	schema := core.Schema{"posts": {Name: "posts", Fields: map[string]core.Field{"title": {Type: "string"}}}}
	calls := 0
	db, err := store.OpenWith("sqlite", ":memory:", schema, store.Options{Policy: func(_ context.Context, _ *store.Store, c store.Change) error {
		if c.Action == "publish" {
			calls++
			return core.ErrForbidden
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	draft, err := db.Write(t.Context(), "admin", "create", "posts", 0, 0, 0, core.Data{"title": "draft"})
	if err != nil || draft.ID != 1 {
		t.Fatal(draft, err)
	}
	_, rest, tools := New(schema, db, new(fake), "a", "e")
	if w := request(rest, "POST", "/manage/posts/1/publish", "a", "1", ""); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	if w := rpc(tools, "a", "content_publish", `{"collection":"posts","id":1,"revision":1}`); !strings.Contains(w.Body.String(), `"isError":true`) {
		t.Fatal(w.Body)
	}
	got, err := db.Get(t.Context(), "posts", draft.ID, false)
	if err != nil || got.Revision != 1 || calls != 2 {
		t.Fatal(got, err, calls)
	}
}
