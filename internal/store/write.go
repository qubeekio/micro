package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Write appends one audited revision and atomically updates the visible snapshots.
func (s *Store) Write(ctx context.Context, actor, action, name string, id, revision, target int64, data core.Data) (core.Record, error) {
	c, ok := s.schema[name]
	if !ok {
		return core.Record{}, core.ErrNotFound
	}
	if strings.TrimSpace(actor) == "" || (action != "restore" && target != 0) {
		return core.Record{}, core.ErrInvalid
	}
	locale, err := language(c, core.Locale(ctx))
	if err != nil {
		return core.Record{}, err
	}
	expected, guarded := core.SourceRevision(ctx)
	if guarded && (expected <= 0 || locale == "" || action != "patch") {
		return core.Record{}, core.ErrInvalid
	}
	if locale != "" {
		for key := range data {
			if !c.Fields[key].Localized {
				return core.Record{}, core.ErrInvalid
			}
		}
	}
	switch action {
	case "translate":
		if locale == "" || data == nil {
			return core.Record{}, core.ErrInvalid
		}
	case "create":
		if locale != "" || id != 0 || revision != 0 || data == nil {
			return core.Record{}, core.ErrInvalid
		}
	case "patch":
		if len(data) == 0 {
			return core.Record{}, core.ErrInvalid
		}
	case "publish", "unpublish", "delete", "restore":
		if len(data) != 0 || (action == "restore" && target <= 0) {
			return core.Record{}, core.ErrInvalid
		}
	default:
		return core.Record{}, core.ErrInvalid
	}
	if action != "create" && (id <= 0 || revision <= 0) {
		return core.Record{}, core.ErrInvalid
	}
	v := contentRevision{Locale: locale, RecordID: id, Revision: revision + 1, Actor: actor, Action: action, Target: target, Data: maps.Clone(data)}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		checked := dialectOf(tx).lockManifestFirst()
		if checked {
			if err := checkManifest(tx, name, c, writerStamp(s.relationStamp, s.options.Outbox != nil)); err != nil {
				return err
			}
		}
		var before State
		observe := s.options.Policy != nil || s.options.Outbox != nil
		var events []Event
		if locale != "" || (observe && action != "create") {
			if err := lockOriginal(tx, name, id); err != nil {
				return err
			}
		}
		if observe && action != "create" {
			state, err := policyState(tx, c, name, id, locale)
			if err != nil {
				return err
			}
			before = state
		}
		if locale != "" {
			if err := v.translation(ctx, tx, name, c, expected); err != nil {
				return err
			}
		} else if err := v.advance(tx, name, c); err != nil {
			return err
		}
		if !checked {
			if err := checkManifest(tx, name, c, writerStamp(s.relationStamp, s.options.Outbox != nil)); err != nil {
				return err
			}
		}
		if action != "delete" && action != "unpublish" {
			full := v.Data
			if locale != "" {
				full = maps.Clone(v.Data)
				mergeShared(c, full, v.Shared)
			}
			if err := c.Validate(full); err != nil {
				return err
			}
		}
		if err := tx.Create(&v).Error; err != nil {
			return err
		}
		if action == "delete" && locale == "" && c.I18n != nil {
			var cascades *[]Event
			if s.options.Outbox != nil {
				cascades = &events
			}
			if err := deleteTranslations(tx, c, name, v, cascades); err != nil {
				return err
			}
		}
		if err := reserve(tx, c, name, v); err != nil {
			return err
		}
		if s.relationStamp != "" {
			if err := maintainRelations(tx, s.schema, c, v); err != nil {
				return err
			}
		}
		if !observe {
			return nil
		}
		logicalID := v.RecordID
		if locale != "" {
			logicalID = v.LogicalID
		}
		after, err := policyState(tx, c, name, logicalID, locale)
		if err != nil {
			return err
		}
		languageCode := locale
		if languageCode == "" && c.I18n != nil {
			languageCode = c.I18n.Default
		}
		change := Change{Collection: name, ID: logicalID, Locale: languageCode, Actor: actor, Action: action, Revision: v.Revision, Target: target, Before: before, After: after}
		if s.options.Outbox != nil {
			events = append(events, eventFor(change, v.CreatedAt))
		}
		if s.options.Policy != nil {
			if err := s.options.Policy(ctx, &Store{db: tx, schema: s.schema, relationStamp: s.relationStamp}, change); err != nil {
				return err
			}
		}
		if len(events) > 0 {
			return enqueue(tx, events)
		}
		return nil
	}, dialectOf(s.db).writeOptions())
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return core.Record{}, core.ErrConflict
	}
	if err != nil {
		return core.Record{}, err
	}
	return v.record(c, false), nil
}

