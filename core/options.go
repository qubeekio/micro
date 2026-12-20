package core

import (
	"context"

	"github.com/qubeekio/micro/internal/app"
	"github.com/qubeekio/micro/internal/store"
)

type (
	State  = store.State
	Change = store.Change
	// WriteView exposes trusted reads in the current write transaction, not writes.
	WriteView = TrustedReader
)

// TransactionPolicy checks the proposed state before commit. Return an error to
// roll back. Never call external services or re-enter the runtime here.
type TransactionPolicy func(context.Context, *WriteView, Change) error

type settings struct {
	extension Extension
	storage   store.Options
	modules   []app.Module
}

// Option configures a single runtime. Options are applied in argument order.
type Option func(*settings) error

// WithExtension installs the existing route and pre-write hooks.
func WithExtension(e Extension) Option {
	return func(s *settings) error { s.extension = e; return nil }
}

// WithPolicy installs one transactional check for all requested mutations.
func WithPolicy(check TransactionPolicy) Option {
	return func(s *settings) error {
		if check == nil || s.storage.Policy != nil {
			return ErrInvalid
		}
		s.storage.Policy = func(ctx context.Context, tx *store.Store, c Change) error {
			return check(ctx, &TrustedReader{trusted: tx}, c)
		}
		return nil
	}
}

func configure(opts []Option) (settings, error) {
	var s settings
	for _, opt := range opts {
		if opt == nil {
			return settings{}, ErrInvalid
		}
		if err := opt(&s); err != nil {
			return settings{}, err
		}
	}
	return s, nil
}

// OpenWith opens embedded storage with optional lifecycle hooks.
func OpenWith(cfg *Config, opts ...Option) (*Runtime, error) {
	s, err := configure(opts)
	if err != nil {
		return nil, err
	}
	r, err := app.OpenWith(cfg, s.extension, s.storage, s.modules...)
	if err != nil {
		return nil, err
	}
	return &Runtime{runtime: r}, nil
}

// RunWith starts the built-in transports with the same options as OpenWith.
func RunWith(cfg *Config, opts ...Option) error {
	s, err := configure(opts)
	if err != nil {
		return err
	}
	if cfg == nil {
		return ErrInvalid
	}
	a := app.New(cfg, s.extension)
	a.Storage = s.storage
	a.Modules = s.modules
	return a.Run()
}
