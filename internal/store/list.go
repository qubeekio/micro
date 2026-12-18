package store

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

// List processes a single ordered snapshot so totals cannot drift during pagination.
func (s *Store) List(ctx context.Context, name string, q core.Query, public bool) (core.Page, error) {
	c, ok := s.schema[name]
	if !ok {
		return core.Page{}, core.ErrNotFound
	}
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Sort == "" {
		q.Sort = c.DefaultSort
	}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || !utf8.ValidString(q.Q) {
		return core.Page{}, core.ErrInvalid
	}
	key := strings.TrimPrefix(q.Sort, "-")
	if q.Sort != "" && !allowed(c, key, c.Sort, public) {
		return core.Page{}, core.ErrInvalid
	}
	jsonFilters := core.Data{}
	for field, value := range q.Filter {
		if !allowed(c, field, c.Filters, public) || !validValue(c.Fields[field], value) {
			return core.Page{}, core.ErrInvalid
		}
		if c.Fields[field].Type == "json" {
			var decoded any
			if core.DecodeJSON([]byte(value), &decoded) != nil {
				return core.Page{}, core.ErrInvalid
			}
			jsonFilters[field] = decoded
		}
	}
	q.Q = strings.ToLower(strings.TrimSpace(q.Q))
	if q.Q != "" && !slices.ContainsFunc(c.Search, func(k string) bool { f, ok := c.Fields[k]; return ok && (!public || !f.Private) }) {
		return core.Page{}, core.ErrInvalid
	}
	if q.Locale == "" {
		q.Locale = core.Locale(ctx)
	}
	locale, err := language(c, q.Locale)
	if err != nil {
		return core.Page{}, err
	}
	ordered := func(db *gorm.DB) *gorm.DB {
		if key == "" {
			return db.Order("h.id")
		}
		return orderBy(db, locale != "", key, c.Fields[key], strings.HasPrefix(q.Sort, "-"))
	}
	page := core.Page{Items: make([]core.Record, 0, q.Limit)}
	if len(q.Filter) == 0 && q.Q == "" {
		// Use one snapshot even when the offset is past the last row, where a
		// window count would return no total. Count without sorting or JSON reads.
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			base := snapshots(tx, name, c, locale, public).Session(&gorm.Session{})
			var total int64
			if err := base.Count(&total).Error; err != nil {
				return err
			}
			page.Total = int(total)
			if q.Offset >= page.Total {
				return nil
			}
			var versions []contentRevision
			if err := ordered(base).Limit(q.Limit).Offset(q.Offset).Find(&versions).Error; err != nil {
				return err
			}
			for _, v := range versions {
				page.Items = append(page.Items, v.record(c, public))
			}
			return nil
		}, dialectOf(s.db).pageOptions())
		if err != nil {
			return core.Page{}, err
		}
		return page, nil
	}
	db := ordered(snapshots(s.db.WithContext(ctx), name, c, locale, public))
	// Streaming keeps memory bounded to one page and gives all drivers the same
	// Unicode substring and array membership semantics, independent of DB locale.
	rows, err := db.Rows()
	if err != nil {
		return core.Page{}, err
	}
	defer rows.Close()
	// Localized unique values are reserved per language. Resolve collisions
	// among matching rows before applying the offset, regardless of sort order.
	preferExact := false
	if public && locale != "" && c.I18n.Fallback {
		for k := range q.Filter {
			if f := c.Fields[k]; f.Unique && f.Localized {
				preferExact = true
				break
			}
		}
	}
	exact := false
	for rows.Next() {
		var v contentRevision
		if err := db.ScanRows(rows, &v); err != nil {
			return core.Page{}, err
		}
		r := v.record(c, public)
		if !matches(r.Data, c.Search, q, jsonFilters) {
			continue
		}
		if preferExact {
			if r.Locale == locale {
				exact = true
				page.Items = page.Items[:0]
				page.Total = 0
			} else if exact {
				continue
			}
		}
		if page.Total >= q.Offset && len(page.Items) < q.Limit {
			page.Items = append(page.Items, r)
		}
		page.Total++
	}
	return page, rows.Err()
}

func orderBy(db *gorm.DB, translated bool, key string, f core.Field, desc bool) *gorm.DB {
	column := "content_revisions.data"
	if translated && !f.Localized {
		column = "d.data"
	}
	return db.Clauses(dialectOf(db).order(column, key, f.Type == "integer", desc))
}

func allowed(c core.Collection, key string, keys []string, public bool) bool {
	f, ok := c.Fields[key]
	return ok && (!public || (!f.Private && f.PublicWhen == "")) && slices.Contains(keys, key)
}

func validValue(f core.Field, value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	switch f.Type {
	case "integer":
		n, err := strconv.ParseInt(value, 10, 64)
		return err == nil && strconv.FormatInt(n, 10) == value
	case "boolean":
		return value == "true" || value == "false"
	case "date":
		_, err := time.Parse(time.DateOnly, value)
		return err == nil
	case "json":
		return json.Valid([]byte(value))
	case "string", "markdown":
		return f.Max == 0 || utf8.RuneCountInString(value) <= f.Max
	case "strings":
		return true
	}
	return false
}

func matches(data core.Data, search []string, q core.Query, jsonFilters core.Data) bool {
	for k, want := range q.Filter {
		if decoded, ok := jsonFilters[k]; ok {
			if got, present := data[k]; !present || !reflect.DeepEqual(got, decoded) {
				return false
			}
			continue
		}
		switch v := data[k].(type) {
		case nil:
			return false
		case []any:
			if !slices.Contains(v, any(want)) {
				return false
			}
		default:
			if text(v) != want {
				return false
			}
		}
	}
	if q.Q == "" {
		return true
	}
	for _, k := range search {
		v := data[k]
		if values, ok := v.([]any); ok {
			for _, value := range values {
				if strings.Contains(strings.ToLower(text(value)), q.Q) {
					return true
				}
			}
		} else if v != nil && strings.Contains(strings.ToLower(text(v)), q.Q) {
			return true
		}
	}
	return false
}

func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}
