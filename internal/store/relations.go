package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

// contentRelation is disposable. Only active physical snapshots are indexed;
// source_id and target_id are logical IDs shared by translations.
type contentRelation struct {
	RecordID int64  `gorm:"primaryKey;autoIncrement:false"`
	Revision int64  `gorm:"primaryKey;autoIncrement:false"`
	Field    string `gorm:"primaryKey;size:63"`
	Ordinal  int    `gorm:"primaryKey;autoIncrement:false"`
	SourceID int64  `gorm:"index"`
	TargetID int64  `gorm:"index"`
}

// Fence target writers too: an older process must not delete a record after
// another collection has added a reference to it.
func relationStamp(schema core.Schema) string {
	for _, c := range schema {
		for _, f := range c.Fields {
			if target, _ := f.Relation(); target != "" {
				data, _ := json.Marshal(schema)
				return fmt.Sprintf("relations:%x", sha256.Sum256(data))
			}
		}
	}
	return ""
}

func hasRelations(c core.Collection) bool {
	for _, f := range c.Fields {
		if target, _ := f.Relation(); target != "" {
			return true
		}
	}
	return false
}

// Check each field in a bounded query. Lock the target originals before the
// existence check so concurrent deletion cannot commit past a new reference.
func checkTargets(tx *gorm.DB, schema core.Schema, c core.Collection, v contentRevision) error {
	// A published translation uses the shared publication, never the source draft.
	data := v.Data
	if v.Locale != "" {
		data = maps.Clone(v.Data)
		shared := v.Shared
		if v.Action == "publish" {
			var source contentRevision
			if err := tx.Model(&contentHead{}).Select("COALESCE(src.data,'{}') AS shared").Joins("LEFT JOIN content_revisions src ON src.record_id=content_heads.id AND src.revision=COALESCE(NULLIF(content_heads.live,0),content_heads.shared_live)").Where("content_heads.id=?", v.LogicalID).Take(&source).Error; err != nil {
				return err
			}
			shared = source.Shared
		}
		mergeShared(c, data, shared)
	}
	for _, key := range slices.Sorted(maps.Keys(c.Fields)) {
		f := c.Fields[key]
		target, _ := f.Relation()
		if target == "" {
			continue
		}
		// A translation may go live before its original. In that case no
		// shared fields are visible, even required ones (never borrow a draft).
		if v.Locale != "" && v.Action == "publish" && !f.Localized && data[key] == nil {
			continue
		}
		ids, err := f.RelationIDs(data[key])
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		if err := tx.Exec("UPDATE content_heads SET head=head WHERE collection=? AND original_id IS NULL AND id IN ?", target, ids).Error; err != nil {
			return err
		}
		var count int64
		if err := visible(tx, target, false).Where("h.original_id IS NULL AND h.id IN ?", ids).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(ids)) {
			return fmt.Errorf("%w: unavailable relation %s", core.ErrInvalid, key)
		}
		if v.Action != "publish" || !f.Required || f.Private || f.PublicWhen != "" && data[f.PublicWhen] != true {
			continue
		}
		if err := snapshots(tx, target, schema[target], v.Locale, true).Where("h.id IN ?", ids).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(ids)) {
			return fmt.Errorf("%w: unpublished relation %s", core.ErrConflict, key)
		}
	}
	return nil
}

func indexSnapshot(tx *gorm.DB, c core.Collection, v contentRevision, sharedOnly bool) error {
	source := v.LogicalID
	if source == 0 {
		source = v.RecordID
	}
	for field, f := range c.Fields {
		target, _ := f.Relation()
		if target == "" || v.Locale != "" && !f.Localized || sharedOnly && f.Localized {
			continue
		}
		if v.Data[field] == nil {
			continue
		}
		ids, err := f.RelationIDs(v.Data[field])
		if err != nil {
			return fmt.Errorf("%w: invalid stored relation %s", err, field)
		}
		if len(ids) == 0 {
			continue
		}
		edges := make([]contentRelation, len(ids))
		for i, id := range ids {
			edges[i] = contentRelation{RecordID: v.RecordID, Revision: v.Revision, SourceID: source, TargetID: id, Field: field, Ordinal: i}
		}
		if err := tx.Create(&edges).Error; err != nil {
			return err
		}
	}
	return nil
}

