package store

import (
	"context"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

// View supplies a transaction-bound store without pool ownership. All queries
// on it use the same connection, including paginated lists. No nested Views.
func (s *Store) View(ctx context.Context, fn func(*Store) error) error {
	if s.pool == nil || fn == nil {
		return core.ErrInvalid
	}
	return s.readTransaction(ctx, func(tx *gorm.DB) error {
		return fn(&Store{db: tx, schema: s.schema, relationStamp: s.relationStamp})
	})
}

func (s *Store) readTransaction(ctx context.Context, fn func(*gorm.DB) error) error {
	db := s.db.WithContext(ctx)
	if s.pool == nil {
		return fn(db)
	}
	return db.Transaction(fn, dialectOf(db).pageOptions())
}
