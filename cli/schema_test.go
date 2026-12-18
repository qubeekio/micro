package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func runSchema(args ...string) (string, error) {
	cmd := SchemaCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func loadManifest(t *testing.T, raw string) core.Schema {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "example.yaml"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	schema, err := core.Load(dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	return schema
}

func TestSchemaFields(t *testing.T) {
	t.Parallel()
	raw, err := runSchema("fields")
	if err != nil {
		t.Fatal(err)
	}
	var got catalog
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, entry := range got.Types {
		kinds = append(kinds, entry.Type)
		c := loadManifest(t, entry.ExampleYAML)["example"]
		if c.Fields["value"].Type != entry.Type || entry.Constraints == "" || len(entry.Options) == 0 {
			t.Fatalf("inconsistent catalog entry: %+v", entry)
		}
		for _, opt := range entry.Options {
			if got.Options[opt] == "" {
				t.Errorf("undefined %s option %s", entry.Type, opt)
			}
		}
		if err := c.Validate(core.Data{"value": entry.ExampleValue}); err != nil {
			t.Errorf("%s example value: %v", entry.Type, err)
		}
	}
	slices.Sort(kinds)
	if !slices.Equal(kinds, []string{"boolean", "date", "integer", "json", "markdown", "repeater", "string", "strings"}) {
		t.Fatalf("unexpected catalog types: %v", kinds)
	}
	limit := int(got.Constraints["maxRepeaterItems"].(float64))
	depth := int(got.Constraints["maxRepeaterDepth"].(float64))
	specs := []string{"new", "posts"}
	for i := range depth {
		specs = append(specs, "--field", strings.Repeat("rows.", i)+"rows:repeater")
	}
	raw, err = runSchema(append(specs, "--field", strings.Repeat("rows.", depth)+"title:string")...)
	if err != nil {
		t.Fatal(err)
	}
	c := loadManifest(t, raw)["posts"]
	rows := make([]core.Data, limit+1)
	for i := range rows {
		rows[i] = core.Data{}
	}
	if c.Fields["rows"].Max != int(got.Constraints["defaultRepeaterItems"].(float64)) || c.Validate(core.Data{"rows": rows[:limit]}) != nil || c.Validate(core.Data{"rows": rows}) == nil {
		t.Fatal("repeater length limit disagrees with core")
	}
	specs = append(specs, "--field", strings.Repeat("rows.", depth)+"rows:repeater", "--field", strings.Repeat("rows.", depth+1)+"title:string")
	if out, err := runSchema(specs...); err == nil || out != "" {
		t.Fatal("repeater depth limit disagrees with core")
	}
}

func TestSchemaNew(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("APP_SCHEMA_DIR", dir)
	if err := os.WriteFile("posts.yaml", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := runSchema("new", "posts", "--field", "title:string:required", "--field", "blocks:repeater", "--field", "blocks.title:string:required", "--field", "blocks.content:markdown")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile("posts.yaml"); err != nil || string(b) != "original" {
		t.Fatal("existing file changed")
	}
	c := loadManifest(t, raw)["posts"]
	if c.Fields["blocks"].Fields["content"].Type != "markdown" {
		t.Fatal(raw)
	}
	if err := c.Validate(core.Data{"title": "Page", "blocks": []any{core.Data{"title": "Block", "content": "**Hello**"}}}); err != nil {
		t.Fatal(err)
	}
	for _, data := range []core.Data{{}, {"title": "Page", "blocks": []any{core.Data{}}}} {
		if c.Validate(data) == nil {
			t.Errorf("accepted %v", data)
		}
	}
	reordered, err := runSchema("new", "posts", "--field", "blocks.title:string:required", "--field", "title:string:required", "--field", "blocks.content:markdown", "--field", "blocks:repeater")
	if err != nil || reordered != raw {
		t.Errorf("flag order changed result: %v\n%s", err, reordered)
	}
}

func TestLocalizedSingleton(t *testing.T) {
	t.Parallel()
	raw, err := runSchema("new", "home", "--singleton", "--field", "title:string:required:localized", "--field", "blocks:repeater:localized", "--field", "blocks.body:markdown", "--field", "rank:integer")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, content := range map[string]string{"home.yaml": raw, "i18n.yaml": "i18n: {default: ru, locales: [ru,en], fallback: false}"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runSchema("admin", "--dir", dir)
	var b blueprint
	if err != nil || json.Unmarshal([]byte(out), &b) != nil {
		t.Fatal(out, err)
	}
	r := b.Collections["home"]
	if !r.Singleton || r.I18n == nil || r.I18n.Default != "ru" || !r.Fields["title"].Required || !r.Fields["title"].Localized || b.Operations["createTranslation"] == "" || b.Operations["translationDiff"] != "GET /manage/{collection}/{id}/diff?locale={locale}" || !slices.Equal(r.TranslationForm, []string{"blocks", "title"}) || !strings.Contains(out, `"translationForm": [`) {
		t.Fatal(out)
	}
	out, err = runSchema("fields")
	if err != nil || !strings.Contains(out, "singleton") || !strings.Contains(out, "localized") || !strings.Contains(out, "i18n.yaml") {
		t.Fatal("incomplete catalog")
	}
}

func TestSchemaRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	for _, args := range []string{
		"fields extra",
		"new",
		"new posts",
		"new ../posts --field title:string",
		"new posts --field title",
		"new posts --field title:unknown",
		"new posts --field title:string:typo",
		"new posts --field title:string:required:required",
		"new posts --field title:string:localized:localized",
		"new posts --field rows:repeater --field rows.title:string:localized",
		"new posts --field id:integer",
		"new posts --field title:string --field title:date",
		"new posts --field items:repeater",
		"new posts --field items.title:string",
		"new posts --field items:string --field items.title:string",
		"new posts --field items:repeater --field items.id:string",
		"new posts --field items:repeater --field items.x:string --field items.x:boolean",
	} {
		t.Run(args, func(t *testing.T) {
			t.Parallel()
			if out, err := runSchema(strings.Fields(args)...); err == nil || out != "" {
				t.Fatalf("stdout %q, error %v", out, err)
			}
		})
	}
}