func checkManifest(tx *gorm.DB, name string, c core.Collection, stamp string) error {
	var active contentManifest
	if err := dialectOf(tx).manifestLock(tx, false).Where("collection=?", name).Take(&active).Error; err != nil {
		return err
	}
	expected, err := manifest(name, c, stamp)
	if err != nil {
		return err
	}
	if active != expected {
		return fmt.Errorf("%w: schema changed; reopen store with the current schema", core.ErrConflict)
	}
	return nil
}

func (v *contentRevision) advance(tx *gorm.DB, name string, c core.Collection) error {
	if v.Action == "create" {
		h := contentHead{Collection: name, Head: 1}
		if err := tx.Create(&h).Error; err != nil {
			return err
		}
		v.RecordID = h.ID
		return nil
	}
	// CAS must be the first statement: it locks the row in PostgreSQL and avoids
	// a deferred read-to-write lock upgrade in SQLite. Any error rolls it back.
	changes := clause.Set{{Column: clause.Column{Name: "head"}, Value: v.Revision}}
	set := func(key string, value any) {
		changes = append(changes, clause.Assignment{Column: clause.Column{Name: key}, Value: value})
	}
	switch v.Action {
	case "publish":
		set("live", v.Revision)
	case "unpublish":
		// MySQL evaluates assignments left-to-right. Preserve the old live pointer first.
		if v.Locale == "" {
			set("shared_live", gorm.Expr("CASE WHEN live>0 THEN live ELSE shared_live END"))
		}
		set("live", 0)
	case "delete":
		set("live", 0)
		set("shared_live", 0)
	}
	head := func() *gorm.DB {
		db := tx.Model(&contentHead{}).Where("collection=? AND id=?", name, v.RecordID)
		if v.Locale == "" {
			return db.Where("original_id IS NULL")
		}
		return db.Where("original_id=? AND locale=?", v.LogicalID, v.Locale)
	}
	result := head().Where("head=?", v.Revision-1).Clauses(changes).UpdateColumns(map[string]any{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		var n int64
		if err := head().Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return core.ErrNotFound
		}
		return core.ErrConflict
	}
	source := v.Revision - 1
	if v.Action == "restore" {
		source = v.Target
	}
	prev, err := readOne(tx.Where("record_id=? AND revision=?", v.RecordID, source))
	if err != nil {
		return err
	}
	if v.Action == "translate" {
		// Reuse only a tombstone; never merge deleted data into the new draft.
		if prev.Action != "delete" {
			return core.ErrConflict
		}
		return nil
	}
	if prev.Action == "delete" && v.Action != "restore" {
		return core.ErrNotFound
	}
	// Only stored fields may be retired. Validate the incoming patch intact.
	filterSnapshot(prev.Data, c.Fields, false)
	maps.Copy(prev.Data, v.Data)
	v.Data = prev.Data
	v.SourceRevision = prev.SourceRevision
	return nil
}

// Both snapshots own keys. The primary key arbitrates concurrent claims across
// processes; fixed-length digests also fit PostgreSQL's index size limit.
func reserve(tx *gorm.DB, c core.Collection, name string, v contentRevision) error {
	if err := tx.Where("record_id=?", v.RecordID).Delete(&contentKey{}).Error; err != nil {
		return err
	}
	if v.Action == "delete" {
		return nil
	}
	var live core.Data
	if v.Action == "patch" || v.Action == "restore" || v.Action == "unpublish" {
		// After unpublish only shared keys can still be served by translations.
		published, err := readOne(tx.Model(&contentRevision{}).
			Select("content_revisions.*, h.live>0 AS default_visible").
			Joins("JOIN content_heads h ON h.id=content_revisions.record_id").
			Where("h.id=? AND revision=COALESCE(NULLIF(h.live,0),h.shared_live)", v.RecordID))
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
		if published.DefaultVisible {
			live = published.Data
		} else if c.I18n != nil && v.Locale == "" {
			live = core.Data{}
			mergeShared(c, live, published.Data)
		}
	}
	var keys []contentKey
	if c.Singleton && v.Locale == "" {
		keys = append(keys, contentKey{Collection: name, Field: ":singleton", Digest: "one", RecordID: v.RecordID})
	}
	for _, key := range slices.Sorted(maps.Keys(c.Fields)) {
		if !c.Fields[key].Unique || v.Locale != "" && !c.Fields[key].Localized {
			continue
		}
		for _, value := range []any{v.Data[key], live[key]} {
			if value == nil {
				continue
			}
			str, ok := value.(string)
			if !ok {
				return fmt.Errorf("%w: incompatible unique field %s", core.ErrInvalid, key)
			}
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(str)))
			claim := contentKey{Collection: name, Field: key, Digest: digest, RecordID: v.RecordID}
			if v.Locale != "" {
				claim.Field += ":" + v.Locale
			}
			if len(keys) == 0 || keys[len(keys)-1] != claim {
				keys = append(keys, claim)
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	return tx.Create(&keys).Error
}
