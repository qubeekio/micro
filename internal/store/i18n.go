package store

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/translation"
	"gorm.io/gorm"
)

// The empty storage locale always identifies the original, including pre-i18n rows.
func language(c core.Collection, requested string) (string, error) {
	if requested == "" || c.I18n != nil && requested == c.I18n.Default {
		return "", nil
	}
	if c.I18n == nil || !slices.Contains(c.I18n.Locales, requested) {
		return "", core.ErrInvalid
	}
	return requested, nil
}

func mergeShared(c core.Collection, data, original core.Data) {
	for k := range data {
		if !c.Fields[k].Localized {
			delete(data, k)
		}
	}
	for k, v := range original {
		if !c.Fields[k].Localized {
			data[k] = v
		}
	}
}

func available(c core.Collection, languages string, includeDefault bool) []string {
	var out []string
	if includeDefault {
		out = append(out, c.I18n.Default)
	}
	for _, locale := range c.I18n.Locales {
		if locale != c.I18n.Default && strings.Contains(languages, ","+locale+",") {
			out = append(out, locale)
		}
	}
	return out
}

// snapshots chooses one physical revision per logical ID before sorting. The
// default snapshot is also the only source of shared data, never a translation
// author's working copy. Unpublishing the original disables fallback,
// but leaves its last shared snapshot available to published translations.
func snapshots(db *gorm.DB, name string, c core.Collection, locale string, public bool) *gorm.DB {
	if c.I18n == nil {
		return visible(db, name, public).Where("h.original_id IS NULL")
	}
	from := "content_heads a JOIN content_revisions ar ON ar.record_id=a.id AND ar.revision=a.head AND ar.action <> 'delete'"
	if public {
		from = "content_heads a"
	}
	langs := dialectOf(db).languageList(from, public)
	defaultVisible := "h.head>0"
	if public {
		defaultVisible = "h.live>0"
	}
	cols := "content_revisions.*, " + defaultVisible + " AS default_visible, h.id AS logical_id, " + langs + " AS languages"
	if locale == "" {
		return visible(db, name, public).Where("h.original_id IS NULL").Select(cols)
	}
	shared := "h.head"
	pointer := "head"
	join := "JOIN"
	if public {
		pointer = "live"
		shared = "COALESCE(NULLIF(h.live,0),h.shared_live)"
		if c.I18n.Fallback {
			join = "LEFT JOIN"
		}
	}
	db = db.Model(&contentRevision{}).Select(cols+", t.locale, COALESCE(d.data,'{}') AS shared").
		Joins("JOIN content_heads h ON h.original_id IS NULL AND h.collection=?", name).
		Joins("LEFT JOIN content_revisions d ON d.record_id=h.id AND d.revision="+shared).
		Joins(join+" content_heads t ON t.original_id=h.id AND t.locale=? AND t."+pointer+">0", locale).
		Where("content_revisions.record_id=COALESCE(t.id,h.id) AND content_revisions.revision=COALESCE(t." + pointer + ",h." + pointer + ")")
	if !public {
		db = db.Where("d.action <> 'delete' AND content_revisions.action <> 'delete'")
	}
	return db
}

// Lock the original first so a translate cannot race a default CAS. An UPDATE
// also acquires SQLite's write lock before reading either head.
func (v *contentRevision) translation(ctx context.Context, tx *gorm.DB, name string, c core.Collection, expected int64) error {
	id := v.RecordID
	original, err := readOne(visible(tx, name, false).Where("h.id=? AND h.original_id IS NULL", id))
	if err != nil {
		return err
	}
	if v.Action == "translate" {
		expected = v.Revision - 1
		v.SourceRevision = original.Revision
	}
	if expected != 0 && expected != original.Revision {
		return core.ErrConflict
	}
	filterSnapshot(original.Data, c.Fields, false)
	v.Shared = original.Data
	v.LogicalID = id
	var h contentHead
	err = tx.Where("original_id=? AND locale=?", id, v.Locale).Take(&h).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return err
	}
	// The original is locked. No head means revision zero; a tombstone
	// must still match the exact revision observed by the importer.
	if revision, guarded := translation.ExpectedRevision(ctx); guarded && v.Action == "translate" && revision != h.Head {
		return core.ErrConflict
	}
	if err == gorm.ErrRecordNotFound {
		if v.Action != "translate" {
			return core.ErrNotFound
		}
		h = contentHead{Collection: name, OriginalID: &id, Locale: v.Locale, Head: 1}
		if err := tx.Create(&h).Error; err != nil {
			return err
		}
		v.RecordID = h.ID
		v.Revision = 1
		return nil
	}
	v.RecordID = h.ID
	if v.Action == "translate" {
		v.Revision = h.Head + 1
	}
	patch := v.Data
	if err := v.advance(tx, name, c); err != nil {
		return err
	}
	if v.Action != "patch" || v.SourceRevision == original.Revision {
		return nil
	}
	// One baseline covers the whole translation. Advance it only if this
	// patch addresses every localized change since that baseline.
	base, err := readOne(tx.Where("record_id=? AND revision=?", id, v.SourceRevision))
	if err != nil && err != core.ErrNotFound {
		return err
	}
	filterSnapshot(base.Data, c.Fields, false)
	for key, field := range c.Fields {
		if _, covered := patch[key]; covered || !field.Localized {
			continue
		}
		// Match translation.Diff: null and an absent optional field are equivalent.
		if err == core.ErrNotFound || !reflect.DeepEqual(base.Data[key], original.Data[key]) {
			return nil
		}
	}
	v.SourceRevision = original.Revision
	return nil
}

// The original is locked throughout. Include disabled locales too so changing
// the schema back cannot bring an orphaned publication back to life.
func deleteTranslations(tx *gorm.DB, c core.Collection, name string, original contentRevision, events *[]Event) error {
	var heads []contentRevision
	if err := visible(tx, name, false).Where("h.original_id=?", original.RecordID).Find(&heads).Error; err != nil {
		return err
	}
	for _, head := range heads {
		var prior contentHead
		if events != nil {
			if err := tx.Where("id=?", head.RecordID).Take(&prior).Error; err != nil {
				return err
			}
		}
		v := contentRevision{RecordID: head.RecordID, LogicalID: original.RecordID, Locale: head.Locale, Revision: head.Revision + 1, Actor: original.Actor, Action: "delete"}
		if err := v.advance(tx, name, c); err != nil {
			return err
		}
		if err := tx.Create(&v).Error; err != nil {
			return err
		}
		if events != nil {
			*events = append(*events, Event{Collection: name, RecordID: original.RecordID, Locale: v.Locale, Action: "delete", Revision: v.Revision, PreviousHead: prior.Head, PreviousLive: prior.Live, CreatedAt: v.CreatedAt.UTC()})
		}
		if err := reserve(tx, c, name, v); err != nil {
			return err
		}
	}
	return nil
}
