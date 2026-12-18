package cli

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestAdminBlueprint(t *testing.T) {
	t.Setenv("APP_SCHEMA_DIR", "../examples/collections")
	t.Setenv("APP_TOKEN", "sensitive-credential")
	run := func(args ...string) (string, error) {
		cmd := adminCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
	raw, err := run("articles")
	if err != nil {
		t.Fatal(err)
	}
	var b blueprint
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatal(err)
	}
	r := b.Collections["articles"]
	if len(r.Form) != 4 || !slices.Contains(r.Form, "notes") || slices.Contains(r.Columns, "data.notes") || !strings.Contains(raw, `"heading"`) || strings.Contains(raw, "sensitive-credential") || b.Widgets["repeater"] != "repeatable-group" || b.Operations["patch"] != "PATCH /manage/{collection}/{id}" {
		t.Fatal("wrong admin contract")
	}
	t.Chdir("..")
	t.Setenv("APP_SCHEMA_DIR", "")
	ts, err := run("--format", "ts")
	if err != nil || !strings.HasPrefix(ts, "export const admin = "+strings.TrimSpace(raw)+" as const;") {
		t.Fatal("typescript does not match JSON")
	}
	for _, args := range [][]string{{"unknown"}, {"--format", "invalid"}, {"--dir", t.TempDir()}} {
		if _, err := run(args...); err == nil {
			t.Fatal(args)
		}
	}
}
