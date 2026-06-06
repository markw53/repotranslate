package toml

import (
	"math/big"
	"strings"
)

// Key is a dotted key path.
type Key = []string

const maxNesting = 1000 // mirrors CPython default recursion limit

// ---- character classes (mirror _parser.py Final sets) ----

func isASCIICtrl(r rune) bool { return (r >= 0 && r <= 31) || r == 127 }

func inTomlWS(r rune) bool          { return r == ' ' || r == '\t' }
func inTomlWSNewline(r rune) bool   { return r == ' ' || r == '\t' || r == '\n' }
func inBareKeyChars(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') || r == '-' || r == '_'
}
func inKeyInitialChars(r rune) bool { return inBareKeyChars(r) || r == '"' || r == '\'' }
func inHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

// illegal for basic single-line strings, literal single-line strings, comments
func illegalBasic(r rune) bool { return isASCIICtrl(r) && r != '\t' }

// illegal for multiline basic/literal strings
func illegalMultiline(r rune) bool { return isASCIICtrl(r) && r != '\t' && r != '\n' }

var basicStrEscape = map[string]rune{
	`\b`:  '\u0008',
	`\t`:  '\u0009',
	`\n`:  '\u000a',
	`\f`:  '\u000c',
	`\r`:  '\u000d',
	`\e`:  '\u001b',
	`\"`:  '\u0022',
	`\\`:  '\u005c',
}

// ---- error helper ----

func newErr(s []rune, pos int, msg string) *DecodeError {
	lineno := 1
	for i := 0; i < pos && i < len(s); i++ {
		if s[i] == '\n' {
			lineno++
		}
	}
	colno := 0 // 0 => "end of document"
	if pos < len(s) {
		if lineno == 1 {
			colno = pos + 1
		} else {
			last := -1
			for i := pos - 1; i >= 0; i-- {
				if s[i] == '\n' {
					last = i
					break
				}
			}
			colno = pos - last
		}
	}
	return &DecodeError{Msg: msg, Pos: pos, Lineno: lineno, Colno: colno}
}

// ---- small string utilities over []rune ----

func at(s []rune, pos int) (rune, bool) {
	if pos < 0 || pos >= len(s) {
		return 0, false
	}
	return s[pos], true
}

func startsWith(s []rune, pos int, sub string) bool {
	sr := []rune(sub)
	if pos+len(sr) > len(s) {
		return false
	}
	for i, r := range sr {
		if s[pos+i] != r {
			return false
		}
	}
	return true
}

