package core

import (
	"context"

	"github.com/qubeekio/micro/internal/store"
)

type (
	Edge          = store.Edge
	RelationQuery = store.RelationQuery
)

// Outgoing reads one hop between published documents, without recursive expansion.
func (r *PublicReader) Outgoing(ctx context.Context, refs []Ref, q RelationQuery) ([]Edge, error) {
	return r.public.Edges(ctx, refs, q, true, false)
}

// Incoming finds visible backlinks to the requested publications.
func (r *PublicReader) Incoming(ctx context.Context, refs []Ref, q RelationQuery) ([]Edge, error) {
	return r.public.Edges(ctx, refs, q, true, true)
}

// Outgoing reads links between working copies, including private fields.
func (r *TrustedReader) Outgoing(ctx context.Context, refs []Ref, q RelationQuery) ([]Edge, error) {
	return r.trusted.Edges(ctx, refs, q, false, false)
}

// Incoming finds backlinks between working copies, including private fields.
func (r *TrustedReader) Incoming(ctx context.Context, refs []Ref, q RelationQuery) ([]Edge, error) {
	return r.trusted.Edges(ctx, refs, q, false, true)
}
