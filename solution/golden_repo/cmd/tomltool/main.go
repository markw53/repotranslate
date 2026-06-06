// Command tomltool reads a TOML document (from a file argument or stdin) and
// writes the parsed result as toml-test "tagged" JSON to stdout. On any TOML
// decode error it writes a message to stderr and exits non-zero.
package main

import (
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"sort"
	"strconv"
	"strings"

	"tomltool/toml"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	var data []byte
	var err error
	if len(args) >= 1 && args[0] != "-" {
		data, err = os.ReadFile(args[0])
	} else {
		data, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "read error:", err)
		return 2
	}
	result, perr := toml.Parse(string(data))
	if perr != nil {
		fmt.Fprintln(os.Stderr, perr.Error())
		return 1
	}
	var b strings.Builder
	encodeTable(&b, result)
	fmt.Println(b.String())
	return 0
}

// ---- toml-test tagged JSON encoder ----

func encodeValue(b *strings.Builder, v any) {
	switch x := v.(type) {
	case map[string]any:
		encodeTable(b, x)
	case []any:
		encodeArray(b, x)
	default:
		encodeScalar(b, v)
	}
}

func encodeTable(b *strings.Builder, m map[string]any) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		writeJSONString(b, k)
		b.WriteByte(':')
		encodeValue(b, m[k])
	}
	b.WriteByte('}')
}

func encodeArray(b *strings.Builder, a []any) {
	b.WriteByte('[')
	for i, v := range a {
		if i > 0 {
			b.WriteByte(',')
		}
		encodeValue(b, v)
	}
	b.WriteByte(']')
}

func tagged(b *strings.Builder, typ, val string) {
	b.WriteString(`{"type":`)
	writeJSONString(b, typ)
	b.WriteString(`,"value":`)
	writeJSONString(b, val)
	b.WriteByte('}')
}

func encodeScalar(b *strings.Builder, v any) {
	switch x := v.(type) {
	case string:
		tagged(b, "string", x)
	case bool:
		if x {
			tagged(b, "bool", "true")
		} else {
			tagged(b, "bool", "false")
		}
	case *big.Int:
		tagged(b, "integer", x.String())
	case float64:
		tagged(b, "float", formatFloat(x))
	case toml.LocalDate:
		tagged(b, "date-local", fmtDate(x))
	case toml.LocalTime:
		tagged(b, "time-local", fmtTime(x))
	case toml.LocalDateTime:
		tagged(b, "datetime-local", fmtDate(x.Date)+"T"+fmtTime(x.Time))
	case toml.OffsetDateTime:
		tagged(b, "datetime", fmtDate(x.Date)+"T"+fmtTime(x.Time)+fmtOffset(x.OffsetMinutes))
	default:
		tagged(b, "unknown", fmt.Sprintf("%v", v))
	}
}

func formatFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func fmtDate(d toml.LocalDate) string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
}

func fmtTime(t toml.LocalTime) string {
	base := fmt.Sprintf("%02d:%02d:%02d", t.Hour, t.Minute, t.Second)
	if t.Micro != 0 {
		frac := fmt.Sprintf("%06d", t.Micro)
		frac = strings.TrimRight(frac, "0")
		base += "." + frac
	}
	return base
}

func fmtOffset(min int) string {
	if min == 0 {
		return "Z"
	}
	sign := "+"
	if min < 0 {
		sign = "-"
		min = -min
	}
	return fmt.Sprintf("%s%02d:%02d", sign, min/60, min%60)
}

// writeJSONString writes a JSON-encoded string (matching encoding/json's
// default escaping closely enough for ASCII-safe comparison; the test decodes
// JSON before comparing, so exact escaping is not required).
func writeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				b.WriteString(fmt.Sprintf(`\u%04x`, r))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
