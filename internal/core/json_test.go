package core

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestJSONNumberValidation(t *testing.T) {
	t.Parallel()
	c := Collection{Fields: map[string]Field{"rows": {Type: "repeater", Fields: map[string]Field{"meta": {Type: "json"}}}}}
	validate := func(v any) error { return c.Validate(Data{"rows": []Data{{"meta": v}}}) }
	for _, v := range []any{
		int64(1<<53 + 1), -float64(1 << 53), []uint64{1 << 53},
		map[string][]int64{"n": {-1<<53 - 1}}, json.Number("1.0000000000000001"),
		json.RawMessage(`[{"n":9.007199254740993e15}]`), json.Number("1e-500"),
		json.Number("1e500"), json.Number("9007199254740990.9"),
	} {
		if err := validate(v); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %v: %v", v, err)
		}
	}
	for _, v := range []any{int64(1<<53 - 1), -float64(1<<53 - 1), "9007199254740993", json.RawMessage(`[0.1,1.000,1e-8,1.0E+03,-0.000,-0.02500,5e-324]`)} {
		if err := validate(v); err != nil {
			t.Errorf("rejected %v: %v", v, err)
		}
	}
}
