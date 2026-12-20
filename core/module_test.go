package core_test

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qubeekio/micro/core"
)

func testModule() core.Module {
	return core.Module{Collections: map[string]string{"notes": "name: notes\nfields: {title: {type: string}}"}}
}

func TestModulePolicyComposition(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	var calls []string
	var reject string
	policy := func(scope string) core.TransactionPolicy {
		return func(ctx context.Context, view *core.WriteView, c core.Change) error {
			calls = append(calls, scope+":"+c.Collection)
			if rec, err := view.Revision(ctx, c.Collection, c.ID, c.Revision); err != nil || rec.Action != c.Action {
				t.Fatalf("%s cannot see pending revision: %+v, %v", scope, rec, err)
			}
			if reject == scope {
				return core.ErrForbidden
			}
			return nil
		}
	}
	mod := testModule()
	mod.Policy = policy("module")
	mod.Mount = func(*core.Runtime, core.Routes) error {
		t.Fatal("OpenWith mounted HTTP routes")
		return nil
	}
	other := core.Module{Collections: map[string]string{"tags": "name: tags\nfields: {title: {type: string}}"}, Policy: policy("other")}
	r := openSDK(t, core.WithModule(mod), core.WithPolicy(policy("global")), core.WithModule(other))
	mutate(t, ctx, r, "create", core.Record{}, core.Data{"title": "article"})
	var note core.Record
	for _, name := range []string{"tags", "notes"} {
		rec, err := r.Write(ctx, core.Mutation{Actor: "editor", Action: "create", Collection: name, Data: core.Data{"title": "initial"}})
		if err != nil {
			t.Fatal(err)
		}
		if name == "notes" {
			note = rec
		}
	}
	if !slices.Equal(calls, []string{"global:posts", "global:tags", "other:tags", "global:notes", "module:notes"}) {
		t.Fatalf("unexpected policies: %v", calls)
	}
	for _, tc := range []struct {
		scope string
		want  []string
	}{{"global", []string{"global:notes"}}, {"module", []string{"global:notes", "module:notes"}}} {
		calls, reject = nil, tc.scope
		_, err := r.Write(ctx, core.Mutation{Actor: "editor", Action: "patch", Collection: "notes", ID: note.ID, Revision: note.Revision, Data: core.Data{"title": "rejected"}})
		if !errors.Is(err, core.ErrForbidden) || !slices.Equal(calls, tc.want) {
			t.Fatalf("%s rejection: %v, %v", tc.scope, calls, err)
		}
		if _, err := r.Trusted().Revision(ctx, "notes", note.ID, note.Revision+1); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("%s did not roll back: %v", tc.scope, err)
		}
	}
}

func TestModuleRegistrationErrors(t *testing.T) {
	t.Parallel()
	cfg := &core.Config{SchemaDir: t.TempDir(), DataDir: t.TempDir()}
	if r, err := core.OpenWith(cfg, core.WithModule(core.Module{})); r != nil || !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("empty module: %v, %v", r, err)
	}
	if r, err := core.OpenWith(cfg, core.WithModule(testModule()), core.WithModule(testModule())); r != nil || err == nil {
		t.Fatalf("duplicate registration: %v, %v", r, err)
	}
}

func TestModuleBorrowsRuntime(t *testing.T) {
	t.Parallel()
	// Never start a server even if RunWith accidentally skips Mount.
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	dir := t.TempDir()
	cfg := &core.Config{SchemaDir: t.TempDir(), DataDir: dir, DBDriver: "sqlite", DBDSN: filepath.Join(dir, "micro.db"), PublicEnabled: true, PublicAddr: occupied.Addr().String()}
	stop := errors.New("mount rejected")
	mod := testModule()
	var borrowed *core.Runtime
	var saved core.Record
	mod.Mount = func(rt *core.Runtime, routes core.Routes) error {
		borrowed = rt
		if err := rt.Close(); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("borrowed close: %v", err)
		}
		rec, err := rt.Write(t.Context(), core.Mutation{Actor: "editor", Action: "create", Collection: "notes", Data: core.Data{"title": "draft"}})
		if err != nil {
			t.Fatalf("host lost storage during mount: %v", err)
		}
		saved = rec
		return stop
	}
	if err := core.RunWith(cfg, core.WithModule(mod)); !errors.Is(err, stop) || borrowed == nil {
		t.Fatalf("mount failure was not propagated: %v", err)
	}
	if _, err := borrowed.Trusted().Revision(t.Context(), "notes", saved.ID, saved.Revision); err == nil {
		t.Fatal("borrowed runtime still open after failed startup")
	}
}
