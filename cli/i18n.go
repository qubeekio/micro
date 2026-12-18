package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qubeekio/micro/internal/core"
	"github.com/spf13/cobra"
)

// I18nCommand manages translation drafts through the private API only.
func I18nCommand() *cobra.Command {
	var collection, locale string
	root := &cobra.Command{Use: "i18n", Short: "Manage translation drafts via APP_MANAGE_ADDR (APP_EDITOR_TOKEN or APP_TOKEN)"}
	root.PersistentFlags().StringVar(&collection, "collection", "", "Collection name (required)")
	root.PersistentFlags().StringVar(&locale, "locale", "", "Translation locale (required)")
	for _, op := range []struct{ name, help string }{
		{"status", "List translation states as JSON"}, {"missing", "List missing translations as JSON"}, {"outdated", "List outdated translations as JSON"},
		{"export", "Write JSON to stdout; edit items[].data, keeping source and revisions intact"},
		{"import", "Read exported JSON from stdin; skip empty data, save drafts only"},
	} {
		root.AddCommand(&cobra.Command{Use: op.name, Short: op.help, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := newTranslationClient(collection, locale)
			if err != nil {
				return err
			}
			defer client.http.CloseIdleConnections()
			ctx := cmd.Context()
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			if op.name == "import" {
				count, err := client.importDrafts(ctx, cmd.InOrStdin())
				if err != nil {
					return fmt.Errorf("import stopped after %d drafts: %w", count, err)
				}
				return enc.Encode(map[string]int{"imported": count})
			}
			state := op.name
			if state == "status" || state == "export" {
				state = "all"
			}
			list, err := client.list(ctx, state)
			if err != nil {
				return err
			}
			if op.name != "export" {
				return enc.Encode(list)
			}
			bundle, err := client.exportDrafts(ctx, list.Items)
			if err != nil {
				return err
			}
			return enc.Encode(bundle)
		}})
	}
	return root
}

type translationClient struct {
	http                            http.Client
	base, token, collection, locale string
}

