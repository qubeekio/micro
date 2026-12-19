package store

import (
	"context"
	"errors"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

// State holds the exact working copy and publication for a locale. Neither
// falls back to another locale. A missing or deleted document has nil pointers.
type State struct{ Head, Live *core.Record }

// Change describes one requested mutation, including its logical document ID.
type Change struct {
	Collection            string
	ID                    int64
	Locale, Actor, Action string
	Revision, Target      int64
	Before, After         State
}

// Policy may reject a write after all constraints have passed, before commit.
type Policy func(context.Context, *Store, Change) error

// Options is fixed before the store is exposed to any callers.
type Options struct {
	Policy Policy
	Outbox *OutboxConfig
}

// lockOriginal serializes changes to every locale. In SQLite this must precede
// the first snapshot read to avoid upgrading a deferred read transaction.
func lockOriginal(tx *gorm.DB, name string, id int64) error {
	return tx.Exec("UPDATE content_heads SET head=head WHERE collection=? AND id=? AND original_id IS NULL", name, id).Error
}

func policyState(tx *gorm.DB, c core.Collection, name string, id int64, locale string) (State, error) {
	if c.I18n != nil {
		i := *c.I18n
		i.Fallback = false
		c.I18n = &i
	}
	read := func(live bool) (*core.Record, error) {
		v, err := readOne(snapshots(tx, name, c, locale, live).Where("h.id=?", id))
		if errors.Is(err, core.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		// The policy is trusted. Read detached values, including private fields, so
		// mutating the callback input cannot change the stored or returned document.
		r := v.record(c, false)
		return &r, nil
	}
	head, err := read(false)
	if err != nil {
		return State{}, err
	}
	live, err := read(true)
	return State{Head: head, Live: live}, err
}
