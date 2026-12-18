package core

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"
)

func TestRejectLossyFields(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind  string
		value any
	}{
		{"string", "bad\xff"}, {"markdown", "bad\xfe"},
		{"strings", []string{"ok", "\xff"}}, {"strings", []any{"\xff"}},
		{"strings", []string(nil)}, {"strings", []any(nil)},
		{"integer", int64(1 << 53)}, {"integer", int64(-1<<53) - 1}, {"integer", float64(1 << 53)},
	} {
		c := Collection{Fields: map[string]Field{"value": {Type: tc.kind, Required: true}}}
		if err := c.Validate(Data{"value": tc.value}); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %s %#v: %v", tc.kind, tc.value, err)
		}
	}
	if strconv.IntSize == 64 {
		n := int64(1<<53) + 1
		if (Field{Type: "integer"}).valid(int(n)) {
			t.Error("accepted lossy int")
		}
	}
}

func TestSafeIntegerRoundTrip(t *testing.T) {
	t.Parallel()
	c := Collection{Fields: map[string]Field{"rank": {Type: "integer"}}}
	for _, n := range []int64{1<<53 - 1, -1<<53 + 1} {
		data := Data{"rank": n}
		if err := c.Validate(data); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		var got Data
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["rank"] != float64(n) || c.Validate(got) != nil {
			t.Fatalf("rank %d became %v", n, got)
		}
	}
}
