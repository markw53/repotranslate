# Translate the `tomli` TOML parser from Python to Go

## What's in `/source`

`/source` contains **tomli**, a complete, pure-Python parser for **TOML v1.0.0**
(plus the small set of TOML 1.1-aligned escapes the library accepts). The code
lives under `/source/src/tomli/` and consists of:

- `_parser.py` — the parser: the top-level document loop, table / array-of-table
  rules, key/value parsing, string parsing (basic, literal, multiline, escapes),
  arrays, inline tables, and the value dispatcher.
- `_re.py` — regular expressions and helpers for numbers, local times, and
  datetimes, including conversion of matches into Python date/time objects.
- `_types.py` — small type aliases.
- `__init__.py` — public API (`load`, `loads`, `TOMLDecodeError`).

Read the source as the authoritative specification of behavior.

## Your task

Produce an **idiomatic Go translation of the entire library** in `/target`,
using **only the Go standard library** (no third-party modules; `go.mod` must
have no `require` directives). Port all of the parsing logic — not a subset.

The translation must preserve the library's **observable parsing behavior**:
which documents are accepted, the structure and values they parse to, and which
documents are rejected as invalid.

### Required project layout and entry point

Create your Go project **rooted at `/target`**. Specifically:

- Initialize a Go module at the root of `/target` — i.e. `/target/go.mod` must
  exist (e.g. `cd /target && go mod init tomltool`). The module must be
  stdlib-only: `go.mod` must contain **no `require` directives**.
- Put the command's `main` package at `/target/cmd/tomltool/` so that it builds
  with the exact command below. You may organize the rest of the translated
  library into whatever packages you like under `/target`.

The build command that will be run is:

```
cd /target && go build -o /target/tomltool ./cmd/tomltool
```

This command must succeed and produce the binary at `/target/tomltool`.

### CLI behavior

The resulting `tomltool` binary must:

1. Read a TOML document from the file named in its first argument, or from
   **stdin** when the first argument is `-` (or absent).
2. If the document is **valid** TOML, print its parsed form as **tagged JSON**
   (format below) to stdout and exit **0**.
3. If the document is **invalid** TOML, print a message to stderr and exit with
   a **non-zero** status. (The exact message and the exact byte/line of the
   error are not checked — only that invalid input is rejected.)

### Tagged JSON output format

This is the well-known TOML interchange format used for cross-implementation
testing. Encode the parsed document as JSON where:

- A **table** is a JSON object mapping each key to the encoding of its value.
- An **array** is a JSON array of encoded values.
- Every **scalar** is a JSON object `{"type": <type>, "value": <string>}`:

| TOML type                      | `type`           | `value` (always a JSON string)                            |
|--------------------------------|------------------|-----------------------------------------------------------|
| string                         | `string`         | the string's actual contents                              |
| integer                        | `integer`        | decimal digits, e.g. `"3735928559"` (full precision)      |
| float                          | `float`          | a decimal/exponent rendering; `inf`, `-inf`, `nan` for specials |
| boolean                        | `bool`           | `"true"` or `"false"`                                     |
| offset date-time               | `datetime`       | `YYYY-MM-DDTHH:MM:SS[.ffffff]` + `Z` or `±HH:MM`          |
| local date-time                | `datetime-local` | `YYYY-MM-DDTHH:MM:SS[.ffffff]`                            |
| local date                     | `date-local`     | `YYYY-MM-DD`                                              |
| local time                     | `time-local`     | `HH:MM:SS[.ffffff]`                                       |

Notes:

- Time fractional seconds use up to 6 digits with trailing zeros removed; omit
  the fractional part entirely when it is zero.
- Float `value` is compared **numerically**, so any rendering that round-trips
  to the same IEEE-754 double is accepted (e.g. `1e+06` and `1000000.0` are
  equivalent). Use `inf`/`-inf`/`nan` for non-finite values.
- Integers must be full precision (values can exceed 64 bits).

Example — input:

```toml
title = "x"
n = 0xFF
[t]
when = 1979-05-27T07:32:00Z
```

Output (key order does not matter):

```json
{"n":{"type":"integer","value":"255"},"t":{"when":{"type":"datetime","value":"1979-05-27T07:32:00Z"}},"title":{"type":"string","value":"x"}}
```

## What to translate / what to skip

- **Translate:** all parsing logic in `_parser.py` and `_re.py`, the value and
  error types, and the public parse entry point.
- **Skip:** the Python test suite, packaging metadata, type stubs, benchmarks,
  and any dev tooling. Do not port Python-specific concerns like the
  `parse_float` hook or mypyc-specific recursion notes; the default float
  behavior is sufficient.

## Behavioral details worth preserving

- Integer bases (`0x`, `0o`, `0b`), digit separators (`_`), and full-precision
  integers.
- Float specials (`inf`, `+inf`, `-inf`, `nan`, `+nan`, `-nan`) and underscores.
- String handling: basic vs literal, single vs multiline, escape sequences
  (`\b \t \n \f \r \" \\`, plus `\e`, `\xHH`, `\uXXXX`, `\UXXXXXXXX`), the
  multiline leading-newline trim, and the line-ending backslash that trims
  following whitespace.
- Date/time parsing including offsets, fractional seconds, and rejection of
  impossible calendar dates (e.g. February 30).
- Dotted keys, `[table]` and `[[array of table]]` semantics, inline tables, and
  the immutability/redefinition rules that make certain documents invalid
  (duplicate keys, redefining a table, extending an inline table, etc.).
- TOML accepts a trailing comma in inline tables.
