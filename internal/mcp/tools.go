package mcp

import (
	"math"
	"slices"

	"github.com/qubeekio/micro/internal/core"
)

type tool struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Input       schema           `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

type toolAnnotations struct {
	ReadOnlyHint bool `json:"readOnlyHint"`
}

type schema struct {
	Type       string              `json:"type"`
	Properties map[string]property `json:"properties"`
	Required   []string            `json:"required,omitempty"`
	Additional bool                `json:"additionalProperties"`
}

type property struct {
	Type   string    `json:"type"`
	Values *property `json:"additionalProperties,omitempty"`
	Enum   []string  `json:"enum,omitempty"`
}

func catalog() []tool {
	str := property{Type: "string"}
	num := property{Type: "integer"}
	data := property{Type: "object"}
	filter := property{Type: "object", Values: &str}
	type fields = map[string]property
	input := func(p fields, required ...string) schema {
		return schema{Type: "object", Properties: p, Required: required}
	}
	record := input(fields{"collection": str, "locale": str, "id": num}, "collection", "id")
	change := input(fields{"collection": str, "locale": str, "id": num, "revision": num}, "collection", "id", "revision")
	report := input(fields{"collection": str, "locale": str, "offset": num, "limit": num}, "collection", "locale")
	media := input(fields{"id": str}, "id")
	return []tool{
		{"site_describe", "Discover site collections.", input(fields{}), nil},
		{"collection_describe", "Inspect fields, filters and sorting options.", input(fields{"collection": str}, "collection"), nil},
		{"content_list", "Search and paginate records in a collection.", input(fields{"collection": str, "locale": str, "q": str, "filter": filter, "sort": str, "limit": num, "offset": num}, "collection"), nil},
		{"content_get", "Read a record and its current revision.", record, nil},
		{"content_history", "List revisions of a record.", record, nil},
		{"content_create", "Create a record using collection fields.", input(fields{"collection": str, "locale": str, "data": data}, "collection", "data"), nil},
		{"content_patch", "Update fields at the current revision. For translations, source_revision optionally checks the original head.", input(fields{"collection": str, "locale": str, "id": num, "revision": num, "source_revision": num, "data": data}, "collection", "id", "revision", "data"), nil},
		{"content_preview", "Get a preview link for the exact revision without publishing it. The link expires in 30 minutes. Share the secret URL only with intended reviewers.", change, &toolAnnotations{ReadOnlyHint: true}},
		{"content_publish", "Publish the current revision.", change, nil},
		{"content_unpublish", "Unpublish a record.", change, nil},
		{"content_delete", "Delete a record at the current revision.", change, nil},
		{"content_restore", "Restore target revision using revision as the current version.", input(fields{"collection": str, "locale": str, "id": num, "revision": num, "target": num}, "collection", "id", "revision", "target"), nil},
		{"locales_list", "List site locales, default locale and fallback policy.", input(fields{}), nil},
		{"translation_status", "List translation states for a non-default locale.", report, nil},
		{"translation_missing", "Find records missing a translation.", report, nil},
		{"translation_outdated", "Find translations behind the source revision.", report, nil},
		{"translation_diff", "Compare a translation with its source.", input(record.Properties, "collection", "locale", "id"), nil},
		{"translation_create", "Create a translation using the original id, source head revision and localized fields.", input(fields{"collection": str, "locale": str, "id": num, "revision": num, "data": data}, "collection", "locale", "id", "revision", "data"), nil},
		{"media_upload", "Upload a JPEG or PNG (up to 10 MiB) using either base64 or a public https url. Pass the private original id to media_render.", input(fields{"base64": str, "url": str}), nil},
		{"media_render", "Render a private version from a media_upload id. Crop with width and height, optionally at x and y. resize sets the square output size in pixels. Output: webp (default) or jpeg. Use the returned version id for media_preview or media_publish.", input(fields{"id": str, "x": num, "y": num, "width": num, "height": num, "resize": num, "format": {Type: "string", Enum: []string{"jpeg", "webp"}}}, "id"), nil},
		{"media_preview", "Preview a version using its media_render id, not the original upload id.", media, nil},
		{"media_publish", "Publish a version using its media_render id, not the original upload id.", media, nil},
	}
}

func (s schema) accepts(args core.Data) bool {
	for _, key := range s.Required {
		if args[key] == nil {
			return false
		}
	}
	for key, value := range args {
		if !s.Properties[key].accepts(value) {
			return false
		}
	}
	return true
}

func (p property) accepts(value any) bool {
	switch v := value.(type) {
	case string:
		return p.Type == "string" && (p.Enum == nil || slices.Contains(p.Enum, v))
	case float64:
		// Avoid silently dispatching a rounded record ID or revision.
		return p.Type == "integer" && math.Trunc(v) == v && math.Abs(v) < 1<<53
	case core.Data:
		if p.Type != "object" {
			return false
		}
		if p.Values != nil {
			for _, item := range v {
				if !p.Values.accepts(item) {
					return false
				}
			}
		}
		return true
	}
	return false
}
