package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qubeekio/micro/internal/core"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
)

// SchemaCommand builds the offline collection schema tools.
func SchemaCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "schema", Short: "Inspect and generate collection schemas"}
	cmd.AddCommand(&cobra.Command{
		Use: "fields", Short: "Print field types, constraints and YAML examples as JSON", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(fieldCatalog())
		},
	}, newSchemaCommand(), adminCommand())
	return cmd
}

func newSchemaCommand() *cobra.Command {
	var specs []string
	var singleton bool
	cmd := &cobra.Command{
		Use: "new NAME", Short: "Print a validated collection manifest as YAML without changing any collection files", Args: cobra.ExactArgs(1),
		Example: "  micro schema new posts --field title:string:required --field blocks:repeater --field blocks.title:string:required --field blocks.content:markdown",
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := newManifest(args[0], specs, singleton)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(raw)
			return err
		},
	}
	cmd.Flags().BoolVar(&singleton, "singleton", false, "Allow only one record")
	cmd.Flags().StringArrayVar(&specs, "field", nil, "name:type[:required][:localized] (repeat; use parent.child for repeater fields; localized requires i18n.yaml in the schema directory)")
	return cmd
}

// Omit unset options: even an empty fields map is invalid on a scalar.
type manifestField struct {
	Type      string                    `yaml:"type"`
	Required  bool                      `yaml:"required,omitempty"`
	Localized bool                      `yaml:"localized,omitempty"`
	Fields    map[string]*manifestField `yaml:"fields,omitempty"`
}

const exampleI18n = "i18n: {default: ru, locales: [ru,en], fallback: false}"

func newManifest(name string, specs []string, singleton bool) ([]byte, error) {
	byPath := make(map[string]*manifestField)
	var localized bool
	for _, spec := range specs {
		parts := strings.Split(spec, ":")
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return nil, fmt.Errorf("invalid --field %q: expected name:type[:required][:localized]", spec)
		}
		path := parts[0]
		if byPath[path] != nil {
			return nil, fmt.Errorf("duplicate field %q", path)
		}
		f := &manifestField{Type: parts[1]}
		for _, option := range parts[2:] {
			switch {
			case option == "required" && !f.Required:
				f.Required = true
			case option == "localized" && !f.Localized:
				f.Localized = true
				localized = true
			default:
				return nil, fmt.Errorf("invalid or duplicate field option %q", option)
			}
		}
		byPath[path] = f
	}
	fields := make(map[string]*manifestField)
	// Resolve parents independently of flag order, without inventing missing repeaters.
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		i := strings.LastIndexByte(path, '.')
		if i < 0 {
			fields[path] = byPath[path]
			continue
		}
		parent := byPath[path[:i]]
		if parent == nil {
			return nil, fmt.Errorf("missing parent %q for field %q", path[:i], path)
		}
		if parent.Fields == nil {
			parent.Fields = make(map[string]*manifestField)
		}
		parent.Fields[path[i+1:]] = byPath[path]
	}
	raw, err := yaml.Marshal(struct {
		Name      string                    `yaml:"name"`
		Singleton bool                      `yaml:"singleton,omitempty"`
		Fields    map[string]*manifestField `yaml:"fields"`
	}{name, singleton, fields})
	if err != nil {
		return nil, fmt.Errorf("encode schema: %w", err)
	}
	// Load is the core's strict manifest validator. Never derive a path from NAME.
	dir, err := os.MkdirTemp("", "micro-schema-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "collection.yaml"), raw, 0600); err != nil {
		return nil, err
	}
	// Validate a standalone collection without requiring an existing project.
	if localized {
		if err := os.WriteFile(filepath.Join(dir, "i18n.yaml"), []byte(exampleI18n), 0600); err != nil {
			return nil, err
		}
	}
	if _, err := core.Load(dir); err != nil {
		return nil, err
	}
	return raw, nil
}
