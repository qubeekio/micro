package core

import (
	"context"
	"time"

	"github.com/qubeekio/micro/internal/store"
)

type (
	OutboxConfig = store.OutboxConfig
	Event        = store.Event
	Subscription = store.Subscription
)

// WithOutbox enables transactional events for all registered names. All
// writers of an enabled database must opt in, including subsequent opens.
func WithOutbox(config OutboxConfig) Option {
	return func(s *settings) error {
		cfg := config
		if cfg.Lease == 0 {
			cfg.Lease = time.Minute
		}
		if cfg.RetryDelay == 0 {
			cfg.RetryDelay = time.Second
		}
		if s.storage.Outbox != nil || cfg.Lease < time.Millisecond || cfg.RetryDelay < time.Millisecond {
			return ErrInvalid
		}
		s.storage.Outbox = &cfg
		return nil
	}
}

// Subscribe registers a durable queue from now on, or resumes it after a restart.
// Register before scanning existing data. Events are trusted metadata, not content.
func (r *Runtime) Subscribe(ctx context.Context, name string) (*Subscription, error) {
	return r.runtime.Storage().Subscribe(ctx, name)
}
