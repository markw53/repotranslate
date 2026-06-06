// Package toml is a stdlib-only Go port of the tomli TOML parser (TOML v1.0.0).
// Parse returns a tree of Go values: map[string]any (tables), []any (arrays),
// string, *big.Int (integers), float64, bool, and the date/time types below.
package toml

import "fmt"

// LocalDate is a TOML local date (no time, no offset).
type LocalDate struct{ Year, Month, Day int }

// LocalTime is a TOML local time. Micro is microseconds (0..999999).
type LocalTime struct{ Hour, Minute, Second, Micro int }

// LocalDateTime is a TOML date-time without offset.
type LocalDateTime struct {
	Date LocalDate
	Time LocalTime
}

// OffsetDateTime is a TOML date-time with an offset. OffsetMinutes is the
// signed offset from UTC in minutes (0 renders canonically as "Z").
type OffsetDateTime struct {
	Date          LocalDate
	Time          LocalTime
	OffsetMinutes int
}

// DecodeError is returned for any input that is not valid TOML.
type DecodeError struct {
	Msg    string
	Pos    int
	Lineno int
	Colno  int
}

func (e *DecodeError) Error() string {
	coord := "end of document"
	if e.Colno > 0 {
		coord = fmt.Sprintf("line %d, column %d", e.Lineno, e.Colno)
	}
	return fmt.Sprintf("%s (at %s)", e.Msg, coord)
}
