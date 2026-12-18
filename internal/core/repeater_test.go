package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadBlocks(t *testing.T, spec string) (Collection, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "posts.yaml"), []byte("name: posts\nfields:\n  blocks: "+spec), 0600); err != nil {
		t.Fatal(err)
	}
	schema, err := Load(dir)
	return schema["posts"], err
}

func TestRepeater(t *testing.T) {
	t.Parallel()
	c, err := loadBlocks(t, `{type: repeater, required: true, max: 2, fields: {title: {type: string, required: true, max: 2}, content: {type: markdown}, links: {type: repeater, fields: {url: {type: string, required: true}}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	row := Data{"title": "ёж", "content": "**ok**", "links": []any{Data{"url": "/"}}}
	for _, v := range []any{[]Data{row}, []any{row, Data{"title": "ok"}}} {
		if err := c.Validate(Data{"blocks": v}); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []any{nil, row, "[]", []any{}, []any{nil}, []any{1}, []any{row, row, row}, []any{row, Data{}}, []any{Data{"title": " "}}, []any{Data{"title": "abc"}}, []any{Data{"title": "ok", "content": false}}, []any{Data{"title": "ok", "extra": 1}}, []any{Data{"title": "ok", "links": []any{Data{}}}}, []any{Data{"title": "ok", "content": strings.Repeat("a", 1<<20)}}} {
		if err := c.Validate(Data{"blocks": v}); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted invalid blocks: %T", v)
		}
	}
}

func TestRepeaterLimits(t *testing.T) {
	t.Parallel()
	field := `{type: string}`
	var value any = "ok"
	for range 3 {
		field = `{type: repeater, fields: {child: ` + field + `}}`
		value = []any{Data{"child": value}}
	}
	c, err := loadBlocks(t, field)
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]Data, 100)
	for i := range rows {
		rows[i] = Data{}
	}
	for _, v := range []any{value, rows, []any{}} {
		if err := c.Validate(Data{"blocks": v}); err != nil {
			t.Fatal(err)
		}
	}
	if !errors.Is(c.Validate(Data{"blocks": append(rows, Data{})}), ErrInvalid) {
		t.Fatal("ignored hard limit")
	}
	if _, err := loadBlocks(t, `{type: repeater, fields: {child: `+field+`}}`); err == nil {
		t.Fatal("accepted depth four")
	}
}

func TestInvalidRepeaterSchema(t *testing.T) {
	for _, spec := range []string{
		`{type: repeater}`, `{type: repeater, fields: {}}`, `{type: string, fields: {}}`,
		`{type: repeater, max: 101, fields: {x: {type: string}}}`,
		`{type: repeater, fields: {id: {type: string}}}`,
		`{type: repeater, fields: {x: {type: unknown}}}`,
		`{type: repeater, fields: {x: {type: string, unique: true}}}`,
		`{type: repeater, fields: {x: {type: string, publicWhen: visible}, visible: {type: boolean}}}`,
		`{type: repeater, fields: {x: {type: repeater, fields: {secret: {type: string, private: true}}}}}`,
		"{type: repeater, fields: {x: {type: string}}}\nsort: [blocks]",
	} {
		t.Run(spec, func(t *testing.T) {
			t.Parallel()
			if _, err := loadBlocks(t, spec); err == nil {
				t.Fatal("accepted unsafe schema")
			}
		})
	}
}
