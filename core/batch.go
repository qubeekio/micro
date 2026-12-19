package core

import (
	"context"

	"github.com/qubeekio/micro/internal/store"
)

type (
	Ref         = store.Ref
	ScanOptions = store.ScanOptions
	ScanPage    = store.ScanPage
)

// GetMany returns visible records keyed by ID; absent and unpublished IDs are omitted.
func (r *PublicReader) GetMany(ctx context.Context, name string, ids []int64) (map[int64]Record, error) {
	return r.public.GetMany(ctx, name, ids, true)
}

// GetMany returns working copies keyed by ID, omitting missing documents.
func (r *TrustedReader) GetMany(ctx context.Context, name string, ids []int64) (map[int64]Record, error) {
	return r.trusted.GetMany(ctx, name, ids, false)
}

// Resolve reads up to 4096 references across collections, omitting hidden documents.
func (r *PublicReader) Resolve(ctx context.Context, refs []Ref) (map[Ref]Record, error) {
	return r.public.Resolve(ctx, refs, true)
}

// Resolve reads up to 4096 references across collections, including drafts.
func (r *TrustedReader) Resolve(ctx context.Context, refs []Ref) (map[Ref]Record, error) {
	return r.trusted.Resolve(ctx, refs, false)
}

// Lookup finds a publication by a public, unconditional unique string field.
func (r *PublicReader) Lookup(ctx context.Context, name, field, value string) (Record, error) {
	return r.public.Lookup(ctx, name, field, value, true)
}

// Lookup finds a working copy by a unique string field.
func (r *TrustedReader) Lookup(ctx context.Context, name, field, value string) (Record, error) {
	return r.trusted.Lookup(ctx, name, field, value, false)
}

// Scan pages through publications in increasing ID order, without counting.
func (r *PublicReader) Scan(ctx context.Context, name string, opts ScanOptions) (ScanPage, error) {
	return r.public.Scan(ctx, name, opts, true)
}

// Scan pages through working copies in increasing ID order, without counting.
func (r *TrustedReader) Scan(ctx context.Context, name string, opts ScanOptions) (ScanPage, error) {
	return r.trusted.Scan(ctx, name, opts, false)
}