func newTranslationClient(collection, locale string) (*translationClient, error) {
	if !regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`).MatchString(collection) || !regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`).MatchString(locale) {
		return nil, errors.New("valid --collection and --locale are required")
	}
	token := strings.TrimSpace(os.Getenv("APP_EDITOR_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("APP_TOKEN"))
	}
	if token == "" {
		return nil, errors.New("APP_EDITOR_TOKEN or APP_TOKEN is required")
	}
	addr := os.Getenv("APP_MANAGE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8081"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid APP_MANAGE_ADDR")
	}
	return &translationClient{collection: collection, locale: locale, token: token, base: u.Scheme + "://" + u.Host + "/manage/" + collection,
		http: http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *translationClient) request(ctx context.Context, method, path string, revision, sourceRevision int64, data draftData, out any) error {
	var body io.Reader
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return errors.New("invalid draft data")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return errors.New("invalid management request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
		if method == "POST" {
			req.Header.Set("If-Match", strconv.FormatInt(sourceRevision, 10))
			req.Header.Set("If-Translation-Match", strconv.FormatInt(revision, 10))
		} else {
			req.Header.Set("If-Match", strconv.FormatInt(revision, 10))
			req.Header.Set("If-Source-Match", strconv.FormatInt(sourceRevision, 10))
		}
	}
	// Transport errors and server responses can contain credentials or private content.
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("management %s failed", method)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("management %s: HTTP %d", method, resp.StatusCode)
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	dec.UseNumber()
	if out != nil && dec.Decode(out) != nil {
		return errors.New("invalid management response")
	}
	return nil
}

type translationState struct {
	ID             int64  `json:"id"`
	SourceRevision int64  `json:"source_revision"`
	Revision       int64  `json:"revision"`
	Status         string `json:"status"`
}

func (s translationState) missing() bool {
	return s.Revision == 0 || s.Status == "missing"
}

type translationList struct {
	Items []translationState `json:"items"`
	Total int                `json:"total"`
}

func (c *translationClient) list(ctx context.Context, state string) (translationList, error) {
	result := translationList{Items: []translationState{}}
	for {
		path := fmt.Sprintf("/translations?locale=%s&state=%s&offset=%d&limit=100", c.locale, state, len(result.Items))
		page := translationList{Total: -1}
		if err := c.request(ctx, "GET", path, 0, 0, nil, &page); err != nil {
			return result, err
		}
		result.Items = append(result.Items, page.Items...)
		result.Total = page.Total
		if len(result.Items) == page.Total {
			return result, nil
		}
		if len(page.Items) == 0 || len(result.Items) > page.Total {
			return result, errors.New("inconsistent translation page")
		}
	}
}

type draftData map[string]any

type translationDraft struct {
	translationState
	Source draftData `json:"source"`
	Data   draftData `json:"data"`
}
type translationBundle struct {
	Collection string             `json:"collection"`
	Locale     string             `json:"locale"`
	Items      []translationDraft `json:"items"`
}

func (c *translationClient) fields(ctx context.Context) (map[string]core.Field, error) {
	var schema struct {
		Collection core.Collection `json:"collection"`
	}
	if err := c.request(ctx, "GET", "/schema", 0, 0, nil, &schema); err != nil {
		return nil, err
	}
	i := schema.Collection.I18n
	if i == nil || i.Default == "" || c.locale == i.Default || !slices.Contains(i.Locales, c.locale) {
		return nil, errors.New("expected a configured non-default translation locale")
	}
	for _, f := range schema.Collection.Fields {
		if f.Localized {
			return schema.Collection.Fields, nil
		}
	}
	return nil, errors.New("no localized fields")
}
func (c *translationClient) head(ctx context.Context, path string, revision int64) (draftData, error) {
	var record struct {
		Revision int64     `json:"revision"`
		Data     draftData `json:"data"`
	}
	if err := c.request(ctx, "GET", path, 0, 0, nil, &record); err != nil {
		return nil, err
	}
	if revision <= 0 || record.Revision != revision {
		return nil, errors.New("revision changed; export again")
	}
	return record.Data, nil
}
func localized(data draftData, fields map[string]core.Field) draftData {
	result := draftData{}
	for k, v := range data {
		if fields[k].Localized {
			result[k] = v
		}
	}
	return result
}
func (c *translationClient) exportDrafts(ctx context.Context, items []translationState) (translationBundle, error) {
	b := translationBundle{c.collection, c.locale, make([]translationDraft, 0, len(items))}
	fields, err := c.fields(ctx)
	if err != nil {
		return b, err
	}
	for _, item := range items {
		path := "/" + strconv.FormatInt(item.ID, 10)
		source, err := c.head(ctx, path, item.SourceRevision)
		if err != nil {
			return b, fmt.Errorf("original %d: %w", item.ID, err)
		}
		var data draftData
		if !item.missing() {
			data, err = c.head(ctx, path+"?locale="+c.locale, item.Revision)
			if err != nil {
				return b, fmt.Errorf("translation %d: %w", item.ID, err)
			}
		}
		b.Items = append(b.Items, translationDraft{item, localized(source, fields), localized(data, fields)})
	}
	return b, nil
}
func (c *translationClient) importDrafts(ctx context.Context, in io.Reader) (int, error) {
	var b translationBundle
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if dec.Decode(&b) != nil || dec.Decode(new(any)) != io.EOF || b.Collection != c.collection || b.Locale != c.locale || b.Items == nil {
		return 0, errors.New("invalid translation export or collection/locale mismatch")
	}
	fields, err := c.fields(ctx)
	if err != nil {
		return 0, err
	}
	seen := map[int64]bool{}
	for _, item := range b.Items {
		if item.ID <= 0 || seen[item.ID] || item.SourceRevision <= 0 || item.Revision < 0 || item.Data == nil || len(localized(item.Data, fields)) != len(item.Data) {
			return 0, fmt.Errorf("invalid draft or non-localized field for id %d", item.ID)
		}
		seen[item.ID] = true
	}
	count := 0
	for _, item := range b.Items {
		if len(item.Data) == 0 {
			continue
		}
		path := "/" + strconv.FormatInt(item.ID, 10)
		if !item.missing() {
			current, err := c.head(ctx, path+"?locale="+c.locale, item.Revision)
			if err != nil {
				return count, fmt.Errorf("translation %d: %w", item.ID, err)
			}
			// Reimporting unchanged data must not create a revision.
			for key, value := range item.Data {
				if reflect.DeepEqual(current[key], value) {
					delete(item.Data, key)
				}
			}
			if len(item.Data) == 0 {
				continue
			}
		}
		if _, err := c.head(ctx, path, item.SourceRevision); err != nil {
			return count, fmt.Errorf("original %d: %w", item.ID, err)
		}
		method := "PATCH"
		if item.missing() {
			method = "POST"
			path += "/translations"
		}
		if err := c.request(ctx, method, path+"?locale="+c.locale, item.Revision, item.SourceRevision, item.Data, nil); err != nil {
			return count, fmt.Errorf("translation %d: %w", item.ID, err)
		}
		count++
	}
	return count, nil
}
