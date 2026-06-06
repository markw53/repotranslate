package toml

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Anchored equivalents of tomli._re. Patterns are ASCII-only.
const timeReStr = `([01][0-9]|2[0-3]):([0-5][0-9])(?::([0-5][0-9])(?:\.([0-9]{1,6})[0-9]*)?)?`

var (
	reNumber = regexp.MustCompile(`^(?:` +
		`0(?:` +
		`x[0-9A-Fa-f](?:_?[0-9A-Fa-f])*` +
		`|b[01](?:_?[01])*` +
		`|o[0-7](?:_?[0-7])*` +
		`)` +
		`|[+-]?(?:0|[1-9](?:_?[0-9])*)` +
		`(?P<floatpart>(?:\.[0-9](?:_?[0-9])*)?(?:[eE][+-]?[0-9](?:_?[0-9])*)?)` +
		`)`)
	reLocaltime = regexp.MustCompile(`^` + timeReStr)
	reDatetime  = regexp.MustCompile(`^([0-9]{4})-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])` +
		`(?:[Tt ]` + timeReStr + `(?:([Zz])|([+-])([01][0-9]|2[0-3]):([0-5][0-9]))?)?`)
)

var floatpartIdx = reNumber.SubexpIndex("floatpart")

// matchAt runs an anchored regex at rune position pos. Returns the submatch
// slice and the number of runes consumed (matches are ASCII, so rune len ==
// byte len of the match).
func matchAt(re *regexp.Regexp, runes []rune, pos int) ([]string, int, bool) {
	sub := re.FindStringSubmatch(string(runes[pos:]))
	if sub == nil {
		return nil, 0, false
	}
	return sub, len([]rune(sub[0])), true
}

func matchToNumber(sub []string) (any, error) {
	floatpart := ""
	if floatpartIdx >= 0 && floatpartIdx < len(sub) {
		floatpart = sub[floatpartIdx]
	}
	if floatpart != "" {
		f, err := strconv.ParseFloat(strings.ReplaceAll(sub[0], "_", ""), 64)
		if err != nil {
			return nil, err
		}
		return f, nil
	}
	n := new(big.Int)
	if _, ok := n.SetString(sub[0], 0); !ok {
		return nil, &DecodeError{Msg: "Invalid number"}
	}
	return n, nil
}

func matchToLocaltime(sub []string) LocalTime {
	sec := 0
	if sub[3] != "" {
		sec, _ = strconv.Atoi(sub[3])
	}
	micros := 0
	if sub[4] != "" {
		micros, _ = strconv.Atoi(padRight(sub[4], 6))
	}
	h, _ := strconv.Atoi(sub[1])
	m, _ := strconv.Atoi(sub[2])
	return LocalTime{Hour: h, Minute: m, Second: sec, Micro: micros}
}

// matchToDatetime mirrors _re.match_to_datetime: returns LocalDate,
// LocalDateTime, or OffsetDateTime. Invalid calendar dates yield an error.
func matchToDatetime(sub []string) (any, error) {
	year, _ := strconv.Atoi(sub[1])
	month, _ := strconv.Atoi(sub[2])
	day, _ := strconv.Atoi(sub[3])
	if !validDate(year, month, day) {
		return nil, &DecodeError{Msg: "Invalid date or datetime"}
	}
	date := LocalDate{Year: year, Month: month, Day: day}
	if sub[4] == "" { // no hour -> date only
		return date, nil
	}
	hour, _ := strconv.Atoi(sub[4])
	minute, _ := strconv.Atoi(sub[5])
	sec := 0
	if sub[6] != "" {
		sec, _ = strconv.Atoi(sub[6])
	}
	micros := 0
	if sub[7] != "" {
		micros, _ = strconv.Atoi(padRight(sub[7], 6))
	}
	t := LocalTime{Hour: hour, Minute: minute, Second: sec, Micro: micros}
	zulu := sub[8]
	offSign := sub[9]
	if offSign != "" {
		oh, _ := strconv.Atoi(sub[10])
		om, _ := strconv.Atoi(sub[11])
		off := oh*60 + om
		if offSign == "-" {
			off = -off
		}
		return OffsetDateTime{Date: date, Time: t, OffsetMinutes: off}, nil
	}
	if zulu != "" {
		return OffsetDateTime{Date: date, Time: t, OffsetMinutes: 0}, nil
	}
	return LocalDateTime{Date: date, Time: t}, nil
}

func padRight(s string, n int) string {
	for len(s) < n {
		s += "0"
	}
	return s
}

func validDate(y, m, d int) bool {
	if m < 1 || m > 12 || d < 1 {
		return false
	}
	return d <= daysInMonth(y, m)
}

func daysInMonth(y, m int) int {
	switch m {
	case 1, 3, 5, 7, 8, 10, 12:
		return 31
	case 4, 6, 9, 11:
		return 30
	case 2:
		if (y%4 == 0 && y%100 != 0) || y%400 == 0 {
			return 29
		}
		return 28
	}
	return 0
}
