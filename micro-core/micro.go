// Package micro preserves the original import path.
//
// Deprecated: use github.com/qubeekio/micro/core.
package micro

import "github.com/qubeekio/micro/core"

// Public aliases keep extension signatures independent of internal import paths.
type (
	Config     = core.Config
	Extension  = core.Extension
	Mutation   = core.Mutation
	Reader     = core.Reader
	Schema     = core.Schema
	Collection = core.Collection
	Field      = core.Field
	Query      = core.Query
	Record     = core.Record
	Page       = core.Page
	Data       = core.Data
)

var (
	ErrInvalid   = core.ErrInvalid
	ErrForbidden = core.ErrForbidden
	ErrConflict  = core.ErrConflict
	ErrNotFound  = core.ErrNotFound
)

// Load resolves APP_* runtime settings.
func Load() (*Config, error) { return core.Load() }

// Validate checks manifests without opening storage or listening on a socket.
func Validate(dir string) (Schema, error) { return core.Validate(dir) }

// Run starts a distribution with optional public routes and mutation policy.
func Run(c *Config, e Extension) error { return core.Run(c, e) }
