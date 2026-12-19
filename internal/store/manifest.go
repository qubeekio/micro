package store

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

type contentManifest struct {
	Collection    string `gorm:"primaryKey"`
	UniqueFields  string
	DefaultLocale string
}

func manifest(name string, c core.Collection, stamp string) (contentManifest, error) {
	// Patching filters the previous snapshot recursively, so even a new
	// non-unique field must invalidate writers using the old schema.
	// JSON sorts field names at every level; locale order is immaterial.
	m := contentManifest{Collection: name}
	var locales []string
	if c.I18n != nil {
		m.DefaultLocale = c.I18n.Default
		locales = slices.Clone(c.I18n.Locales)
		slices.Sort(locales)
	}
	data, err := json.Marshal(struct {
		Singleton bool
		Fields    map[string]core.Field
		Locales   []string
	}{c.Singleton, c.Fields, locales})
	if err != nil {
		return contentManifest{}, fmt.Errorf("encode schema for %s: %w", name, err)
	}
	// Reuse the column checked by legacy writers. They cannot produce this
	// prefix, so an already-running old binary also fails closed on write.
	m.UniqueFields = fmt.Sprintf(":schema:v2:%x", sha256.Sum256(append(data, stamp...)))
	return m, nil
}

// syncKeys excludes writers while replacing reservations. Older databases have
// no manifest and follow the same rebuild path as a changed field list.
func syncKeys(tx *gorm.DB, s core.Schema, stamp string, outbox bool) error {
	changed := false
	if err := dialectOf(tx).lockSchema(tx); err != nil {
		return err
	}
	var marker contentManifest
	if err := dialectOf(tx).manifestLock(tx, true).Where("collection=?", ":outbox").Limit(1).Find(&marker).Error; err != nil {
		return err
	}
	if marker.Collection != "" && !outbox {
		return fmt.Errorf("%w: database requires outbox", core.ErrInvalid)
	}
	if marker.Collection == "" && outbox {
		if err := tx.Create(&contentManifest{Collection: ":outbox", UniqueFields: "v1"}).Error; err != nil {
			return err
		}
		if err := tx.Create(&outboxClock{ID: 1}).Error; err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s)) {
		c := s[name]
		next, err := manifest(name, c, writerStamp(stamp, outbox))
		if err != nil {
			return err
		}
		var active contentManifest
		result := dialectOf(tx).manifestLock(tx, true).Where("collection=?", name).Limit(1).Find(&active)
		if result.Error != nil {
			return result.Error
		}
		if active == next {
			continue
		}
		changed = true
		if active.DefaultLocale != "" && active.DefaultLocale != next.DefaultLocale {
			var count int64
			if err := tx.Model(&contentHead{}).Where("collection=?", name).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return fmt.Errorf("%w: changing the default locale of %s requires migration", core.ErrInvalid, name)
			}
		}
		if err := tx.Where("collection=?", name).Delete(&contentKey{}).Error; err != nil {
			return err
		}
		needsKeys := c.Singleton
		for _, f := range c.Fields {
			needsKeys = needsKeys || f.Unique
		}
		if needsKeys {
			var after int64
			for {
				var batch []contentRevision
				if err := visible(tx, name, false).Where("record_id>?", after).Order("record_id").Limit(32).Find(&batch).Error; err != nil {
					return err
				}
				for _, v := range batch {
					if err := reserve(tx, c, name, v); err != nil {
						return err
					}
					after = v.RecordID
				}
				if len(batch) < 32 {
					break
				}
			}
		}
		if active.Collection == "" {
			if err := tx.Create(&next).Error; err != nil {
				return err
			}
		} else if err := tx.Model(&active).UpdateColumns(map[string]any{"unique_fields": next.UniqueFields, "default_locale": next.DefaultLocale}).Error; err != nil {
			return err
		}
	}
	if outbox && dialectOf(tx) != "sqlite" {
		if err := tx.Exec(`INSERT INTO outbox_bindings (collection) SELECT m.collection FROM content_manifests m LEFT JOIN outbox_bindings b ON b.collection=m.collection WHERE b.collection IS NULL`).Error; err != nil {
			return err
		}
	}
	if changed && stamp != "" {
		return rebuildRelations(tx, s)
	}
	return nil
}
