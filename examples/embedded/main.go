// Command embedded demonstrates rebuilding a disposable search projection and
// serving a custom HTTP request without a Micro server or internal imports.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"

	"github.com/qubeekio/micro/core"
)

type key struct {
	Locale string
	ID     int64
}
type entry struct {
	generation int64
	text       string
}
type index struct {
	mu      sync.Mutex
	docs    map[key]entry
	reader  *core.PublicReader
	locales []string
}

// Only index explicitly chosen public scalar fields. References are resolved
// when serving results; changes in target visibility need no index fan-out.
func text(r core.Record) string {
	title, _ := r.Data["title"].(string)
	slug, _ := r.Data["slug"].(string)
	return strings.ToLower(strings.TrimSpace(title + " " + slug))
}

func (idx *index) put(k key, generation int64, value string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if prior, ok := idx.docs[k]; ok && prior.generation >= generation {
		return
	}
	// Keep the generation even after deletion so a late worker cannot resurrect it.
	idx.docs[k] = entry{generation, value}
}

func (idx *index) apply(ctx context.Context, e core.Event) error {
	if e.Collection != "articles" {
		return nil
	}
	// A change to the original can affect every fallback and shared field.
	for _, locale := range idx.locales {
		rec, err := idx.reader.Get(core.WithLocale(ctx, locale), "articles", e.RecordID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
		idx.put(key{locale, e.RecordID}, e.ID, text(rec))
	}
	return nil
}

func (idx *index) scan(ctx context.Context) error {
	for _, locale := range idx.locales {
		var cursor int64
		for {
			page, err := idx.reader.Scan(core.WithLocale(ctx, locale), "articles", core.ScanOptions{AfterID: cursor, Limit: 100})
			if err != nil {
				return err
			}
			for _, rec := range page.Items {
				idx.put(key{locale, rec.ID}, 0, text(rec))
			}
			if page.Next == 0 {
				break
			}
			cursor = page.Next
		}
	}
	return nil
}

// Use one dedicated subscription and stop other consumers during rebuild.
// A delayed or leased delivery must not be mistaken for an empty queue.
func (idx *index) catchUp(ctx context.Context, sub *core.Subscription) error {
	through, err := sub.Checkpoint(ctx)
	if err != nil {
		return err
	}
	for {
		done, err := sub.CaughtUp(ctx, through)
		if err != nil || done {
			return err
		}
		ok, err := sub.ProcessNext(ctx, idx.apply)
		if err != nil {
			return err
		}
		if !ok {
			return core.ErrUnavailable
		}
	}
}

func rebuild(ctx context.Context, r *core.Runtime) (*index, *core.Subscription, error) {
	sub, err := r.Subscribe(ctx, "articles.search")
	if err != nil {
		return nil, nil, err
	}
	locales := []string{""}
	if i := r.Schema()["articles"].I18n; i != nil {
		locales = i.Locales
	}
	idx := &index{docs: map[key]entry{}, reader: r.Public(), locales: locales}
	if err := idx.scan(ctx); err != nil {
		return nil, nil, err
	}
	if err := idx.catchUp(ctx, sub); err != nil {
		return nil, nil, err
	}
	return idx, sub, nil
}

// Recheck both visibility and the match before returning any search results.
func (idx *index) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	locale := r.URL.Query().Get("locale")
	if q == "" || !slices.Contains(idx.locales, locale) {
		http.Error(w, "invalid search", 400)
		return
	}
	idx.mu.Lock()
	var ids []int64
	for k, v := range idx.docs {
		if k.Locale == locale && strings.Contains(v.text, q) {
			ids = append(ids, k.ID)
		}
	}
	idx.mu.Unlock()
	slices.Sort(ids)
	if len(ids) > 100 {
		ids = ids[:100]
	}
	rows, err := idx.reader.GetMany(core.WithLocale(r.Context(), locale), "articles", ids)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	hits := []core.Record{}
	for _, id := range ids {
		if row, ok := rows[id]; ok && strings.Contains(text(row), q) {
			hits = append(hits, row)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hits)
}

func run(ctx context.Context) error {
	r, err := core.OpenWith(&core.Config{SchemaDir: "examples/collections", DBDriver: "sqlite", DBDSN: ":memory:"}, core.WithOutbox(core.OutboxConfig{}))
	if err != nil {
		return err
	}
	defer r.Close()
	draft, err := r.Write(ctx, core.Mutation{Actor: "editor", Action: "create", Collection: "articles", Data: core.Data{"title": "Field guide", "slug": "guide", "notes": "private"}})
	if err != nil {
		return err
	}
	idx, sub, err := rebuild(ctx, r)
	if err != nil {
		return err
	}
	if _, err := r.Write(ctx, core.Mutation{Actor: "admin", Action: "publish", Collection: "articles", ID: draft.ID, Revision: draft.Revision}); err != nil {
		return err
	}
	if err := idx.catchUp(ctx, sub); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /search", idx)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/search?q=guide", nil))
	if w.Code != 200 {
		return fmt.Errorf("search status %d", w.Code)
	}
	fmt.Print(w.Body.String())
	return nil
}

func main() {
	if err := run(context.Background()); err != nil {
		panic(err)
	}
}
