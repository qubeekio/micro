package core

import (
	"context"
	"maps"

	"github.com/qubeekio/micro/internal/app"
	model "github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

// Routes exposes existing listeners and scoped preview functions during startup.
type Routes = app.Routes

// ValidateModule parses private collections independently of the host schema.
func ValidateModule(collections map[string]string) (Schema, error) {
	if len(collections) == 0 {
		return nil, ErrInvalid
	}
	return model.ParseModule(collections)
}

// Module contributes private YAML collections and optional transactional and HTTP hooks.
// Mount runs only in RunWith. The borrowed runtime is trusted and must not be closed.
type Module struct {
	Collections map[string]string
	Policy      TransactionPolicy
	Mount       func(*Runtime, Routes) error
}

// WithModule installs a module without exposing its collections to generic CMS tools.
// Policies run only for the owning module, after any application-wide policy.
func WithModule(m Module) Option {
	return func(s *settings) error {
		if len(m.Collections) == 0 {
			return ErrInvalid
		}
		mod := app.Module{Collections: maps.Clone(m.Collections)}
		if m.Policy != nil {
			mod.Policy = func(ctx context.Context, tx *store.Store, c Change) error {
				return m.Policy(ctx, &TrustedReader{trusted: tx}, c)
			}
		}
		if m.Mount != nil {
			mod.Mount = func(rt *app.Runtime, routes Routes) error { return m.Mount(&Runtime{runtime: rt}, routes) }
		}
		s.modules = append(s.modules, mod)
		return nil
	}
}
