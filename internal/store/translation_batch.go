package store

import (
	"context"

	"github.com/qubeekio/micro/internal/core"
)

// TranslationBatch reads working translation metadata and only the source
// revisions needed for comparison, keyed by logical ID. Never use for public reads.
func (s *Store) TranslationBatch(ctx context.Context, name string, originals []core.Record) (map[int64]core.Record, map[int64]core.Data, error) {
	c, ok := s.schema[name]
	if !ok {
		return nil, nil, core.ErrNotFound
	}
	locale, err := language(c, core.Locale(ctx))
	if err != nil || locale == "" || len(originals) > 100 {
		return nil, nil, core.ErrInvalid
	}
	targets := make(map[int64]core.Record, len(originals))
	bases := make(map[int64]core.Data)
	if len(originals) == 0 {
		return targets, bases, nil
	}
	ids := make([]int64, len(originals))
	for i, original := range originals {
		ids[i] = original.ID
	}
	var versions []contentRevision
	// Include tombstones: a fresh export must identify the exact deletion it saw.
	err = s.db.WithContext(ctx).Model(&contentRevision{}).
		Select("h.original_id AS logical_id, content_revisions.revision, content_revisions.source_revision, content_revisions.action").
		Joins("JOIN content_heads h ON h.id=content_revisions.record_id AND h.head=content_revisions.revision").
		Where("h.collection=? AND h.locale=? AND h.original_id IN ?", name, locale, ids).Find(&versions).Error
	if err != nil {
		return nil, nil, err
	}
	for _, v := range versions {
		targets[v.LogicalID] = v.record(c, false)
	}
	var pairs [][]any
	for _, original := range originals {
		if target, ok := targets[original.ID]; ok && target.Action != "delete" && target.SourceRevision != original.Revision {
			pairs = append(pairs, []any{original.ID, target.SourceRevision})
		}
	}
	if len(pairs) > 0 {
		var history []contentRevision
		err := s.db.WithContext(ctx).Select("record_id, data").
			Where("(record_id, revision) IN ?", pairs).Find(&history).Error
		if err != nil {
			return nil, nil, err
		}
		for _, old := range history {
			bases[old.RecordID] = old.Data
		}
	}
	return targets, bases, nil
}
