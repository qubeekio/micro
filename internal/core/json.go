package core

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
)

// DecodeJSON preserves the existing float64 representation for tools and filters,
// but checks the original literals before they can be rounded by Unmarshal.
func DecodeJSON(raw []byte, dst any) error {
	if err := validateJSONNumbers(raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

// Check the wire form so the same rules cover typed slices, structs, RawMessage
// and custom JSON marshalers supplied by Go callers, at any nesting depth.
func validateJSONNumbers(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrInvalid
		}
		if n, ok := tok.(json.Number); ok && !safeJSONNumber(n) {
			return ErrInvalid
		}
	}
}

func safeJSONNumber(n json.Number) bool {
	f, err := n.Float64()
	if err != nil || math.Abs(f) >= 1<<53 {
		return false
	}
	// Compare decimal values, not spelling (e.g. 0.1, 0.10 and 1e-1).
	// Avoid constructing big integers or powers of ten from untrusted exponents.
	roundTrip := strconv.FormatFloat(f, 'g', -1, 64)
	if n.String() == roundTrip {
		return true
	}
	digits, exp := decimalParts(n.String())
	want, power := decimalParts(roundTrip)
	return digits == want && exp == power
}

// decimalParts returns the significant digits and their power of ten for a
// valid number. The sign cannot change when converting to float64.
func decimalParts(s string) (string, int) {
	var exp int
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exp, _ = strconv.Atoi(s[i+1:])
		s = s[:i]
	}
	whole, frac, _ := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	digits := strings.TrimLeft(whole+frac, "0")
	if digits == "" {
		return "", 0
	}
	significant := strings.TrimRight(digits, "0")
	return significant, exp - len(frac) + len(digits) - len(significant)
}
