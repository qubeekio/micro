package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManifestBoundary(t *testing.T) {
	for _, input := range []string{"unknown: true", "sort: [missing]", "filters: [body]", "search: [secret]", "defaultSort: -missing", "---\nname: duplicate"} {
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			doc := `name: posts
fields:
  body: {type: string, publicWhen: visible}
  visible: {type: boolean}
  secret: {type: string, private: true}
` + input
			if err := os.WriteFile(filepath.Join(dir, "test.yaml"), []byte(doc), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatal("accepted unsafe schema")
			}
		})
	}
}

func TestValidate(t *testing.T) {
	c := Collection{Fields: map[string]Field{"title": {Type: "string", Required: true, Max: 2}, "date": {Type: "date"}, "count": {Type: "integer"}, "tags": {Type: "strings"}}}
	if err := c.Validate(Data{"title": "ёж", "tags": []any{"go"}, "count": 1.0}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []Data{{}, {"title": "   "}, {"title": "abc"}, {"title": "ok", "count": 1.5}, {"title": "ok", "tags": []any{1}}, {"title": "ok", "date": "2025-02-29"}, {"title": "ok", "id": 1}} {
		if c.Validate(v) == nil {
			t.Errorf("accepted %v", v)
		}
	}
}
