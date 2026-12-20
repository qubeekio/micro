package app

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

// Runtime contains the resources shared by embedded and HTTP deployments.
type Runtime struct {
	schema   core.Schema
	writer   guarded
	visible  core.Schema
	borrowed bool
}

// Open initializes content storage without requiring HTTP configuration.
func Open(cfg *config.Config, ext Extension) (*Runtime, error) {
	return OpenWith(cfg, ext, store.Options{})
}

// OpenWith applies store options to the shared writer before exposing it.
func OpenWith(cfg *config.Config, ext Extension, opts store.Options, modules ...Module) (*Runtime, error) {
	if cfg == nil {
		return nil, core.ErrInvalid
	}
	c := *cfg
	if c.DBDriver == "" {
		c.DBDriver = "sqlite"
	}
	if c.DBDriver == "sqlite" && c.DBDSN == "" && c.DataDir != "" {
		c.DBDSN = filepath.Join(c.DataDir, "micro.db")
	}
	if err := c.CheckStorage(); err != nil {
		return nil, err
	}
	sets := make([]map[string]string, len(modules))
	policies := map[string]store.Policy{}
	for i, mod := range modules {
		sets[i] = mod.Collections
		if mod.Policy != nil {
			for name := range mod.Collections {
				policies[name] = mod.Policy
			}
		}
	}
	s, err := core.LoadWithModules(c.SchemaDir, sets)
	if err != nil {
		return nil, err
	}
	if len(policies) > 0 {
		global := opts.Policy
		opts.Policy = func(ctx context.Context, tx *store.Store, change store.Change) error {
			if global != nil {
				if err := global(ctx, tx, change); err != nil {
					return err
				}
			}
			if check := policies[change.Collection]; check != nil {
				return check(ctx, tx, change)
			}
			return nil
		}
	}
	if c.DataDir != "" {
		if err = os.MkdirAll(c.DataDir, 0700); err != nil {
			return nil, fmt.Errorf("data directory: %w", err)
		}
	}
	db, err := store.OpenWith(c.DBDriver, c.DBDSN, s, opts)
	if err != nil {
		return nil, fmt.Errorf("app: open storage: %w", err)
	}
	return &Runtime{schema: s, writer: guarded{db, ext}, visible: hostSchema(s, modules)}, nil
}

func hostSchema(schema core.Schema, modules []Module) core.Schema {
	out := maps.Clone(schema)
	for _, mod := range modules {
		for k := range mod.Collections {
			delete(out, k)
		}
	}
	return out
}

// Reader deliberately hides both writes and private read methods.
func (r *Runtime) Reader() Reader { return published{r.writer.Store, r.visible} }

// Write runs the same policy and transactional checks as HTTP writes.
func (r *Runtime) Write(ctx context.Context, m Mutation) (core.Record, error) {
	return r.writer.Write(ctx, m.Actor, m.Action, m.Collection, m.ID, m.Revision, m.Target, m.Data)
}

// Storage is internal to the SDK; public readers never expose this handle.
func (r *Runtime) Storage() *store.Store { return r.writer.Store }

// Schema returns a detached copy, including nested repeater fields.
func (r *Runtime) Schema() core.Schema {
	out := make(core.Schema, len(r.schema))
	for name, c := range r.schema {
		c.Fields = copyFields(c.Fields)
		c.Filters = append([]string(nil), c.Filters...)
		c.Search = append([]string(nil), c.Search...)
		c.Sort = append([]string(nil), c.Sort...)
		if c.I18n != nil {
			i := *c.I18n
			i.Locales = append([]string(nil), i.Locales...)
			c.I18n = &i
		}
		out[name] = c
	}
	return out
}

func copyFields(fields map[string]core.Field) map[string]core.Field {
	if fields == nil {
		return nil
	}
	out := make(map[string]core.Field, len(fields))
	for name, f := range fields {
		f.Fields = copyFields(f.Fields)
		out[name] = f
	}
	return out
}

// Close releases the shared connection pool.
func (r *Runtime) Close() error {
	if r.borrowed {
		return core.ErrInvalid
	}
	return r.writer.Close()
}
