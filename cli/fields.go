package cli

type fieldInfo struct {
	Type         string   `json:"type"`
	Options      []string `json:"options"`
	Constraints  string   `json:"constraints"`
	ExampleYAML  string   `json:"exampleYaml"`
	ExampleValue any      `json:"exampleValue"`
}

type catalog struct {
	CollectionOptions map[string]string `json:"collectionOptions"`
	Types             []fieldInfo       `json:"types"`
	Options           map[string]string `json:"options"`
	Constraints       map[string]any    `json:"constraints"`
}

func fieldCatalog() catalog {
	field := func(kind, rules, example string, value any, options ...string) fieldInfo {
		return fieldInfo{
			Type:         kind,
			Options:      append([]string{"required", "description", "private", "publicWhen", "localized"}, options...),
			Constraints:  rules,
			ExampleYAML:  "name: example\nfields:\n  value: " + example + "\n",
			ExampleValue: value,
		}
	}
	return catalog{
		CollectionOptions: map[string]string{"singleton": "Set singleton: true (--singleton) to allow at most one record."},
		Types: []fieldInfo{
			field("string", "Text; required rejects blank text. max counts Unicode code points.", "{type: string, required: true, max: 80, unique: true}", "Welcome", "max", "unique"),
			field("markdown", "Markdown text; required rejects blank text. max counts Unicode code points.", "{type: markdown, max: 2000}", "**Welcome**", "max"),
			field("date", "Calendar date in YYYY-MM-DD format.", "{type: date}", "2026-03-19"),
			field("integer", "Whole number; JSON numbers decoded as float64 must have absolute value below 2^53.", "{type: integer}", 42),
			field("boolean", "true or false, not a string.", "{type: boolean}", false),
			field("strings", "Array of strings; max counts items. An empty array satisfies required.", "{type: strings, max: 8}", []string{"news", "events"}, "max"),
			field("json", "Any JSON value; required rejects null.", "{type: json}", map[string]any{"color": "blue"}),
			field("repeater", "Array of objects with declared fields only. required rejects an empty array. Not allowed in search, filters or sort.", `
    type: repeater
    required: true
    max: 10
    fields:
      title: {type: string, required: true}
      content: {type: markdown}`, []any{map[string]any{"title": "Welcome", "content": "**Hello**"}}, "fields", "max"),
		},
		Options: map[string]string{
			"required":    "Reject missing and null values; optional fields accept both.",
			"localized":   "Top-level only, including entire repeaters. Use :localized and add i18n.yaml in the schema directory: " + exampleI18n,
			"description": "Text describing the field.",
			"private":     "Top-level only. Excluded from public data, search, filters and sort.",
			"publicWhen":  "Top-level non-private field only. Name a public, unconditional boolean flag. Cannot be filtered or sorted.",
			"unique":      "Top-level string only.",
			"max":         "Non-negative integer. Zero or omitted means unlimited except for repeaters. Ignored for date, integer, boolean and json.",
			"fields":      "Required non-empty field map for repeater only. Each row is validated recursively.",
		},
		Constraints: map[string]any{
			"identifier":           "^[a-z][a-z0-9_]{0,62}$",
			"reservedFields":       []string{"id", "published", "revision"},
			"maxRecordJSONBytes":   1 << 20,
			"maxRepeaterDepth":     3,
			"maxRepeaterItems":     100,
			"defaultRepeaterItems": 100,
		},
	}
}
