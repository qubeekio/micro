package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadManifests(t *testing.T, files map[string]string) (Schema, error) {
	t.Helper()
	return Load(manifestDir(t, files))
}

func manifestDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const localesConfig = `i18n: {default: ru, locales: [ru,en], fallback: false}`
const plainCollection = "name: posts\nfields: {title: {type: string}}"

func TestLoadI18n(t *testing.T) {
	t.Parallel()
	s, err := loadManifests(t, map[string]string{
		"i18n.yaml":  localesConfig,
		"posts.yaml": plainCollection,
		"about.yaml": `name: about
singleton: true
fields:
  title: {type: string, localized: true}
  blocks: {type: repeater, localized: true, fields: {body: {type: markdown}}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := s["about"]
	if len(s) != 2 || !c.Singleton || !c.Fields["title"].Localized || !c.Fields["blocks"].Localized || c.Fields["blocks"].Fields["body"].Localized {
		t.Fatalf("unexpected schema: %+v", s)
	}
	for _, collection := range s {
		cfg := collection.I18n
		if cfg == nil || cfg.Default != "ru" || !slices.Equal(cfg.Locales, []string{"ru", "en"}) || cfg.Fallback {
			t.Fatalf("unexpected i18n: %+v", cfg)
		}
	}
}

func TestOptionalI18n(t *testing.T) {
	t.Parallel()
	files := map[string]string{"posts.yaml": plainCollection}
	s, err := loadManifests(t, files)
	if err != nil || s["posts"].I18n != nil {
		t.Fatalf("expected legacy schema without i18n: %v, %v", s, err)
	}
	files["i18n.yaml"] = `i18n: {default: en-US, locales: [ru,en-US], fallback: true}`
	s, err = loadManifests(t, files)
	if err != nil || s["posts"].I18n == nil || !s["posts"].I18n.Fallback {
		t.Fatalf("expected enabled fallback: %v, %v", s, err)
	}
}

func TestInvalidI18n(t *testing.T) {
	for name, doc := range map[string]string{
		"empty":              "",
		"null":               "i18n: null",
		"unknown root":       localesConfig + "\nextra: true",
		"unknown key":        "i18n: {default: ru, locales: [ru], extra: true}",
		"multiple documents": localesConfig + "\n---\n" + localesConfig,
		"duplicate key":      "i18n: {default: ru, default: en, locales: [ru,en]}",
		"missing default":    "i18n: {locales: [ru]}",
		"missing locale":     "i18n: {default: en, locales: [ru]}",
		"empty locales":      "i18n: {default: ru, locales: []}",
		"duplicate locale":   "i18n: {default: ru, locales: [ru,ru]}",
		"invalid locale":     "i18n: {default: ru, locales: [ru, '../en']}",
		"null locale":        "i18n: {default: ru, locales: [ru, null]}",
		"string fallback":    "i18n: {default: ru, locales: [ru], fallback: 'false'}",
		"null fallback":      "i18n: {default: ru, locales: [ru], fallback: null}",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := loadManifests(t, map[string]string{"posts.yaml": plainCollection, "i18n.yaml": doc})
			if err == nil || !strings.Contains(err.Error(), "i18n.yaml") {
				t.Fatalf("expected i18n.yaml error, got %v", err)
			}
		})
	}
}

func TestLocalizedBoundary(t *testing.T) {
	t.Parallel()
	if _, err := loadBlocks(t, `{type: string, localized: true}`); err == nil {
		t.Error("accepted localized field without i18n")
	}
	for _, doc := range []string{
		"name: posts\nfields: {rows: {type: repeater, fields: {title: {type: string, localized: true}}}}",
		plainCollection + "\n" + localesConfig,
	} {
		_, err := loadManifests(t, map[string]string{"posts.yaml": doc, "i18n.yaml": localesConfig})
		if err == nil || !strings.Contains(err.Error(), "posts.yaml") {
			t.Errorf("expected posts.yaml error, got %v", err)
		}
	}
}

func TestLocaleContext(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	ru := WithLocale(ctx, "ru")
	en := WithLocale(ru, "en")
	if Locale(ctx) != "" || Locale(ru) != "ru" || Locale(en) != "en" {
		t.Fatal("locale not isolated by context")
	}
}

func TestRecordLocaleJSON(t *testing.T) {
	t.Parallel()
	for _, r := range []Record{{}, {Locale: "en", AvailableLocales: []string{"ru", "en"}, SourceRevision: 7}} {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{`"locale":`, `"available_locales":`, `"source_revision":`} {
			if strings.Contains(string(b), key) != (r.Locale != "") {
				t.Errorf("unexpected %s in %s", key, b)
			}
		}
	}
}