func maintainRelations(tx *gorm.DB, schema core.Schema, c core.Collection, v contentRevision) error {
	if v.Action == "delete" && v.Locale == "" {
		if err := tx.Where("source_id=?", v.RecordID).Delete(&contentRelation{}).Error; err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&contentRelation{}).Where("target_id=?", v.RecordID).Count(&n).Error; err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("%w: document is referenced", core.ErrConflict)
		}
		return nil
	}
	if !hasRelations(c) {
		return nil
	}
	if v.Action == "delete" {
		return tx.Where("record_id=?", v.RecordID).Delete(&contentRelation{}).Error
	}
	if v.Action != "unpublish" {
		if err := checkTargets(tx, schema, c, v); err != nil {
			return err
		}
	}
	// Keep the previous live revision while editing. On unpublish, shared
	// fields can still be visible on translations, but localized links cannot.
	var h contentHead
	if err := tx.Where("id=?", v.RecordID).Take(&h).Error; err != nil {
		return err
	}
	keep := h.Live
	if keep == 0 && c.I18n != nil && v.Locale == "" {
		keep = h.SharedLive
	}
	if err := tx.Where("record_id=? AND revision<>?", v.RecordID, keep).Delete(&contentRelation{}).Error; err != nil {
		return err
	}
	if h.Live == 0 && keep > 0 {
		if err := pruneLocalized(tx, c, h.ID, keep); err != nil {
			return err
		}
	}
	return indexSnapshot(tx, c, v, false)
}

func pruneLocalized(tx *gorm.DB, c core.Collection, id, revision int64) error {
	var fields []string
	for k, f := range c.Fields {
		if f.Localized {
			fields = append(fields, k)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return tx.Where("record_id=? AND revision=? AND field IN ?", id, revision, fields).Delete(&contentRelation{}).Error
}

// RebuildRelations replaces the complete derived index under schema locks.
func (s *Store) RebuildRelations(ctx context.Context) error {
	if s.relationStamp == "" {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dialectOf(tx).lockSchema(tx); err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(s.schema)) {
			var active contentManifest
			if err := dialectOf(tx).manifestLock(tx, true).Where("collection=?", name).Take(&active).Error; err != nil {
				return err
			}
			expected, err := manifest(name, s.schema[name], writerStamp(s.relationStamp, s.options.Outbox != nil))
			if err != nil {
				return err
			}
			if active != expected {
				return core.ErrConflict
			}
		}
		return rebuildRelations(tx, s.schema)
	})
}

// rebuildRelations runs under the same schema locks as unique reservations.
func rebuildRelations(tx *gorm.DB, schema core.Schema) error {
	if err := tx.Exec("DELETE FROM content_relations").Error; err != nil {
		return err
	}
	for name, c := range schema {
		if !hasRelations(c) {
			continue
		}
		var after int64
		for {
			var heads []contentHead
			if err := tx.Where("collection=? AND id>?", name, after).Order("id").Limit(64).Find(&heads).Error; err != nil {
				return err
			}
			if len(heads) == 0 {
				break
			}
			for _, h := range heads {
				after = h.ID
				keep := h.Live
				if keep == 0 && c.I18n != nil && h.OriginalID == nil {
					keep = h.SharedLive
				}
				var versions []contentRevision
				if err := tx.Where("record_id=? AND revision IN ? AND action <> 'delete'", h.ID, []int64{h.Head, keep}).Find(&versions).Error; err != nil {
					return err
				}
				for _, v := range versions {
					v.Locale = h.Locale
					if h.OriginalID != nil {
						v.LogicalID = *h.OriginalID
					}
					sharedOnly := h.Live == 0 && v.Revision == keep && v.Revision != h.Head
					if err := indexSnapshot(tx, c, v, sharedOnly); err != nil {
						return err
					}
					for k, f := range c.Fields {
						target, _ := f.Relation()
						if target == "" || v.Locale != "" && !f.Localized || sharedOnly && f.Localized || v.Data[k] == nil {
							continue
						}
						ids, err := f.RelationIDs(v.Data[k])
						if err != nil {
							return err
						}
						if len(ids) == 0 {
							continue
						}
						var count int64
						if err := visible(tx, target, false).Where("h.original_id IS NULL AND h.id IN ?", ids).Count(&count).Error; err != nil {
							return err
						}
						if count != int64(len(ids)) {
							return fmt.Errorf("%w: dangling relation %s.%s", core.ErrInvalid, name, k)
						}
					}
				}
			}
		}
	}
	return nil
}
