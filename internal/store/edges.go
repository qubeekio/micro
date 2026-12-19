package store

import (
	"context"
	"maps"
	"slices"

	"github.com/qubeekio/micro/internal/core"
)

// Edge describes one visible link. Position is zero-based after filtering.
type Edge struct {
	Source         Ref
	SourceRevision int64
	Field          string
	Position       int
	Target         Ref
	TargetRevision int64
}

// RelationQuery limits one hop. FromCollection restricts the source collection.
type RelationQuery struct {
	FromCollection string
	Fields         []string
	Offset, Limit  int
}

// Edges orders results by source collection, logical ID, field and position.
// The reverse index only nominates candidates: a draft, another translation
// or a hidden field can also have contributed the same index entry.
func (s *Store) Edges(ctx context.Context, refs []Ref, q RelationQuery, public, incoming bool) ([]Edge, error) {
	if len(refs) > 500 || q.Limit < 0 || q.Limit > 500 || q.Offset < 0 || len(q.Fields) > 100 {
		return nil, core.ErrInvalid
	}
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.FromCollection != "" {
		if _, ok := s.schema[q.FromCollection]; !ok {
			return nil, core.ErrNotFound
		}
	}
	inputs := make(map[Ref]bool, len(refs))
	groups := map[string][]int64{}
	var targets []int64
	for _, ref := range refs {
		if ref.ID <= 0 {
			return nil, core.ErrInvalid
		}
		if _, _, err := s.readScope(ctx, ref.Collection); err != nil {
			return nil, err
		}
		if inputs[ref] {
			continue
		}
		inputs[ref] = true
		groups[ref.Collection] = append(groups[ref.Collection], ref.ID)
		targets = append(targets, ref.ID)
	}
	out := make([]Edge, 0, q.Limit)
	if len(inputs) == 0 {
		return out, nil
	}
	err := s.withSnapshot(ctx, func(v *Store) error {
		for _, name := range slices.Sorted(maps.Keys(s.schema)) {
			c := s.schema[name]
			if q.FromCollection != "" && q.FromCollection != name || !hasRelations(c) {
				continue
			}
			ids := groups[name]
			slices.Sort(ids)
			var after int64
			for {
				if incoming {
					var rows []struct{ SourceID int64 }
					db := v.db.WithContext(ctx).Table("content_relations e").Select("DISTINCT e.source_id").Joins("JOIN content_heads h ON h.id=e.source_id").Where("h.collection=? AND e.target_id IN ? AND e.source_id>?", name, targets, after)
					if len(q.Fields) > 0 {
						db = db.Where("e.field IN ?", q.Fields)
					}
					if err := db.Order("e.source_id").Limit(100).Find(&rows).Error; err != nil {
						return err
					}
					ids = nil
					for _, row := range rows {
						ids = append(ids, row.SourceID)
					}
				}
				if len(ids) == 0 {
					break
				}
				records, err := v.getMany(ctx, name, ids, public)
				if err != nil {
					return err
				}
				revisions, err := v.filterLinks(ctx, c, slices.Collect(maps.Values(records)), public)
				if err != nil {
					return err
				}
				for _, id := range ids {
					rec, ok := records[id]
					if !ok {
						continue
					}
					for _, key := range slices.Sorted(maps.Keys(rec.Data)) {
						field := c.Fields[key]
						target, _ := field.Relation()
						if target == "" || len(q.Fields) > 0 && !slices.Contains(q.Fields, key) {
							continue
						}
						field.Required = false // A required list can become empty after visibility filtering.
						links, err := field.RelationIDs(rec.Data[key])
						if err != nil {
							return err
						}
						for pos, to := range links {
							ref := Ref{target, to}
							if incoming && !inputs[ref] {
								continue
							}
							if q.Offset > 0 {
								q.Offset--
								continue
							}
							out = append(out, Edge{Source: Ref{name, id}, SourceRevision: rec.Revision, Field: key, Position: pos, Target: ref, TargetRevision: revisions[ref]})
							if len(out) == q.Limit {
								return nil
							}
						}
					}
				}
				if !incoming || len(ids) < 100 {
					break
				}
				after = ids[len(ids)-1]
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
