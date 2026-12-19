package core

import (
	"context"

	"github.com/qubeekio/micro/internal/store"
)

// PublicView and TrustedView provide the same operations as their readers,
// but expire on callback return and cannot open nested views.
type PublicView = PublicReader
type TrustedView = TrustedReader

// View pins published reads to a single database snapshot. Use only v inside fn.
func (r *PublicReader) View(ctx context.Context, fn func(v *PublicView) error) error {
	if fn == nil {
		return ErrInvalid
	}
	return r.public.View(ctx, func(s *store.Store) error { return fn(&PublicReader{public: s}) })
}

// View pins working copies and history to a single database snapshot.
func (r *TrustedReader) View(ctx context.Context, fn func(v *TrustedView) error) error {
	if fn == nil {
		return ErrInvalid
	}
	return r.trusted.View(ctx, func(s *store.Store) error { return fn(&TrustedReader{trusted: s}) })
}
