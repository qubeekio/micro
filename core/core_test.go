package core_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qubeekio/micro/core"
	//lint:ignore SA1019 Exercise source compatibility of the legacy facade with the supported SDK.
	micro "github.com/qubeekio/micro/micro-core"
)

func TestEmbedded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "posts.yaml"), []byte(`name: posts
fields:
  title: {type: string, required: true}
  note: {type: string, private: true}
`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &micro.Config{SchemaDir: dir, DataDir: filepath.Join(dir, "data")}
	ext := micro.Extension{
		Public: func(*http.ServeMux, micro.Reader, micro.Schema) error {
			t.Fatal("embedded mode registered HTTP routes")
			return nil
		},
		BeforeWrite: func(_ context.Context, m micro.Mutation) error {
			if m.Actor == "blocked" {
				return micro.ErrForbidden
			}
			if m.Action == "create" {
				m.Data["note"] = "private"
			}
			return nil
		},
	}
	server := *cfg
	server.ManageEnabled, server.ManageAddr = true, "127.0.0.1:0"
	server.DBDriver, server.DBDSN = "sqlite", ":memory:"
	// Never start a listener if the token check regresses.
	server.SchemaDir = filepath.Join(dir, "missing")
	if err := core.Run(&server, ext); err == nil || !strings.Contains(err.Error(), "APP_TOKEN") {
		t.Fatalf("expected credential error before schema load, got %v", err)
	}
	r, err := core.Open(cfg, ext)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	reader := r.Reader()
	draft, err := r.Write(ctx, core.Mutation{Actor: "editor", Action: "create", Collection: "posts", Data: core.Data{"title": "first"}})
	if err != nil || draft.Revision != 1 || draft.Data["note"] != "private" {
		t.Fatal(draft, err)
	}
	if _, err := reader.Get(ctx, "posts", draft.ID, false); !errors.Is(err, micro.ErrNotFound) {
		t.Fatal("visible draft", err)
	}
	change := core.Mutation{Actor: "blocked", Action: "publish", Collection: "posts", ID: draft.ID, Revision: 1}
	if _, err := r.Write(ctx, change); !errors.Is(err, core.ErrForbidden) {
		t.Fatal("policy ignored", err)
	}
	change.Actor = "admin"
	live, err := r.Write(ctx, change)
	if err != nil || !live.Published || live.Revision != 2 {
		t.Fatal(live, err)
	}
	if _, err := r.Write(ctx, change); !errors.Is(err, micro.ErrConflict) {
		t.Fatal("stale revision", err)
	}
	change.Action, change.Revision, change.Data = "patch", 2, core.Data{"title": ""}
	if _, err := r.Write(ctx, change); !errors.Is(err, micro.ErrInvalid) {
		t.Fatal("required validation", err)
	}
	change.Data["title"] = "draft"
	if _, err := r.Write(ctx, change); err != nil {
		t.Fatal(err)
	}
	page, err := reader.List(ctx, "posts", core.Query{}, false)
	if err != nil || len(page.Items) != 1 || page.Items[0].Data["title"] != "first" || len(page.Items[0].Data) != 1 {
		t.Fatal(page, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Get(ctx, "posts", draft.ID, false); err == nil {
		t.Fatal("reader survived Close")
	}
	change.Revision = 3
	if _, err := r.Write(ctx, change); err == nil {
		t.Fatal("writer survived Close")
	}
	reopened, err := core.Open(cfg, core.Extension{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Reader().Get(ctx, "posts", draft.ID, false)
	if err != nil || got.Revision != 2 || got.Actor != "" || got.Action != "" || got.Data["title"] != "first" || len(got.Data) != 1 {
		t.Fatal(got, err)
	}
}
