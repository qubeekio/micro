package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const commentsManifest = "name: comments\nfields: {post: {type: relation, collection: posts}}"

func TestLoadWithModules(t *testing.T) {
	t.Parallel()
	dir := manifestDir(t, map[string]string{
		"i18n.yaml":  localesConfig,
		"pages.yaml": "name: pages\nfields: {title: {type: string, localized: true}}",
	})
	s, err := LoadWithModules(dir, []map[string]string{
		{"comments": commentsManifest, "posts": plainCollection},
		{"tags": "name: tags\nfields: {label: {type: string}}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 4 || s["pages"].I18n == nil || !s["pages"].Fields["title"].Localized {
		t.Fatalf("unexpected merged schema: %+v", s)
	}
	for _, name := range []string{"posts", "comments", "tags"} {
		if c := s[name]; c.Name != name || c.I18n != nil {
			t.Errorf("unexpected module collection %s: %+v", name, c)
		}
	}
	if target, many := s["comments"].Fields["post"].Relation(); target != "posts" || many {
		t.Fatalf("unexpected relation: %q, multiple=%t", target, many)
	}
}

func TestModuleOnlySchema(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if _, err := Load(dir); err == nil {
		t.Fatal("Load accepted an empty directory")
	}
	if _, err := LoadWithModules(dir, []map[string]string{nil, {}}); err == nil {
		t.Fatal("accepted an empty schema")
	}
	modules := []map[string]string{{"posts": plainCollection}}
	if _, err := LoadWithModules(filepath.Join(dir, "missing"), modules); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing directory error, got %v", err)
	}
	if s, err := LoadWithModules(dir, modules); err != nil || len(s) != 1 || s["posts"].Name != "posts" {
		t.Fatalf("module-only schema: %+v, %v", s, err)
	}
}

func TestModuleBoundaries(t *testing.T) {
	t.Parallel()
	posts := map[string]string{"posts": plainCollection}
	comments := map[string]string{"comments": commentsManifest}
	for _, tc := range []struct {
		name    string
		file    string
		modules []map[string]string
		want    string
	}{
		{"directory collision", plainCollection, []map[string]string{posts}, "duplicate collection posts"},
		{"module collision", "", []map[string]string{posts, posts}, "duplicate collection posts"},
		{"directory to module", commentsManifest, []map[string]string{posts}, "unknown target posts"},
		{"module to directory", plainCollection, []map[string]string{comments}, "unknown target posts"},
		{"module to module", "", []map[string]string{posts, comments}, "unknown target posts"},
		{"name mismatch", "", []map[string]string{{"other": plainCollection}}, "does not match key"},
		{"unknown key", "", []map[string]string{{"posts": plainCollection + "\nunknown: true"}}, "field unknown"},
		{"extra document", "", []map[string]string{{"posts": plainCollection + "\n---\n" + plainCollection}}, "expected one document"},
		{"unsafe sort", "", []map[string]string{{"posts": plainCollection + "\nsort: [missing]"}}, "unsafe query field"},
		{"localized field", "", []map[string]string{{"posts": "name: posts\nfields: {title: {type: string, localized: true}}"}}, "requires i18n.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"i18n.yaml": localesConfig}
			if tc.file != "" {
				files["site.yaml"] = tc.file
			}
			s, err := LoadWithModules(manifestDir(t, files), tc.modules)
			if s != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected nil schema and %q, got %+v, %v", tc.want, s, err)
			}
		})
	}
}
