package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/qubeekio/micro/internal/core"
	"github.com/spf13/cobra"
)

// A blueprint is private build input, not a public discovery endpoint.
type blueprint struct {
	Version     int                 `json:"version"`
	Auth        string              `json:"auth"`
	Operations  map[string]string   `json:"operations"`
	AdminOnly   []string            `json:"adminOnly"`
	WriteRules  []string            `json:"writeRules"`
	Widgets     map[string]string   `json:"widgets"`
	Collections map[string]resource `json:"collections"`
}
type resource struct {
	core.Collection
	Columns         []string `json:"columns"`
	Form            []string `json:"form"`
	TranslationForm []string `json:"translationForm,omitempty"`
}

func adminCommand() *cobra.Command {
	var dir, format string
	cmd := &cobra.Command{Use: "admin [collection]", Short: "Generate a private admin blueprint (JSON or TypeScript) from validated manifests", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if format != "json" && format != "ts" {
			return fmt.Errorf("format must be json or ts")
		}
		if dir == "" {
			dir = os.Getenv("APP_SCHEMA_DIR")
			if dir == "" {
				dir = "examples/collections"
			}
		}
		schema, err := core.Load(dir)
		if err != nil {
			return err
		}
		if len(args) > 0 {
			c, ok := schema[args[0]]
			if !ok {
				return fmt.Errorf("unknown collection %q", args[0])
			}
			schema = core.Schema{c.Name: c}
		}
		b := newBlueprint()
		for name, c := range schema {
			r := resource{Collection: c, Form: slices.Sorted(maps.Keys(c.Fields)), Columns: []string{"id", "published", "revision"}}
			for _, key := range r.Form {
				f := c.Fields[key]
				if f.Localized {
					r.TranslationForm = append(r.TranslationForm, key)
				}
				if !f.Private && f.PublicWhen == "" && f.Type != "json" && f.Type != "repeater" && f.Type != "markdown" {
					r.Columns = append(r.Columns, "data."+key)
				}
			}
			b.Collections[name] = r
		}
		raw, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			return err
		}
		if format == "ts" {
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "export const admin = %s as const;\nexport type CollectionName = keyof typeof admin.collections;\n", raw)
		} else {
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
		}
		return err
	}}
	cmd.Flags().StringVar(&dir, "dir", "", "Directory of manifests (APP_SCHEMA_DIR or examples/collections)")
	cmd.Flags().StringVar(&format, "format", "json", "json or ts")
	return cmd
}

func newBlueprint() blueprint {
	return blueprint{
		Version:     1,
		Auth:        "Bearer via authenticated server only; never ship credentials to a browser",
		Collections: make(map[string]resource),
		Operations: map[string]string{
			"translationDiff":   "GET /manage/{collection}/{id}/diff?locale={locale}",
			"list":              "GET /manage/{collection}",
			"translations":      "GET /manage/{collection}/translations?locale={locale}&state={state}&offset={offset}&limit={limit}",
			"getTranslation":    "GET /manage/{collection}/{id}?locale={locale}",
			"createTranslation": "POST /manage/{collection}/{id}/translations?locale={locale}",
			"patchTranslation":  "PATCH /manage/{collection}/{id}?locale={locale}",
			"get":               "GET /manage/{collection}/{id}",
			"create":            "POST /manage/{collection}",
			"patch":             "PATCH /manage/{collection}/{id}",
			"history":           "GET /manage/{collection}/{id}/history",
			"restore":           "POST /manage/{collection}/{id}/restore",
			"publish":           "POST /manage/{collection}/{id}/publish",
			"unpublish":         "POST /manage/{collection}/{id}/unpublish",
			"delete":            "DELETE /manage/{collection}/{id}",
		},
		AdminOnly: []string{"publish", "unpublish", "delete"},
		WriteRules: []string{
			"Send field values as a JSON object for create and patch; restore takes {target: revision}.",
			"Mutations on an id require If-Match: revision. On 409 reload and reconcile, never blindly retry.",
			"Bind fields to record.data; replace repeater arrays in full. Keep private fields out of public views.",
			"Create and patch write drafts. Publish explicitly.",
			"For singleton collections, edit the existing record instead of creating another.",
			"For translation publish, unpublish, history, delete and restore, append ?locale={locale} to the operation URL. Use the translation revision for mutations.",
			"For non-default locales, send only translationForm fields. Create with If-Match: original head revision; patch with If-Match: translation revision and If-Source-Match: original head revision.",
		},
		Widgets: map[string]string{
			"string": "text", "markdown": "markdown", "integer": "number", "boolean": "checkbox",
			"date": "date", "strings": "tags", "json": "json", "repeater": "repeatable-group",
		},
	}
}
