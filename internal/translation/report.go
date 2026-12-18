// Package translation compares working copies for authenticated editors only.
package translation

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/qubeekio/micro/internal/core"
)

type expectedRevisionKey struct{}

// WithExpectedRevision guards translation creation against intervening deletions.
// Zero means the translation has never existed.
func WithExpectedRevision(ctx context.Context, revision int64) context.Context {
	return context.WithValue(ctx, expectedRevisionKey{}, revision)
}

// ExpectedRevision distinguishes an explicit zero from an unconditional create.
func ExpectedRevision(ctx context.Context) (int64, bool) {
	revision, ok := ctx.Value(expectedRevisionKey{}).(int64)
	return revision, ok
}

// Reader must implement non-fallback working reads when public is false.
type Reader interface {
	List(context.Context, string, core.Query, bool) (core.Page, error)
	Get(context.Context, string, int64, bool) (core.Record, error)
	History(context.Context, string, int64) ([]core.Record, error)
}

// batchReader is optional so existing Reader implementations remain usable.
type batchReader interface {
	TranslationBatch(context.Context, string, []core.Record) (map[int64]core.Record, map[int64]core.Data, error)
}

func readBatch(ctx context.Context, db Reader, c core.Collection, locale string, originals []core.Record) (map[int64]core.Record, map[int64]core.Data, error) {
	dst := core.WithLocale(ctx, locale)
	if batch, ok := db.(batchReader); ok {
		return batch.TranslationBatch(dst, c.Name, originals)
	}
	targets := make(map[int64]core.Record, len(originals))
	bases := make(map[int64]core.Data)
	for _, original := range originals {
		target, err := db.Get(dst, c.Name, original.ID, false)
		if errors.Is(err, core.ErrNotFound) {
			history, err := db.History(dst, c.Name, original.ID)
			if err != nil && !errors.Is(err, core.ErrNotFound) {
				return nil, nil, err
			}
			if len(history) > 0 && history[0].Action == "delete" {
				targets[original.ID] = history[0]
			}
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		targets[original.ID] = target
		if target.SourceRevision != original.Revision {
			history, err := db.History(ctx, c.Name, original.ID)
			if err != nil {
				return nil, nil, err
			}
			for _, old := range history {
				if old.Revision == target.SourceRevision {
					bases[original.ID] = old.Data
					break
				}
			}
		}
	}
	return targets, bases, nil
}

func valid(c core.Collection, locale string) bool {
	return c.I18n != nil && locale != "" && locale != c.I18n.Default && slices.Contains(c.I18n.Locales, locale)
}

// Status paginates after filtering. Revision is the target's CAS token;
// source_revision is the original's current token for creating a translation.
func Status(ctx context.Context, db Reader, c core.Collection, locale, state string, offset, limit int) (core.Data, error) {
	if state == "" {
		state = "all"
	}
	if limit == 0 {
		limit = 20
	}
	if !valid(c, locale) || !slices.Contains([]string{"all", "missing", "outdated"}, state) || offset < 0 || limit < 1 || limit > 100 {
		return nil, core.ErrInvalid
	}
	src := core.WithLocale(ctx, c.I18n.Default)
	items := make([]core.Data, 0, limit)
	total := 0
	for start := 0; ; {
		page, err := db.List(src, c.Name, core.Query{Offset: start, Limit: 100}, false)
		if err != nil {
			return nil, err
		}
		targets, bases, err := readBatch(src, db, c, locale, page.Items)
		if err != nil {
			return nil, err
		}
		for _, original := range page.Items {
			target, found := targets[original.ID]
			status := "draft"
			switch {
			case !found || target.Action == "delete":
				target.SourceRevision = 0
				status = "missing"
			case target.SourceRevision != original.Revision:
				changes, err := changed(c, original, target.SourceRevision, bases)
				if err != nil {
					return nil, err
				}
				if len(changes) > 0 {
					status = "outdated"
				} else if target.Published {
					status = "published"
				}
			case target.Published:
				status = "published"
			}
			if state != "all" && state != status {
				continue
			}
			if total >= offset && len(items) < limit {
				items = append(items, core.Data{"id": original.ID, "source_revision": original.Revision, "revision": target.Revision, "based_on": target.SourceRevision, "published": target.Published, "status": status})
			}
			total++
		}
		start += len(page.Items)
		if len(page.Items) == 0 || start >= page.Total {
			break
		}
	}
	return core.Data{"items": items, "total": total, "locale": locale, "source_locale": c.I18n.Default}, nil
}

// Diff compares translatable source fields, never shared fields or audit events.
func Diff(ctx context.Context, db Reader, c core.Collection, id int64, locale string) (core.Data, error) {
	if !valid(c, locale) || id <= 0 {
		return nil, core.ErrInvalid
	}
	src := core.WithLocale(ctx, c.I18n.Default)
	original, err := db.Get(src, c.Name, id, false)
	if err != nil {
		return nil, err
	}
	targets, bases, err := readBatch(src, db, c, locale, []core.Record{original})
	if err != nil {
		return nil, err
	}
	target, ok := targets[id]
	if !ok || target.Action == "delete" {
		return nil, core.ErrNotFound
	}
	changes, err := changed(c, original, target.SourceRevision, bases)
	if err != nil {
		return nil, err
	}
	return core.Data{"id": id, "locale": locale, "source_locale": c.I18n.Default, "source_revision": original.Revision, "based_on": target.SourceRevision, "revision": target.Revision, "changes": changes}, nil
}

func changed(c core.Collection, now core.Record, base int64, bases map[int64]core.Data) (core.Data, error) {
	changes := core.Data{}
	if base == now.Revision {
		return changes, nil
	}
	old, ok := bases[now.ID]
	if !ok {
		return nil, core.ErrConflict
	}
	for k, f := range c.Fields {
		if f.Localized && !reflect.DeepEqual(old[k], now.Data[k]) {
			changes[k] = core.Data{"before": old[k], "after": now.Data[k]}
		}
	}
	return changes, nil
}
