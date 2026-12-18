// Package core provides the embeddable CMS runtime for custom Go binaries.
package core

import (
	"context"

	"github.com/qubeekio/micro/internal/app"
	"github.com/qubeekio/micro/internal/config"
	model "github.com/qubeekio/micro/internal/core"
)

// Public aliases keep extension signatures independent of internal import paths.
type (
	Config     = config.Config
	Extension  = app.Extension
	Mutation   = app.Mutation
	Reader     = app.Reader
	Schema     = model.Schema
	Collection = model.Collection
	Field      = model.Field
	I18n       = model.I18n
	Query      = model.Query
	Record     = model.Record
	Page       = model.Page
	Data       = model.Data
)

var (
	ErrInvalid     = model.ErrInvalid
	ErrForbidden   = model.ErrForbidden
	ErrConflict    = model.ErrConflict
	ErrNotFound    = model.ErrNotFound
	ErrUnavailable = model.ErrUnavailable
)

// Runtime owns embedded storage. Give untrusted consumers only its Reader.
type Runtime struct{ runtime *app.Runtime }

// Open loads manifests and storage without listeners, tokens or Public routes.
// SQLite defaults to DataDir/micro.db when DBDriver and DBDSN are omitted.
func Open(c *Config, e Extension) (*Runtime, error) {
	r, err := app.Open(c, e)
	if err != nil {
		return nil, err
	}
	return &Runtime{runtime: r}, nil
}

// Reader exposes only published snapshots, regardless of the visibility argument.
func (r *Runtime) Reader() Reader { return r.runtime.Reader() }

// WithLocale selects a locale for reads, writes and extension hooks. Omit for the default.
func WithLocale(ctx context.Context, locale string) context.Context {
	return model.WithLocale(ctx, locale)
}

// Locale returns the explicitly selected locale or an empty string.
func Locale(ctx context.Context) string { return model.Locale(ctx) }

// WithSourceRevision guards a translation patch against a concurrent change
// to the original. Supply a positive revision; zero is invalid. The mutation's
// own Revision still checks the translation.
func WithSourceRevision(ctx context.Context, revision int64) context.Context {
	return model.WithSourceRevision(ctx, revision)
}

// Write applies a trusted caller's create, translate, patch, publish, unpublish, restore or
// delete after BeforeWrite and store validation. Supply an authenticated Actor
// and, except for create, ID and current Revision. Restore also needs Target.
func (r *Runtime) Write(ctx context.Context, m Mutation) (Record, error) {
	return r.runtime.Write(ctx, m)
}

// Close releases the database and invalidates outstanding readers.
func (r *Runtime) Close() error { return r.runtime.Close() }

// Load resolves APP_* runtime settings.
func Load() (*Config, error) { return config.Load() }

// Validate checks manifests without opening storage or listening on a socket.
func Validate(dir string) (Schema, error) { return model.Load(dir) }

// Run starts a distribution with optional public routes and mutation policy.
func Run(c *Config, e Extension) error { return app.New(c, e).Run() }