func runeIndex(s []rune, sub string, from int) int {
	sr := []rune(sub)
	if len(sr) == 0 {
		return from
	}
	for i := from; i+len(sr) <= len(s); i++ {
		ok := true
		for j := range sr {
			if s[i+j] != sr[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func slice2(s []rune, pos int) string {
	end := pos + 2
	if end > len(s) {
		end = len(s)
	}
	if pos > len(s) {
		pos = len(s)
	}
	return string(s[pos:end])
}

// ---- Flags ----

type flagEntry struct {
	flags     map[int]bool
	recursive map[int]bool
	nested    map[string]*flagEntry
}

func newFlagEntry() *flagEntry {
	return &flagEntry{flags: map[int]bool{}, recursive: map[int]bool{}, nested: map[string]*flagEntry{}}
}

const (
	flagFrozen      = 0
	flagExplicitNest = 1
)

type pendingFlag struct {
	key  Key
	flag int
}

type flags struct {
	root    map[string]*flagEntry
	pending []pendingFlag
}

func newFlags() *flags { return &flags{root: map[string]*flagEntry{}} }

func (f *flags) addPending(key Key, flag int) {
	f.pending = append(f.pending, pendingFlag{append(Key{}, key...), flag})
}

func (f *flags) finalizePending() {
	for _, p := range f.pending {
		f.set(p.key, p.flag, false)
	}
	f.pending = nil
}

func (f *flags) unsetAll(key Key) {
	cont := f.root
	for _, k := range key[:len(key)-1] {
		e, ok := cont[k]
		if !ok {
			return
		}
		cont = e.nested
	}
	delete(cont, key[len(key)-1])
}

func (f *flags) set(key Key, flag int, recursive bool) {
	cont := f.root
	parent, stem := key[:len(key)-1], key[len(key)-1]
	for _, k := range parent {
		if cont[k] == nil {
			cont[k] = newFlagEntry()
		}
		cont = cont[k].nested
	}
	if cont[stem] == nil {
		cont[stem] = newFlagEntry()
	}
	if recursive {
		cont[stem].recursive[flag] = true
	} else {
		cont[stem].flags[flag] = true
	}
}

func (f *flags) is(key Key, flag int) bool {
	if len(key) == 0 {
		return false
	}
	cont := f.root
	for _, k := range key[:len(key)-1] {
		e, ok := cont[k]
		if !ok {
			return false
		}
		if e.recursive[flag] {
			return true
		}
		cont = e.nested
	}
	stem := key[len(key)-1]
	if e, ok := cont[stem]; ok {
		return e.flags[flag] || e.recursive[flag]
	}
	return false
}

// ---- NestedDict ----

type nestedDict struct{ dict map[string]any }

func newNestedDict() *nestedDict { return &nestedDict{dict: map[string]any{}} }

func (nd *nestedDict) getOrCreateNest(key Key, accessLists bool) (map[string]any, error) {
	cont := nd.dict
	for _, k := range key {
		if _, ok := cont[k]; !ok {
			cont[k] = map[string]any{}
		}
		nxt := cont[k]
		if accessLists {
			if lst, ok := nxt.([]any); ok {
				nxt = lst[len(lst)-1]
			}
		}
		m, ok := nxt.(map[string]any)
		if !ok {
			return nil, errKeyError
		}
		cont = m
	}
	return cont, nil
}

func (nd *nestedDict) appendNestToList(key Key) error {
	cont, err := nd.getOrCreateNest(key[:len(key)-1], true)
	if err != nil {
		return err
	}
	last := key[len(key)-1]
	if existing, ok := cont[last]; ok {
		lst, ok := existing.([]any)
		if !ok {
			return errKeyError
		}
		cont[last] = append(lst, map[string]any{})
	} else {
		cont[last] = []any{map[string]any{}}
	}
	return nil
}

type errKeyErrorType struct{}

func (errKeyErrorType) Error() string { return "KeyError" }

var errKeyError = errKeyErrorType{}

// ---- Output ----

type output struct {
	data  *nestedDict
	flags *flags
}

func newOutput() *output { return &output{data: newNestedDict(), flags: newFlags()} }

// ---- skip helpers ----

func skipChars(s []rune, pos int, pred func(rune) bool) int {
	for pos < len(s) && pred(s[pos]) {
		pos++
	}
	return pos
}

func skipUntil(s []rune, pos int, expect string, errorOn func(rune) bool, errorOnEOF bool) (int, error) {
	newPos := runeIndex(s, expect, pos)
	if newPos == -1 {
		newPos = len(s)
		if errorOnEOF {
			return 0, newErr(s, newPos, "Expected "+pyRepr(expect))
		}
	}
	for i := pos; i < newPos; i++ {
		if errorOn(s[i]) {
			p := pos
			for !errorOn(s[p]) {
				p++
			}
			return 0, newErr(s, p, "Found invalid character "+pyReprRune(s[p]))
		}
	}
	return newPos, nil
}

func skipComment(s []rune, pos int) (int, error) {
	if ch, ok := at(s, pos); ok && ch == '#' {
		return skipUntil(s, pos+1, "\n", illegalBasic, false)
	}
	return pos, nil
}

func skipCommentsAndArrayWs(s []rune, pos int) (int, error) {
	for {
		before := pos
		pos = skipChars(s, pos, inTomlWSNewline)
		var err error
		pos, err = skipComment(s, pos)
		if err != nil {
			return 0, err
		}
		if pos == before {
			return pos, nil
		}
	}
}

// ---- table / array-of-table rules ----

func createDictRule(s []rune, pos int, out *output) (int, Key, error) {
	pos++ // skip "["
	pos = skipChars(s, pos, inTomlWS)
	pos, key, err := parseKey(s, pos)
	if err != nil {
		return 0, nil, err
	}
	if out.flags.is(key, flagExplicitNest) || out.flags.is(key, flagFrozen) {
		return 0, nil, newErr(s, pos, "Cannot declare "+keyRepr(key)+" twice")
	}
	out.flags.set(key, flagExplicitNest, false)
	if _, err := out.data.getOrCreateNest(key, true); err != nil {
		return 0, nil, newErr(s, pos, "Cannot overwrite a value")
	}
	if !startsWith(s, pos, "]") {
		return 0, nil, newErr(s, pos, "Expected ']' at the end of a table declaration")
	}
	return pos + 1, key, nil
}

func createListRule(s []rune, pos int, out *output) (int, Key, error) {
	pos += 2 // skip "[["
	pos = skipChars(s, pos, inTomlWS)
	pos, key, err := parseKey(s, pos)
	if err != nil {
		return 0, nil, err
	}
	if out.flags.is(key, flagFrozen) {
		return 0, nil, newErr(s, pos, "Cannot mutate immutable namespace "+keyRepr(key))
	}
	out.flags.unsetAll(key)
	out.flags.set(key, flagExplicitNest, false)
	if err := out.data.appendNestToList(key); err != nil {
		return 0, nil, newErr(s, pos, "Cannot overwrite a value")
	}
	if !startsWith(s, pos, "]]") {
		return 0, nil, newErr(s, pos, "Expected ']]' at the end of an array declaration")
	}
	return pos + 2, key, nil
}

func keyValueRule(s []rune, pos int, out *output, header Key) (int, error) {
	pos, key, value, err := parseKeyValuePair(s, pos, 0)
	if err != nil {
		return 0, err
	}
	keyParent, keyStem := key[:len(key)-1], key[len(key)-1]
	absKeyParent := append(append(Key{}, header...), keyParent...)

	for i := 1; i < len(key); i++ {
		contKey := append(append(Key{}, header...), key[:i]...)
		if out.flags.is(contKey, flagExplicitNest) {
			return 0, newErr(s, pos, "Cannot redefine namespace "+keyRepr(contKey))
		}
		out.flags.addPending(contKey, flagExplicitNest)
	}

	if out.flags.is(absKeyParent, flagFrozen) {
		return 0, newErr(s, pos, "Cannot mutate immutable namespace "+keyRepr(absKeyParent))
	}

	nest, err := out.data.getOrCreateNest(absKeyParent, true)
	if err != nil {
		return 0, newErr(s, pos, "Cannot overwrite a value")
	}
	if _, ok := nest[keyStem]; ok {
		return 0, newErr(s, pos, "Cannot overwrite a value")
	}
	if isContainer(value) {
		full := append(append(Key{}, header...), key...)
		out.flags.set(full, flagFrozen, true)
	}
	nest[keyStem] = value
	return pos, nil
}

func isContainer(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

// ---- key / value parsing ----

func parseKeyValuePair(s []rune, pos int, nestLvl int) (int, Key, any, error) {
	pos, key, err := parseKey(s, pos)
	if err != nil {
		return 0, nil, nil, err
	}
	ch, _ := at(s, pos)
	if ch != '=' {
		return 0, nil, nil, newErr(s, pos, "Expected '=' after a key in a key/value pair")
	}
	pos++
	pos = skipChars(s, pos, inTomlWS)
	pos, value, err := parseValue(s, pos, nestLvl)
	if err != nil {
		return 0, nil, nil, err
	}
	return pos, key, value, nil
}

func parseKey(s []rune, pos int) (int, Key, error) {
	pos, part, err := parseKeyPart(s, pos)
	if err != nil {
		return 0, nil, err
	}
	key := Key{part}
	pos = skipChars(s, pos, inTomlWS)
	for {
		ch, ok := at(s, pos)
		if !ok || ch != '.' {
			return pos, key, nil
		}
		pos++
		pos = skipChars(s, pos, inTomlWS)
		pos, part, err = parseKeyPart(s, pos)
		if err != nil {
			return 0, nil, err
		}
		key = append(key, part)
		pos = skipChars(s, pos, inTomlWS)
	}
}

func parseKeyPart(s []rune, pos int) (int, string, error) {
	ch, ok := at(s, pos)
	if ok && inBareKeyChars(ch) {
		start := pos
		pos = skipChars(s, pos, inBareKeyChars)
		return pos, string(s[start:pos]), nil
	}
	if ch == '\'' {
		return parseLiteralStr(s, pos)
	}
	if ch == '"' {
		return parseOneLineBasicStr(s, pos)
	}
	return 0, "", newErr(s, pos, "Invalid initial character for a key part")
}

func parseOneLineBasicStr(s []rune, pos int) (int, string, error) {
	pos++
	return parseBasicStr(s, pos, false)
}

func parseArray(s []rune, pos int, nestLvl int) (int, []any, error) {
	pos++
	array := []any{}
	var err error
	pos, err = skipCommentsAndArrayWs(s, pos)
	if err != nil {
		return 0, nil, err
	}
	if startsWith(s, pos, "]") {
		return pos + 1, array, nil
	}
	for {
		var val any
		pos, val, err = parseValue(s, pos, nestLvl)
		if err != nil {
			return 0, nil, err
		}
		array = append(array, val)
		pos, err = skipCommentsAndArrayWs(s, pos)
		if err != nil {
			return 0, nil, err
		}
		c := slice2c(s, pos)
		if c == "]" {
			return pos + 1, array, nil
		}
		if c != "," {
			return 0, nil, newErr(s, pos, "Unclosed array")
		}
		pos++
		pos, err = skipCommentsAndArrayWs(s, pos)
		if err != nil {
			return 0, nil, err
		}
		if startsWith(s, pos, "]") {
			return pos + 1, array, nil
		}
	}
}

// slice2c returns the single char at pos as a string ("" at EOF), mirroring
// src[pos : pos+1].
func slice2c(s []rune, pos int) string {
	if pos < 0 || pos >= len(s) {
		return ""
	}
	return string(s[pos])
}

func parseInlineTable(s []rune, pos int, nestLvl int) (int, map[string]any, error) {
	pos++
	nd := newNestedDict()
	fl := newFlags()
	var err error
	pos, err = skipCommentsAndArrayWs(s, pos)
	if err != nil {
		return 0, nil, err
	}
	if startsWith(s, pos, "}") {
		return pos + 1, nd.dict, nil
	}
	for {
		var key Key
		var value any
		pos, key, value, err = parseKeyValuePair(s, pos, nestLvl)
		if err != nil {
			return 0, nil, err
		}
		keyParent, keyStem := key[:len(key)-1], key[len(key)-1]
		if fl.is(key, flagFrozen) {
			return 0, nil, newErr(s, pos, "Cannot mutate immutable namespace "+keyRepr(key))
		}
		nest, err2 := nd.getOrCreateNest(keyParent, false)
		if err2 != nil {
			return 0, nil, newErr(s, pos, "Cannot overwrite a value")
		}
		if _, ok := nest[keyStem]; ok {
			return 0, nil, newErr(s, pos, "Duplicate inline table key "+pyRepr(keyStem))
		}
		nest[keyStem] = value
		pos, err = skipCommentsAndArrayWs(s, pos)
		if err != nil {
			return 0, nil, err
		}
		c := slice2c(s, pos)
		if c == "}" {
			return pos + 1, nd.dict, nil
		}
		if c != "," {
			return 0, nil, newErr(s, pos, "Unclosed inline table")
		}
		pos++
		pos, err = skipCommentsAndArrayWs(s, pos)
		if err != nil {
			return 0, nil, err
		}
		if startsWith(s, pos, "}") {
			return pos + 1, nd.dict, nil
		}
		if isContainer(value) {
			fl.set(key, flagFrozen, true)
		}
	}
}

// ---- string parsing ----

func parseBasicStrEscape(s []rune, pos int, multiline bool) (int, string, error) {
	escapeID := slice2(s, pos)
	pos += 2
	if multiline && (escapeID == "\\ " || escapeID == "\\\t" || escapeID == "\\\n") {
		if escapeID != "\\\n" {
			pos = skipChars(s, pos, inTomlWS)
			ch, ok := at(s, pos)
			if !ok {
				return pos, "", nil
			}
			if ch != '\n' {
				return 0, "", newErr(s, pos, "Unescaped '\\' in a string")
			}
			pos++
		}
		pos = skipChars(s, pos, inTomlWSNewline)
		return pos, "", nil
	}
	if escapeID == "\\x" {
		return parseHexChar(s, pos, 2)
	}
	if escapeID == "\\u" {
		return parseHexChar(s, pos, 4)
	}
	if escapeID == "\\U" {
		return parseHexChar(s, pos, 8)
	}
	if r, ok := basicStrEscape[escapeID]; ok {
		return pos, string(r), nil
	}
	return 0, "", newErr(s, pos, "Unescaped '\\' in a string")
}

func parseHexChar(s []rune, pos int, hexLen int) (int, string, error) {
	end := pos + hexLen
	if end > len(s) {
		end = len(s)
	}
	hexStr := s[pos:end]
	if len(hexStr) != hexLen {
		return 0, "", newErr(s, pos, "Invalid hex value")
	}
	for _, r := range hexStr {
		if !inHexDigit(r) {
			return 0, "", newErr(s, pos, "Invalid hex value")
		}
	}
	pos += hexLen
	n := new(big.Int)
	n.SetString(string(hexStr), 16)
	cp := int(n.Int64())
	if !isUnicodeScalarValue(cp) {
		return 0, "", newErr(s, pos, "Escaped character is not a Unicode scalar value")
	}
	return pos, string(rune(cp)), nil
}

func parseLiteralStr(s []rune, pos int) (int, string, error) {
	pos++ // skip starting apostrophe
	start := pos
	end, err := skipUntil(s, pos, "'", illegalBasic, true)
	if err != nil {
		return 0, "", err
	}
	return end + 1, string(s[start:end]), nil
}

func parseMultilineStr(s []rune, pos int, literal bool) (int, string, error) {
	pos += 3
	if startsWith(s, pos, "\n") {
		pos++
	}
	var result string
	var delim string
	if literal {
		delim = "'"
		endPos, err := skipUntil(s, pos, "'''", illegalMultiline, true)
		if err != nil {
			return 0, "", err
		}
		result = string(s[pos:endPos])
		pos = endPos + 3
	} else {
		delim = "\""
		var err error
		pos, result, err = parseBasicStr(s, pos, true)
		if err != nil {
			return 0, "", err
		}
	}
	if !startsWith(s, pos, delim) {
		return pos, result, nil
	}
	pos++
	if !startsWith(s, pos, delim) {
		return pos, result + delim, nil
	}
	pos++
	return pos, result + delim + delim, nil
}

func parseBasicStr(s []rune, pos int, multiline bool) (int, string, error) {
	errorOn := illegalBasic
	if multiline {
		errorOn = illegalMultiline
	}
	var result strings.Builder
	start := pos
	for {
		ch, ok := at(s, pos)
		if !ok {
			return 0, "", newErr(s, pos, "Unterminated string")
		}
		if ch == '"' {
			if !multiline {
				return pos + 1, result.String() + string(s[start:pos]), nil
			}
			if startsWith(s, pos, `"""`) {
				return pos + 3, result.String() + string(s[start:pos]), nil
			}
			pos++
			continue
		}
		if ch == '\\' {
			result.WriteString(string(s[start:pos]))
			var parsed string
			var err error
			pos, parsed, err = parseBasicStrEscape(s, pos, multiline)
			if err != nil {
				return 0, "", err
			}
			result.WriteString(parsed)
			start = pos
			continue
		}
		if errorOn(ch) {
			return 0, "", newErr(s, pos, "Illegal character "+pyReprRune(ch))
		}
		pos++
	}
}

// ---- value dispatch ----

func parseValue(s []rune, pos int, nestLvl int) (int, any, error) {
	if nestLvl > maxNesting {
		return 0, nil, newErr(s, pos, "TOML inline arrays/tables nested too deeply")
	}
	ch, _ := at(s, pos)

	if ch == '"' {
		if startsWith(s, pos, `"""`) {
			return parseMultilineStr(s, pos, false)
		}
		return parseOneLineBasicStr(s, pos)
	}
	if ch == '\'' {
		if startsWith(s, pos, "'''") {
			return parseMultilineStr(s, pos, true)
		}
		return parseLiteralStr(s, pos)
	}
	if ch == 't' && startsWith(s, pos, "true") {
		return pos + 4, true, nil
	}
	if ch == 'f' && startsWith(s, pos, "false") {
		return pos + 5, false, nil
	}
	if ch == '[' {
		return parseArray(s, pos, nestLvl+1)
	}
	if ch == '{' {
		return parseInlineTable(s, pos, nestLvl+1)
	}

	if sub, n, ok := matchAt(reDatetime, s, pos); ok {
		dt, err := matchToDatetime(sub)
		if err != nil {
			return 0, nil, newErr(s, pos, "Invalid date or datetime")
		}
		return pos + n, dt, nil
	}
	if sub, n, ok := matchAt(reLocaltime, s, pos); ok {
		return pos + n, matchToLocaltime(sub), nil
	}
	if sub, n, ok := matchAt(reNumber, s, pos); ok {
		val, err := matchToNumber(sub)
		if err != nil {
			return 0, nil, newErr(s, pos, "Invalid number")
		}
		return pos + n, val, nil
	}

	first3 := sliceN(s, pos, 3)
	if first3 == "inf" || first3 == "nan" {
		return pos + 3, parseSpecialFloat(first3), nil
	}
	first4 := sliceN(s, pos, 4)
	switch first4 {
	case "-inf", "+inf", "-nan", "+nan":
		return pos + 4, parseSpecialFloat(first4), nil
	}
	return 0, nil, newErr(s, pos, "Invalid value")
}

func sliceN(s []rune, pos, n int) string {
	end := pos + n
	if end > len(s) {
		end = len(s)
	}
	if pos > len(s) {
		pos = len(s)
	}
	return string(s[pos:end])
}

func parseSpecialFloat(tok string) float64 {
	neg := strings.HasPrefix(tok, "-")
	body := strings.TrimLeft(tok, "+-")
	if body == "inf" {
		if neg {
			return negInf()
		}
		return posInf()
	}
	return nan()
}

func isUnicodeScalarValue(cp int) bool {
	return (cp >= 0 && cp <= 55295) || (cp >= 57344 && cp <= 1114111)
}

// ---- public entry ----

// Parse parses a TOML document and returns the root table.
func Parse(input string) (map[string]any, error) {
	s := []rune(strings.ReplaceAll(input, "\r\n", "\n"))
	pos := 0
	out := newOutput()
	var header Key

	for {
		pos = skipChars(s, pos, inTomlWS)
		ch, ok := at(s, pos)
		if !ok {
			break
		}
		if ch == '\n' {
			pos++
			continue
		}
		if inKeyInitialChars(ch) {
			var err error
			pos, err = keyValueRule(s, pos, out, header)
			if err != nil {
				return nil, err
			}
			pos = skipChars(s, pos, inTomlWS)
		} else if ch == '[' {
			var second rune
			if c, ok := at(s, pos+1); ok {
				second = c
			}
			out.flags.finalizePending()
			var err error
			if second == '[' {
				pos, header, err = createListRule(s, pos, out)
			} else {
				pos, header, err = createDictRule(s, pos, out)
			}
			if err != nil {
				return nil, err
			}
			pos = skipChars(s, pos, inTomlWS)
		} else if ch != '#' {
			return nil, newErr(s, pos, "Invalid statement")
		}

		var err error
		pos, err = skipComment(s, pos)
		if err != nil {
			return nil, err
		}
		ch, ok = at(s, pos)
		if !ok {
			break
		}
		if ch != '\n' {
			return nil, newErr(s, pos, "Expected newline or end of document after a statement")
		}
		pos++
	}
	return out.data.dict, nil
}
