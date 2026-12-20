package core

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// Load reads a directory of trusted, deployment-owned collection manifests.
func Load(dir string) (Schema, error) {
	return LoadWithModules(dir, nil)
}

// LoadWithModules combines directory collections and embedded YAML manifests
// keyed by collection name. Each module resolves relations only within its own
// map and does not inherit the directory's locale configuration.
func LoadWithModules(dir string, modules []map[string]string) (Schema, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("schema directory: %w", err)
	}
	var locales *I18n
	for _, entry := range entries {
		if entry.Name() == "i18n.yaml" {
			locales, err = loadI18n(filepath.Join(dir, entry.Name()))
			if err != nil {
				return nil, fmt.Errorf("i18n.yaml: %w", err)
			}
			break
		}
	}
	out := Schema{}
	for _, entry := range entries {
		name := entry.Name()
		if name == "i18n.yaml" || filepath.Ext(name) != ".yaml" {
			continue
		}
		var manifest collectionManifest
		if err := decodeManifest(filepath.Join(dir, name), &manifest); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		c, err := manifest.collection(locales)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if _, ok := out[c.Name]; ok {
			return nil, fmt.Errorf("duplicate collection %s", c.Name)
		}
		if err := c.check(); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[c.Name] = c
	}
	if err := out.checkRelations(); err != nil {
		return nil, err
	}
	for i, manifests := range modules {
		module, err := ParseModule(manifests)
		if err != nil {
			return nil, fmt.Errorf("module %d: %w", i, err)
		}
		for _, name := range slices.Sorted(maps.Keys(module)) {
			if _, ok := out[name]; ok {
				return nil, fmt.Errorf("module %d: duplicate collection %s", i, name)
			}
		}
		maps.Copy(out, module)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("schema: no .yaml collections in %s", dir)
	}
	return out, nil
}

// ParseModule validates a self-contained set of collection manifests.
func ParseModule(manifests map[string]string) (Schema, error) {
	module := Schema{}
	for _, name := range slices.Sorted(maps.Keys(manifests)) {
		c, err := moduleCollection(name, manifests[name])
		if err != nil {
			return nil, fmt.Errorf("collection %q: %w", name, err)
		}
		module[name] = c
	}
	if err := module.checkRelations(); err != nil {
		return nil, err
	}
	return module, nil
}

func moduleCollection(name, text string) (Collection, error) {
	var manifest collectionManifest
	if err := decodeYAML(strings.NewReader(text), &manifest); err != nil {
		return Collection{}, err
	}
	if manifest.Name != name {
		return Collection{}, fmt.Errorf("manifest name %q does not match key", manifest.Name)
	}
	c, err := manifest.collection(nil)
	if err != nil {
		return Collection{}, err
	}
	return c, c.check()
}

func (s Schema) checkRelations() error {
	for name, c := range s {
		for key, f := range c.Fields {
			if target, _ := f.Relation(); target != "" {
				if _, ok := s[target]; !ok {
					return fmt.Errorf("%s.%s: unknown target %s", name, key, target)
				}
			}
		}
	}
	return nil
}

func decodeManifest(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return decodeYAML(f, dst)
}

func decodeYAML(r io.Reader, dst any) error {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("expected one document")
	}
	return nil
}

