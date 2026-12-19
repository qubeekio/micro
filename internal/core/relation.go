package core

import (
	"fmt"
	"strings"
)

// Keep Field and Collection source-compatible with positional 1.x literals.
// Relation metadata is encoded in the existing Type in the normalized schema.
type manifestField struct {
	Field      `yaml:",inline"`
	Collection *string `yaml:"collection"`
	Multiple   *bool   `yaml:"multiple"`
}

type collectionManifest struct {
	Singleton   bool                     `yaml:"singleton"`
	Name        string                   `yaml:"name"`
	Description string                   `yaml:"description"`
	Fields      map[string]manifestField `yaml:"fields"`
	Search      []string                 `yaml:"search"`
	Filters     []string                 `yaml:"filters"`
	Sort        []string                 `yaml:"sort"`
	DefaultSort string                   `yaml:"defaultSort"`
}

func (m collectionManifest) collection(locales *I18n) (Collection, error) {
	c := Collection{Name: m.Name, Description: m.Description, I18n: locales, Singleton: m.Singleton, Search: m.Search, Filters: m.Filters, Sort: m.Sort, DefaultSort: m.DefaultSort, Fields: make(map[string]Field, len(m.Fields))}
	for key, raw := range m.Fields {
		f := raw.Field
		if f.Type == "relation" {
			if raw.Collection == nil || !identifier.MatchString(*raw.Collection) {
				return Collection{}, fmt.Errorf("invalid target for relation %s", key)
			}
			if raw.Multiple != nil && *raw.Multiple {
				f.Type = "relations"
			}
			f.Type += ":" + *raw.Collection
		} else if raw.Collection != nil || raw.Multiple != nil {
			return Collection{}, fmt.Errorf("collection and multiple require relation: %s", key)
		}
		c.Fields[key] = f
	}
	return c, nil
}

// Relation reports the target collection and cardinality. An empty target
// denotes an ordinary field. Targets always refer to logical document IDs.
func (f Field) Relation() (target string, multiple bool) {
	kind, name, ok := strings.Cut(f.Type, ":")
	if !ok || (kind != "relation" && kind != "relations") || !identifier.MatchString(name) {
		return "", false
	}
	return name, kind == "relations"
}

const maxLinks = 100

// RelationIDs validates and normalizes SDK inputs and decoded JSON values.
func (f Field) RelationIDs(value any) ([]int64, error) {
	target, many := f.Relation()
	if target == "" {
		return nil, ErrInvalid
	}
	if value == nil && !f.Required {
		return nil, nil
	}
	items := []any{value}
	if many {
		switch a := value.(type) {
		case []any:
			items = a
		case []int64:
			if a == nil || len(a) > maxLinks {
				return nil, ErrInvalid
			}
			items = make([]any, len(a))
			for i, n := range a {
				items[i] = n
			}
		default:
			return nil, ErrInvalid
		}
		if items == nil || f.Required && len(items) == 0 || len(items) > maxLinks || f.Max > 0 && len(items) > f.Max {
			return nil, ErrInvalid
		}
	}
	ids := make([]int64, 0, len(items))
	seen := make(map[int64]bool, len(items))
	for _, item := range items {
		var id int64
		switch n := item.(type) {
		case int:
			id = int64(n)
		case int64:
			id = n
		case float64:
			id = int64(n)
			if float64(id) != n {
				return nil, ErrInvalid
			}
		default:
			return nil, ErrInvalid
		}
		if id <= 0 || id >= 1<<53 || seen[id] {
			return nil, ErrInvalid
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}
