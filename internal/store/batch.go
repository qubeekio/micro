package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"unicode/utf8"

	"github.com/qubeekio/micro/internal/core"
)

// Ref identifies a logical document, independent of translation and revision.
type Ref struct {
	Collection string
	ID         int64
}

// ScanOptions selects the next page in increasing logical ID order.
type ScanOptions struct {
	AfterID int64
	Limit   int
}

// ScanPage.Next is zero at the end, otherwise pass it as AfterID.
type ScanPage struct {
	Items []core.Record
	Next  int64
}

const maxBatch = 4096

func (s *Store) readScope(ctx context.Context, name string) (core.Collection, string, error) {
	c, ok := s.schema[name]
	if !ok {
		return c, "", core.ErrNotFound
	}
	locale, err := language(c, core.Locale(ctx))
	return c, locale, err
}

// GetMany resolves IDs in bounded chunks below the SQLite parameter limit.
func (s *Store) GetMany(ctx context.Context, name string, ids []int64, public bool) (map[int64]core.Record, error) {
	c, locale, err := s.readScope(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(ids) > maxBatch {
		return nil, core.ErrInvalid
	}
	seen := make(map[int64]bool, len(ids))
	unique := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, core.ErrInvalid
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	out := make(map[int64]core.Record, len(unique))
	for len(unique) > 0 {
		n := min(len(unique), 500)
		var versions []contentRevision
		db := snapshots(s.db.WithContext(ctx), name, c, locale, public)
		if err := db.Where("h.id IN ?", unique[:n]).Find(&versions).Error; err != nil {
			return nil, err
		}
		for _, v := range versions {
			r := v.record(c, public)
			out[r.ID] = r
		}
		unique = unique[n:]
	}
	return out, nil
}

// Resolve groups mixed references by collection. Use a View to pin multiple statements.
func (s *Store) Resolve(ctx context.Context, refs []Ref, public bool) (map[Ref]core.Record, error) {
	if len(refs) > maxBatch {
		return nil, core.ErrInvalid
	}
	groups := make(map[string][]int64)
	for _, ref := range refs {
		groups[ref.Collection] = append(groups[ref.Collection], ref.ID)
	}
	out := make(map[Ref]core.Record, len(refs))
	for name, ids := range groups {
		records, err := s.GetMany(ctx, name, ids, public)
		if err != nil {
			return nil, err
		}
		for id, r := range records {
			out[Ref{name, id}] = r
		}
	}
	return out, nil
}

// Lookup uses reservations only as candidates: a key can belong to a draft,
// a publication, or both. Never return a match without checking the visible value.
func (s *Store) Lookup(ctx context.Context, name, field, value string, public bool) (core.Record, error) {
	c, locale, err := s.readScope(ctx, name)
	if err != nil {
		return core.Record{}, err
	}
	f := c.Fields[field]
	if !f.Unique || !utf8.ValidString(value) || public && (f.Private || f.PublicWhen != "") {
		return core.Record{}, core.ErrInvalid
	}
	keys := []string{field}
	if locale != "" && f.Localized {
		keys = []string{field + ":" + locale}
		if public && c.I18n.Fallback {
			keys = append(keys, field)
		}
	}
	db := snapshots(s.db.WithContext(ctx), name, c, locale, public)
	var versions []contentRevision
	err = db.Where(`h.id IN (SELECT COALESCE(owner.original_id,owner.id) FROM content_keys k
 JOIN content_heads owner ON owner.id=k.record_id WHERE k.collection=? AND k.field IN ? AND k.digest=?)`, name, keys, fmt.Sprintf("%x", sha256.Sum256([]byte(value)))).Find(&versions).Error
	if err != nil {
		return core.Record{}, err
	}
	var fallback core.Record
	for _, v := range versions {
		r := v.record(c, public)
		if r.Data[field] != value {
			continue
		}
		if locale == "" || r.Locale == locale {
			return r, nil
		}
		fallback = r
	}
	if fallback.ID != 0 {
		return fallback, nil
	}
	return core.Record{}, core.ErrNotFound
}

// Scan avoids COUNT and OFFSET. It is not a snapshot across calls outside View.
func (s *Store) Scan(ctx context.Context, name string, opts ScanOptions, public bool) (ScanPage, error) {
	c, locale, err := s.readScope(ctx, name)
	if err != nil {
		return ScanPage{}, err
	}
	if opts.AfterID < 0 || opts.Limit < 0 || opts.Limit > 500 {
		return ScanPage{}, core.ErrInvalid
	}
	if opts.Limit == 0 {
		opts.Limit = 100
	}
	var versions []contentRevision
	db := snapshots(s.db.WithContext(ctx), name, c, locale, public)
	if err := db.Where("h.id > ?", opts.AfterID).Order("h.id").Limit(opts.Limit + 1).Find(&versions).Error; err != nil {
		return ScanPage{}, err
	}
	page := ScanPage{Items: make([]core.Record, 0, len(versions))}
	for i, v := range versions {
		if i == opts.Limit {
			page.Next = page.Items[i-1].ID
			break
		}
		page.Items = append(page.Items, v.record(c, public))
	}
	return page, nil
}
