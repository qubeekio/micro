package core

import (
	"context"
	"github.com/qubeekio/micro/internal/store"
	"math"
)

type (
	HistoryOptions = store.HistoryOptions
	HistoryPage    = store.HistoryPage
	AuditEntry     = store.AuditEntry
)

// PublicReader can only read published, filtered snapshots.
type PublicReader struct{ public *store.Store }

// TrustedReader grants access to drafts, audit entries and private fields.
// Keep it out of public handlers. Distinct fields prevent Go type conversion.
type TrustedReader struct{ trusted *store.Store }

// Public returns a read-only published capability.
func (r *Runtime) Public() *PublicReader { return &PublicReader{r.runtime.Storage()} }

// Trusted grants privileged reads to the embedding application.
func (r *Runtime) Trusted() *TrustedReader { return &TrustedReader{r.runtime.Storage()} }

// RebuildRelations replaces the relation index from active revisions under a write lock.
func (r *Runtime) RebuildRelations(ctx context.Context) error {
	return r.runtime.Storage().RebuildRelations(ctx)
}

// Schema returns a detached copy of the complete schema, including private fields.
func (r *Runtime) Schema() Schema { return r.runtime.Schema() }

// Get reads a published document.
func (r *PublicReader) Get(ctx context.Context, name string, id int64) (Record, error) {
	return r.public.Get(ctx, name, id, true)
}

// List queries published documents.
func (r *PublicReader) List(ctx context.Context, name string, q Query) (Page, error) {
	return r.public.List(ctx, name, q, true)
}

// Get reads a working copy without translation fallback.
func (r *TrustedReader) Get(ctx context.Context, name string, id int64) (Record, error) {
	return r.trusted.Get(ctx, name, id, false)
}

// List queries working copies.
func (r *TrustedReader) List(ctx context.Context, name string, q Query) (Page, error) {
	return r.trusted.List(ctx, name, q, false)
}

// History returns up to 100 audit entries newest first, including deletions.
func (r *TrustedReader) History(ctx context.Context, name string, id int64, opts HistoryOptions) (HistoryPage, error) {
	return r.trusted.Audit(ctx, name, id, opts)
}

// Revision reads one historical snapshot, not the current publication.
func (r *TrustedReader) Revision(ctx context.Context, name string, id, revision int64) (Record, error) {
	if revision <= 0 {
		return Record{}, ErrInvalid
	}
	opts := HistoryOptions{Limit: 1}
	if revision < math.MaxInt64 {
		opts.Before = revision + 1
	}
	page, err := r.History(ctx, name, id, opts)
	if err != nil {
		return Record{}, err
	}
	if len(page.Items) == 0 || page.Items[0].Record.Revision != revision {
		return Record{}, ErrNotFound
	}
	return page.Items[0].Record, nil
}
