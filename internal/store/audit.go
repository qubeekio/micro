package store

import (
	"context"
	"time"

	"github.com/qubeekio/micro/internal/core"
)

// HistoryOptions selects revisions strictly older than Before (zero starts at the latest).
type HistoryOptions struct{ Before, Limit int64 }

// AuditEntry includes the restore target and the time of the write.
type AuditEntry struct {
	Record    core.Record
	Target    int64
	CreatedAt time.Time
}

// HistoryPage.Next is the exclusive cursor for another page, or zero at the end.
type HistoryPage struct {
	Items []AuditEntry
	Next  int64
}

// Audit reads physical history, including tombstones, without locale fallback.
func (s *Store) Audit(ctx context.Context, name string, id int64, opts HistoryOptions) (HistoryPage, error) {
	c, ok := s.schema[name]
	if !ok {
		return HistoryPage{}, core.ErrNotFound
	}
	if id <= 0 || opts.Before < 0 || opts.Limit < 0 || opts.Limit > 100 {
		return HistoryPage{}, core.ErrInvalid
	}
	if opts.Limit == 0 {
		opts.Limit = 20
	}
	locale, err := language(c, core.Locale(ctx))
	if err != nil {
		return HistoryPage{}, err
	}
	db := revisions(s.db.WithContext(ctx), name, id, locale)
	if locale != "" {
		// A source can move or be deleted independently of its translation.
		db = db.Select("content_revisions.*, h.locale, src.data AS shared").Joins("LEFT JOIN content_revisions src ON src.record_id=h.original_id AND src.revision=content_revisions.source_revision")
	}
	if opts.Before > 0 {
		db = db.Where("content_revisions.revision < ?", opts.Before)
	}
	var versions []contentRevision
	if err := db.Order("content_revisions.revision DESC").Limit(int(opts.Limit) + 1).Find(&versions).Error; err != nil {
		return HistoryPage{}, err
	}
	page := HistoryPage{Items: make([]AuditEntry, 0, len(versions))}
	for i, v := range versions {
		if int64(i) == opts.Limit {
			page.Next = versions[i-1].Revision
			break
		}
		v.LogicalID = id
		page.Items = append(page.Items, AuditEntry{Record: v.record(c, false), Target: v.Target, CreatedAt: v.CreatedAt})
	}
	return page, nil
}