var localeCode = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$`)

func loadI18n(path string) (*I18n, error) {
	// Keep raw scalar types: YAML can coerce strings to bool and drop nulls in []string.
	var doc struct {
		I18n struct {
			Default  string    `yaml:"default"`
			Locales  []any     `yaml:"locales"`
			Fallback yaml.Node `yaml:"fallback"`
		} `yaml:"i18n"`
	}
	if err := decodeManifest(path, &doc); err != nil {
		return nil, err
	}
	cfg := &I18n{Default: doc.I18n.Default}
	if len(doc.I18n.Locales) == 0 {
		return nil, fmt.Errorf("i18n.locales must not be empty")
	}
	seen := make(map[string]bool)
	for i, raw := range doc.I18n.Locales {
		code, ok := raw.(string)
		if !ok || !localeCode.MatchString(code) {
			return nil, fmt.Errorf("invalid i18n.locales[%d]: %v", i, raw)
		}
		if seen[code] {
			return nil, fmt.Errorf("duplicate locale %q", code)
		}
		seen[code] = true
		cfg.Locales = append(cfg.Locales, code)
	}
	if !seen[cfg.Default] {
		return nil, fmt.Errorf("i18n.default %q must be in locales", cfg.Default)
	}
	if n := doc.I18n.Fallback; n.Kind != 0 {
		if n.ShortTag() != "!!bool" || n.Decode(&cfg.Fallback) != nil {
			return nil, fmt.Errorf("i18n.fallback must be a boolean")
		}
	}
	return cfg, nil
}

func (c Collection) check() error {
	if !identifier.MatchString(c.Name) || len(c.Fields) == 0 {
		return fmt.Errorf("invalid collection %q", c.Name)
	}
	if err := checkFields(c.Fields, 0); err != nil {
		return err
	}
	for name, f := range c.Fields {
		if f.Localized && c.I18n == nil {
			return fmt.Errorf("localized field %s requires i18n.yaml", name)
		}
		if f.PublicWhen != "" {
			flag := c.Fields[f.PublicWhen]
			if f.Private || flag.Type != "boolean" || flag.Private || flag.PublicWhen != "" || slices.Contains(c.Sort, name) || slices.Contains(c.Filters, name) {
				return fmt.Errorf("invalid publicWhen or unsafe query for %s", name)
			}
		}
		if f.Unique && f.Type != "string" {
			return fmt.Errorf("unique requires a string: %s", name)
		}
	}
	for _, keys := range [][]string{c.Search, c.Filters, c.Sort} {
		for _, key := range keys {
			f, ok := c.Fields[key]
			if target, _ := f.Relation(); !ok || f.Private || f.Type == "repeater" || target != "" {
				return fmt.Errorf("unsafe query field %q", key)
			}
		}
	}
	if c.DefaultSort != "" && !slices.Contains(c.Sort, strings.TrimPrefix(c.DefaultSort, "-")) {
		return fmt.Errorf("default sort not allowed")
	}
	return nil
}

const (
	maxRepeaterDepth = 3
	maxRepeaterItems = 100
)

func checkFields(fields map[string]Field, depth int) error {
	for name, f := range fields {
		if !identifier.MatchString(name) || slices.Contains([]string{"id", "published", "revision"}, name) || f.Max < 0 {
			return fmt.Errorf("invalid field %q", name)
		}
		// A repeater is localized as a whole, not by individual row fields.
		if depth > 0 && (f.Private || f.PublicWhen != "" || f.Unique || f.Localized) {
			return fmt.Errorf("private, publicWhen, unique and localized require a top-level field: %s", name)
		}
		switch f.Type {
		case "string", "markdown", "date", "integer", "boolean", "strings", "json":
			if f.Fields != nil {
				return fmt.Errorf("fields requires a repeater: %s", name)
			}
		case "repeater":
			if depth >= maxRepeaterDepth || len(f.Fields) == 0 || f.Max > maxRepeaterItems {
				return fmt.Errorf("invalid repeater %s: fields required, maximum depth %d and length %d", name, maxRepeaterDepth, maxRepeaterItems)
			}
			if err := checkFields(f.Fields, depth+1); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			// Expose the effective limit via the existing collection descriptions.
			if f.Max == 0 {
				f.Max = maxRepeaterItems
				fields[name] = f
			}
		default:
			target, many := f.Relation()
			if target == "" {
				return fmt.Errorf("unknown type %q", f.Type)
			}
			if depth > 0 || f.Fields != nil || f.Max > maxLinks || !many && f.Max != 0 {
				return fmt.Errorf("invalid relation %s", name)
			}
			if many && f.Max == 0 {
				f.Max = maxLinks
				fields[name] = f
			}
		}
	}
	return nil
}

// Validate checks a complete record, after applying any partial update.
func (c Collection) Validate(data Data) error {
	if err := validateFields(c.Fields, data, 0); err != nil {
		return err
	}
	raw, err := json.Marshal(data)
	if err != nil || len(raw) > 1<<20 || validateJSONNumbers(raw) != nil {
		return ErrInvalid
	}
	return nil
}

func validateFields(fields map[string]Field, data Data, depth int) error {
	for k := range data {
		if _, ok := fields[k]; !ok {
			return fmt.Errorf("%w: unknown field %s", ErrInvalid, k)
		}
	}
	for k, f := range fields {
		v := data[k]
		if v == nil && !f.Required {
			continue
		}
		if f.Type == "repeater" {
			if err := f.validateRows(v, depth); err != nil {
				return fmt.Errorf("field %s: %w", k, err)
			}
			continue
		}
		if target, _ := f.Relation(); target != "" {
			if _, err := f.RelationIDs(v); err != nil {
				return fmt.Errorf("%w: field %s", err, k)
			}
			continue
		}
		if v == nil || !f.valid(v) {
			return fmt.Errorf("%w: field %s", ErrInvalid, k)
		}
	}
	return nil
}

func (f Field) validateRows(v any, depth int) error {
	if depth >= maxRepeaterDepth || len(f.Fields) == 0 {
		return ErrInvalid
	}
	var rows []any
	switch a := v.(type) {
	case []any:
		rows = a
	case []Data:
		if len(a) > maxRepeaterItems || a == nil {
			return ErrInvalid
		}
		rows = make([]any, len(a))
		for i := range a {
			rows[i] = a[i]
		}
	default:
		return ErrInvalid
	}
	if rows == nil || (f.Required && len(rows) == 0) || len(rows) > maxRepeaterItems || (f.Max != 0 && len(rows) > f.Max) {
		return ErrInvalid
	}
	for i, item := range rows {
		row, ok := item.(Data)
		if !ok || row == nil {
			return fmt.Errorf("%w: expected object at index %d", ErrInvalid, i)
		}
		if err := validateFields(f.Fields, row, depth+1); err != nil {
			return fmt.Errorf("index %d: %w", i, err)
		}
	}
	return nil
}

func (f Field) valid(v any) bool {
	s, ok := v.(string)
	if ok && !utf8.ValidString(s) {
		return false
	}
	switch f.Type {
	case "string", "markdown":
		return ok && (!f.Required || strings.TrimSpace(s) != "") && (f.Max == 0 || utf8.RuneCountInString(s) <= f.Max)
	case "date":
		_, err := time.Parse(time.DateOnly, s)
		return ok && err == nil
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "integer":
		switch n := v.(type) {
		// Stored JSON decodes to float64. Require the same safe range on write.
		case int:
			return int64(n) > -1<<53 && int64(n) < 1<<53
		case int64:
			return n > -1<<53 && n < 1<<53
		case float64:
			return math.Trunc(n) == n && math.Abs(n) < 1<<53
		}
	case "strings":
		switch a := v.(type) {
		case []string:
			if (f.Required && a == nil) || (f.Max != 0 && len(a) > f.Max) {
				return false
			}
			for _, item := range a {
				if !utf8.ValidString(item) {
					return false
				}
			}
			return true
		case []any:
			if (f.Required && a == nil) || (f.Max != 0 && len(a) > f.Max) {
				return false
			}
			for _, item := range a {
				if str, ok := item.(string); !ok || !utf8.ValidString(str) {
					return false
				}
			}
			return true
		}
	case "json":
		return true
	}
	return false
}
