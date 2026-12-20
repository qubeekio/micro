package app

import (
	"context"
	"fmt"
	"net/http"

	"github.com/qubeekio/micro/internal/api"
	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

type Module struct {
	Collections map[string]string
	Policy      store.Policy
	Mount       func(*Runtime, Routes) error
}

// Routes registers handlers on enabled listeners only. Management and MCP
// handlers run after the host's bearer and origin checks. Check IsAdmin before
// publishing. Preview functions are nil when the host disables previews.
type Routes struct {
	Public, Management, MCP func(pattern string, handler http.Handler)
	IsAdmin                 func(context.Context) bool
	IssuePreview            func(context.Context, string, int64, int64) (core.Data, error)
	ReadPreview             http.Handler
}

func mountModules(c *config.Config, rt *Runtime, modules []Module, pub, manage, rpc *http.ServeMux) (err error) {
	// A conflicting ServeMux pattern must fail startup, never replace a route.
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("app: invalid module registration: %w", core.ErrInvalid)
		}
	}()
	register := func(mux *http.ServeMux, enabled, private bool) func(string, http.Handler) {
		return func(pattern string, h http.Handler) {
			if !enabled {
				return
			}
			if h == nil {
				panic("nil module handler")
			}
			if private {
				h = api.Authenticate(c.Token, c.EditorToken, h)
			}
			mux.Handle(pattern, h)
		}
	}
	for _, mod := range modules {
		if mod.Mount == nil {
			continue
		}
		subset := core.Schema{}
		for name := range mod.Collections {
			subset[name] = rt.schema[name]
		}
		issue, read := api.NewPreview(subset, rt.writer, api.PreviewConfig{Secret: c.PreviewSecret, URL: c.PreviewURL}, c.Token, c.EditorToken)
		r := Routes{Public: register(pub, c.PublicEnabled, false), Management: register(manage, c.ManageEnabled, true), MCP: register(rpc, c.MCPEnabled, true), IsAdmin: api.IsAdmin, IssuePreview: issue, ReadPreview: read}
		borrowed := *rt
		borrowed.borrowed = true
		if err := mod.Mount(&borrowed, r); err != nil {
			return fmt.Errorf("app: mount module: %w", err)
		}
	}
	return nil
}
