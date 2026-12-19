package store

import (
	"context"
	"maps"
	"slices"

	"github.com/qubeekio/micro/internal/core"
)

// A projection must read both ends of a relation in the same snapshot. The
// plain CMS path retains its existing SQL budget. Never return unfiltered IDs
// on failure, even alongside an error.
func project[T any](ctx context.Context, s *Store, name string, public bool, read func(*Store) (T, error), records func(T) []core.Record) (T, error) {
	c := s.schema[name]
	if !public || !hasRelations(c) {
		return read(s)
	}
	var out T
	err := s.withSnapshot(ctx, func(v *Store) error {
		data, err := read(v)
		if err != nil {
			return err
		}
		if _, err := v.filterLinks(ctx, c, records(data), true); err != nil {
			return err
		}
		out = data
		return nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

func (s *Store) withSnapshot(ctx context.Context, fn func(*Store) error) error {
	if s.pool == nil {
		return fn(s)
	}
	return s.View(ctx, fn)
}

func oneRecord(r core.Record) []core.Record { return []core.Record{r} }

func (s *Store) Get(ctx context.Context, name string, id int64, public bool) (core.Record, error) {
	return project(ctx, s, name, public, func(v *Store) (core.Record, error) { return v.get(ctx, name, id, public) }, oneRecord)
}
func (s *Store) Preview(ctx context.Context, name string, id, revision int64) (core.Record, error) {
	return project(ctx, s, name, true, func(v *Store) (core.Record, error) { return v.preview(ctx, name, id, revision) }, oneRecord)
}
func (s *Store) Lookup(ctx context.Context, name, field, value string, public bool) (core.Record, error) {
	return project(ctx, s, name, public, func(v *Store) (core.Record, error) { return v.lookup(ctx, name, field, value, public) }, oneRecord)
}
func (s *Store) GetMany(ctx context.Context, name string, ids []int64, public bool) (map[int64]core.Record, error) {
	if len(ids) == 0 {
		return s.getMany(ctx, name, ids, public)
	}
	return project(ctx, s, name, public, func(v *Store) (map[int64]core.Record, error) { return v.getMany(ctx, name, ids, public) }, func(m map[int64]core.Record) []core.Record { return slices.Collect(maps.Values(m)) })
}
func (s *Store) List(ctx context.Context, name string, q core.Query, public bool) (core.Page, error) {
	if q.Locale != "" {
		ctx = core.WithLocale(ctx, q.Locale)
	}
	return project(ctx, s, name, public, func(v *Store) (core.Page, error) { return v.list(ctx, name, q, public) }, func(p core.Page) []core.Record { return p.Items })
}
func (s *Store) Scan(ctx context.Context, name string, opts ScanOptions, public bool) (ScanPage, error) {
	return project(ctx, s, name, public, func(v *Store) (ScanPage, error) { return v.scan(ctx, name, opts, public) }, func(p ScanPage) []core.Record { return p.Items })
}

// filterLinks only fetches logical IDs and revisions. It never follows the
// target's own references, including when a relation points back to its source.
func (s *Store) filterLinks(ctx context.Context, c core.Collection, records []core.Record, public bool) (map[Ref]int64, error) {
	type link struct {
		data          core.Data
		field, target string
		many          bool
		ids           []int64
	}
	var links []link
	groups := make(map[string]map[int64]bool)
	for _, r := range records {
		for k, value := range r.Data {
			f := c.Fields[k]
			target, many := f.Relation()
			if target == "" {
				continue
			}
			ids, err := f.RelationIDs(value)
			if err != nil || value == nil {
				delete(r.Data, k)
				continue
			}
			links = append(links, link{r.Data, k, target, many, ids})
			if groups[target] == nil {
				groups[target] = map[int64]bool{}
			}
			for _, id := range ids {
				groups[target][id] = true
			}
		}
	}
	revisions := make(map[Ref]int64)
	for name, set := range groups {
		collection, locale, err := s.readScope(ctx, name)
		if err != nil {
			return nil, err
		}
		ids := slices.Collect(maps.Keys(set))
		for len(ids) > 0 {
			n := min(len(ids), 500)
			var matches []struct{ ID, Revision int64 }
			db := snapshots(s.db.WithContext(ctx), name, collection, locale, public)
			if err := db.Select("h.id AS id, content_revisions.revision AS revision").Where("h.id IN ?", ids[:n]).Find(&matches).Error; err != nil {
				return nil, err
			}
			for _, m := range matches {
				revisions[Ref{name, m.ID}] = m.Revision
			}
			ids = ids[n:]
		}
	}
	for _, l := range links {
		visible := make([]any, 0, len(l.ids))
		for _, id := range l.ids {
			if revisions[Ref{l.target, id}] > 0 {
				visible = append(visible, float64(id))
			}
		}
		if l.many {
			l.data[l.field] = visible
		} else if len(visible) == 0 {
			delete(l.data, l.field)
		}
	}
	return revisions, nil
}
