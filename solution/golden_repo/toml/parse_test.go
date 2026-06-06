package toml

import (
	"math/big"
	"testing"
)

func TestParseBasics(t *testing.T) {
	m, err := Parse("a = 1\nb = \"x\"\nc = [true, false]\n[t]\nk = 3.5")
	if err != nil {
		t.Fatal(err)
	}
	if got := m["a"].(*big.Int).Int64(); got != 1 {
		t.Errorf("a = %d", got)
	}
	if m["b"].(string) != "x" {
		t.Errorf("b = %v", m["b"])
	}
	if tbl, ok := m["t"].(map[string]any); !ok || tbl["k"].(float64) != 3.5 {
		t.Errorf("t.k = %v", m["t"])
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	for _, bad := range []string{"a = ", "a = 01", "a = 1\na = 2", "[a]\n[a]", "x = 1979-02-30"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestParseDatetime(t *testing.T) {
	m, err := Parse("d = 1979-05-27T07:32:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m["d"].(OffsetDateTime); !ok {
		t.Errorf("d type = %T", m["d"])
	}
}
