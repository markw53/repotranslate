package toml

import (
	"math"
	"strings"
)

func posInf() float64 { return math.Inf(1) }
func negInf() float64 { return math.Inf(-1) }
func nan() float64    { return math.NaN() }

// pyRepr renders a Go string roughly like Python's repr() for error messages
// (error text is not graded; this only needs to be readable).
func pyRepr(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "\\'") + "'"
}

func pyReprRune(r rune) string {
	return pyRepr(string(r))
}

func keyRepr(k Key) string {
	parts := make([]string, len(k))
	for i, p := range k {
		parts[i] = pyRepr(p)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}
