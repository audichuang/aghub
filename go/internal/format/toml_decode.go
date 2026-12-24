package format

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Decoding of one key or scalar token, as toml_parser's decoder does it. base
// is the token's offset in the document.

func decodeTOMLKey(k tomlKeySpan, raw string) string {
	switch k.kind {
	case tkLiteral:
		return decodeTOMLLiteral(raw, k.start)
	case tkBasic:
		return decodeTOMLBasic(raw, k.start)
	case tkMlLiteral:
		failTOML("keys cannot be multi-line literal strings, expected basic string, literal string", k.start, k.end)
	case tkMlBasic:
		failTOML("keys cannot be multi-line basic strings, expected basic string, literal string", k.start, k.end)
	}
	const expected = ", expected letters, numbers, `-`, `_`"
	if raw == "" {
		failTOML("unquoted keys cannot be empty"+expected, k.start, k.start)
	}
	bad := func(c byte) bool { return !bareKey(rune(c)) }
	for i := 0; i < len(raw); i++ {
		if bad(raw[i]) {
			j := i + 1
			for j < len(raw) && bad(raw[j]) {
				j++
			}
			failTOML("invalid unquoted key"+expected, k.start+i, k.start+j)
		}
	}
	return raw
}

func decodeTOMLScalar(kind tomlKind, raw string, base int) any {
	switch kind {
	case tkLiteral:
		return decodeTOMLLiteral(raw, base)
	case tkBasic:
		return decodeTOMLBasic(raw, base)
	case tkMlLiteral:
		return decodeTOMLMlLiteral(raw, base)
	case tkMlBasic:
		return decodeTOMLMlBasic(raw, base)
	}
	d := tomlScalar{raw, base}
	if raw == "" || !isDigit(raw[0]) && strings.Contains(raw, " ") {
		d.unquoted()
	}
	switch c := raw[0]; {
	case c == '+' || c == '-':
		return d.signed()
	case c == '0':
		return d.zero(raw, false)
	case c == '_' || isDigit(c):
		return d.number(raw)
	case c == '.':
		return d.float(raw)
	case c == 't' || c == 'T':
		d.symbol("true", "boolean")
		return true
	case c == 'f' || c == 'F':
		d.symbol("false", "boolean")
		return false
	case c == 'i' || c == 'I':
		d.symbol("inf", "float")
		return tomlFloatText{raw, base, base + len(raw)}
	case c == 'n' || c == 'N':
		d.symbol("nan", "float")
		return tomlFloatText{raw, base, base + len(raw)}
	}
	d.unquoted()
	return nil
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

type tomlScalar struct {
	raw  string
	base int
}

func (d tomlScalar) fail(msg string, start, end int) { failTOML(msg, d.base+start, d.base+end) }

// unquoted rejects a bare word that is no kind of value.
func (d tomlScalar) unquoted() {
	for _, q := range []string{"'''", `"""`, "'", `"`} {
		if strings.HasSuffix(d.raw, q) {
			d.fail("missing opening quote, expected `"+q+"`", 0, 0)
		}
	}
	d.fail("string values must be quoted, expected literal string", 0, len(d.raw))
}

func (d tomlScalar) symbol(want, what string) {
	if d.raw == want {
		return
	}
	if strings.Contains(d.raw, " ") {
		d.unquoted()
	}
	d.fail("invalid "+what+", expected `"+want+"`", 0, len(d.raw))
}

func (d tomlScalar) signed() any {
	i := 1
	if i < len(d.raw) && (d.raw[i] == '+' || d.raw[i] == '-') {
		d.fail("redundant numeric sign, expected nothing", i, i+1)
	}
	value := d.raw[i:]
	if value == "" {
		d.unquoted()
	}
	switch c := value[0]; {
	case c == '0':
		return d.zero(value, true)
	case c == '_' || isDigit(c):
		return d.number(value)
	case c == '.':
		return d.float(d.raw)
	case c == 'i' || c == 'I' || c == 'n' || c == 'N':
		want := "inf"
		if c == 'n' || c == 'N' {
			want = "nan"
		}
		if value != want {
			d.fail("invalid float, expected `"+want+"`", i, len(d.raw))
		}
		return tomlFloatText{d.raw, d.base, d.base + len(d.raw)}
	}
	d.unquoted()
	return nil
}

// zero reads a value starting with "0": a radix integer or a decimal.
func (d tomlScalar) zero(value string, signed bool) any {
	if len(value) == 1 {
		return d.integer(d.raw, 10)
	}
	var radix int
	var name string
	switch value[1] {
	case 'x', 'X':
		radix, name = 16, "hexadecimal"
	case 'o', 'O':
		radix, name = 8, "octal"
	case 'b', 'B':
		radix, name = 2, "binary"
	case 'd', 'D':
		radix, name = 10, "integer"
	default:
		return d.number(value)
	}
	if strings.Contains(value, " ") {
		d.unquoted()
	}
	if signed {
		d.fail("integers with a radix cannot be signed, expected nothing", 0, 1)
	}
	if radix == 10 {
		d.fail("redundant integer number prefix, expected nothing", 0, 2)
	}
	offset := len(d.raw) - len(value)
	if value[1] < 'a' {
		d.fail("radix must be lowercase, expected `0"+strings.ToLower(value[1:2])+"`", offset, offset+2)
	}
	digits := value[2:]
	if digits != "" && (digits[0] == '+' || digits[0] == '-') {
		pos := strings.IndexAny(d.raw, "+-")
		d.fail("unexpected sign, expected nothing", pos, pos+1)
	}
	for i, c := range digits {
		if _, err := strconv.ParseUint(string(c), radix, 8); err != nil && c != '_' {
			d.fail("invalid "+name+" number", offset+2+i, offset+2+i)
		}
	}
	return d.integer(digits, radix)
}

// number reads a date-time, a float or a decimal integer.
func (d tomlScalar) number(value string) any {
	n := 0
	for n < len(value) && isDigit(value[n]) {
		n++
	}
	rest := value[n:]
	switch {
	case rest == "":
		d.leadingZero(value)
		return d.integer(d.raw, 10)
	case rest[0] == '-' || rest[0] == ':':
		return d.datetime()
	case strings.Contains(rest, " "):
		d.unquoted()
	case strings.ContainsAny(rest, ".eE"):
		return d.float(value)
	case rest[0] == '_':
		d.leadingZero(value)
		return d.integer(d.raw, 10)
	}
	d.unquoted()
	return nil
}

func (d tomlScalar) leadingZero(value string) {
	if len(value) > 0 && value[0] == '0' {
		start := len(d.raw) - len(value)
		d.fail("unexpected leading zero, expected nothing", start, start+1)
	}
}

// float validates the digits of value, a suffix of the token, and reads it.
func (d tomlScalar) float(value string) any {
	i := len(d.raw) - len(value)
	digits := func(zeroOK bool, invalid string) {
		start, count := i, 0
		for i < len(d.raw) && (isDigit(d.raw[i]) || d.raw[i] == '_') {
			if d.raw[i] != '_' {
				count++
			}
			i++
		}
		if count == 0 {
			d.fail(invalid+", expected digits", start, start)
		}
		if count > 1 && !zeroOK && d.raw[start] == '0' {
			d.fail("unexpected leading zero, expected nothing", start, start+1)
		}
	}
	has := func(set string) bool {
		if i < len(d.raw) && strings.IndexByte(set, d.raw[i]) >= 0 {
			i++
			return true
		}
		return false
	}
	digits(false, "invalid mantissa")
	if has(".") {
		digits(true, "invalid fraction")
	}
	if has("eE") {
		has("+-")
		digits(true, "invalid exponent")
	}
	if i < len(d.raw) {
		d.fail("invalid float, expected nothing", i, len(d.raw))
	}
	return tomlFloatText{d.separators(d.raw, true), d.base, d.base + len(d.raw)}
}

func (d tomlScalar) integer(stream string, radix int) any {
	return tomlInteger{d.separators(stream, false), radix, d.base, d.base + len(d.raw)}
}

// separators checks that every "_" sits between digits and drops them. stream
// is a suffix of the token.
func (d tomlScalar) separators(stream string, float bool) string {
	digit := func(c byte) bool {
		return isDigit(c) || !float && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')
	}
	start := len(d.raw) - len(stream)
	for i := start; i < len(d.raw); i++ {
		if d.raw[i] == '_' && (i == start || !digit(d.raw[i-1]) || i+1 == len(d.raw) || !digit(d.raw[i+1])) {
			d.fail("`_` may only go between digits, expected nothing", i, i+1)
		}
	}
	return strings.ReplaceAll(stream, "_", "")
}

// quotes strips the delimiters of a string token; lo and hi bound the body.
func quotes(raw string, base int, delim, invalid, expected string) (lo, hi int) {
	msg := invalid + ", expected `" + expected + "`"
	lo, hi = len(delim), len(raw)
	if !strings.HasPrefix(raw, delim) {
		failTOML(msg, base, base)
	}
	if len(delim) == 3 {
		if strings.HasPrefix(raw[lo:], "\n") {
			lo++
		} else if strings.HasPrefix(raw[lo:], "\r\n") {
			lo += 2
		}
	}
	if !strings.HasSuffix(raw[lo:], delim) {
		failTOML(msg, base+len(raw), base+len(raw))
	}
	return lo, hi - len(delim)
}

func visible(c byte) bool { return c == '\t' || c >= 0x20 && c != 0x7f }

func decodeTOMLLiteral(raw string, base int) string {
	lo, hi := quotes(raw, base, "'", "invalid literal string", "'")
	for i := lo; i < hi; i++ {
		if !visible(raw[i]) || raw[i] == '\'' {
			failTOML("invalid literal string, expected non-single-quote visible characters", base+i, base+i)
		}
	}
	return raw[lo:hi]
}

const bareCR = "carriage return must be followed by newline, expected newline"

func decodeTOMLMlLiteral(raw string, base int) string {
	lo, hi := quotes(raw, base, "'''", "invalid multi-line literal string", "'")
	for i := lo; i < hi; i++ {
		switch c := raw[i]; {
		case c == '\n':
		case c == '\r':
			if i+1 >= hi || raw[i+1] != '\n' {
				failTOML(bareCR, base+i+1, base+i+1)
			}
		case !visible(c):
			failTOML("invalid multi-line literal string, expected non-single-quote characters", base+i, base+i)
		}
	}
	return raw[lo:hi]
}

func decodeTOMLBasic(raw string, base int) string {
	lo, hi := quotes(raw, base, `"`, "invalid basic string", `"`)
	plain := func(c byte) bool { return visible(c) && c != '"' && c != '\\' }
	var out strings.Builder
	for i := lo; i < hi; {
		switch c := raw[i]; {
		case c == '\\':
			i = tomlEscapeSequence(&out, raw, base, i+1, hi)
		case plain(c):
			out.WriteByte(c)
			i++
		default:
			j := i + 1
			for j < hi && !plain(raw[j]) && raw[j] != '\\' {
				j++
			}
			failTOML("invalid basic string, expected non-double-quote visible characters, `\\`", base+i, base+j)
		}
	}
	return out.String()
}

func decodeTOMLMlBasic(raw string, base int) string {
	lo, hi := quotes(raw, base, `"""`, "invalid multi-line basic string", `"`)
	plain := func(c byte) bool { return c == '\n' || visible(c) && c != '\\' }
	var out strings.Builder
	for i := lo; i < hi; {
		switch c := raw[i]; {
		case c == '\\':
			if i+1 < hi && strings.IndexByte(" \t\r\n", raw[i+1]) >= 0 {
				i = tomlLineContinuation(raw, base, i+1, hi)
			} else {
				i = tomlEscapeSequence(&out, raw, base, i+1, hi)
			}
		case c == '\r':
			if i+1 >= hi || raw[i+1] != '\n' {
				failTOML(bareCR, base+i+1, base+i+1)
			}
			out.WriteString("\r\n")
			i += 2
		case plain(c):
			out.WriteByte(c)
			i++
		default:
			j := i + 1
			for j < hi && !plain(raw[j]) && raw[j] != '\\' && raw[j] != '\r' {
				j++
			}
			failTOML("invalid multi-line basic string, expected `\\`, characters", base+i, base+j)
		}
	}
	return out.String()
}

// tomlLineContinuation skips what a trailing backslash swallows.
func tomlLineContinuation(raw string, base, i, hi int) int {
	for i < hi && (raw[i] == ' ' || raw[i] == '\t') {
		i++
	}
	switch {
	case i < hi && raw[i] == '\n':
		i++
	case i < hi && raw[i] == '\r':
		i++
		if i >= hi || raw[i] != '\n' {
			failTOML(bareCR, base+i, base+i)
		}
		i++
	default:
		failTOML("invalid multi-line basic string, expected newline", base+i, base+i)
	}
	for {
		start := i
		for i < hi && strings.IndexByte(" \t\n", raw[i]) >= 0 {
			i++
		}
		if i < hi && raw[i] == '\r' {
			if i+1 >= hi || raw[i+1] != '\n' {
				failTOML(bareCR, base+i+1, base+i+1)
			}
			i += 2
		}
		if i == start {
			return i
		}
	}
}

// tomlEscapeSequence decodes the escape whose letter is at i.
func tomlEscapeSequence(out *strings.Builder, raw string, base, i, hi int) int {
	const missing = "missing escaped value, expected `b`, `e`, `f`, `n`, `r`, `\\`, `\"`, `x`, `u`, `U`"
	if i >= hi {
		failTOML(missing, base+i, base+i)
	}
	simple := map[byte]byte{'b': '\b', 'e': 0x1b, 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', '\\': '\\', '"': '"'}
	if c, ok := simple[raw[i]]; ok {
		out.WriteByte(c)
		return i + 1
	}
	digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[raw[i]]
	if digits == 0 {
		failTOML(missing, base+i, base+i)
	}
	start := i + 1
	end := start
	for end < hi && end-start < digits && strings.IndexByte("0123456789abcdefABCDEF", raw[end]) >= 0 {
		end++
	}
	if end-start != digits {
		failTOML("too few unicode value digits, expected unicode hexadecimal value", base+end, base+end)
	}
	n, err := strconv.ParseUint(raw[start:end], 16, 32)
	if err != nil || !utf8.ValidRune(rune(n)) {
		failTOML("invalid value, expected unicode hexadecimal value", base+start, base+start)
	}
	out.WriteRune(rune(n))
	return end
}

// tomlDatetime is a date, time or date-time in the form Rust writes it back.
type tomlDatetime string

func (d tomlScalar) datetime() tomlDatetime {
	s := d.raw
	fail := func(what, expected string) {
		msg := "invalid " + what
		if expected != "" {
			msg += ", expected " + expected
		}
		d.fail(msg, 0, len(d.raw))
	}
	pos := 0
	// next is the following token: a run of digits ('0'), or one character;
	// anything unknown takes the rest.
	next := func() (byte, string) {
		if pos >= len(s) {
			return 0, ""
		}
		start := pos
		c := s[pos]
		switch {
		case isDigit(c):
			for pos < len(s) && isDigit(s[pos]) {
				pos++
			}
			return '0', s[start:pos]
		case strings.IndexByte("-:Tt Zz+.", c) >= 0:
			pos++
		default:
			pos = len(s)
			return '?', s[start:]
		}
		return c, s[start:pos]
	}
	peek := func() byte {
		if pos < len(s) {
			return s[pos]
		}
		return 0
	}
	digits := func(what, name string) string {
		kind, text := next()
		if kind != '0' {
			fail(what, name)
		}
		return text
	}
	punct := func(c byte, what, name string) {
		if kind, _ := next(); kind != c {
			fail(what, name)
		}
	}
	num := func(text string) int {
		n, _ := strconv.Atoi(text)
		return n
	}
	var out strings.Builder
	year := digits("datetime", "year or hour")
	hasDate, hasTime := false, true
	switch kind, _ := next(); kind {
	case '-':
		month := digits("date", "month")
		punct('-', "date", "`-` (MM-DD)")
		day := digits("date", "day")
		if len(year) != 4 {
			fail("date", "a four-digit year (YYYY)")
		}
		if len(month) != 2 {
			fail("date", "a two-digit month (MM)")
		}
		if len(day) != 2 {
			fail("date", "a two-digit day (DD)")
		}
		y, m := num(year), num(month)
		if m < 1 || m > 12 {
			fail("date", "month between 01 and 12")
		}
		days := 31
		switch {
		case m == 2 && y%4 == 0 && (y%100 != 0 || y%400 == 0):
			days = 29
		case m == 2:
			days = 28
		case m == 4 || m == 6 || m == 9 || m == 11:
			days = 30
		}
		if n := num(day); n < 1 || n > days {
			fail("date", fmt.Sprintf("day between 01 and %d", days))
		}
		hasDate = true
		fmt.Fprintf(&out, "%s-%s-%s", year, month, day)
		switch kind, _ := next(); kind {
		case 'T', 't', ' ':
			out.WriteByte('T')
		case 0:
			hasTime = false
		default:
			fail("date-time", "`T` between date and time")
		}
	case ':':
		pos = 0
	default:
		fail("datetime", "`-` (YYYY-MM) or `:` (HH:MM)")
	}
	if hasTime {
		hour := digits("time", "hour")
		punct(':', "time", "`:` (HH:MM)")
		minute := digits("time", "minute")
		second, nanos := "", ""
		if peek() == ':' {
			next()
			second = digits("time", "second")
			if peek() == '.' {
				next()
				nanos = digits("time", "nanosecond")
			}
		}
		if len(hour) != 2 {
			fail("time", "a two-digit hour (HH)")
		}
		if len(minute) != 2 {
			fail("time", "a two-digit minute (MM)")
		}
		if second != "" && len(second) != 2 {
			fail("time", "a two-digit second (SS)")
		}
		if num(hour) > 23 {
			fail("time", "hour between 00 and 23")
		}
		if num(minute) > 59 {
			fail("time", "minute between 00 and 59")
		}
		if num(second) > 60 {
			fail("time", "second between 00 and 60")
		}
		out.WriteString(hour + ":" + minute)
		if second != "" {
			out.WriteString(":" + second)
		}
		if nanos != "" {
			nanos = strings.TrimRight((nanos + "000000000")[:9], "0")
			if nanos == "" {
				nanos = "0"
			}
			out.WriteString("." + nanos)
		}
	}
	if hasDate && hasTime {
		switch kind, _ := next(); kind {
		case 'Z', 'z':
			out.WriteByte('Z')
		case '+', '-':
			hours := digits("offset", "hour")
			punct(':', "offset", "`:` (HH:MM)")
			minutes := digits("offset", "minute")
			if len(hours) != 2 {
				fail("offset", "a two-digit hour (HH)")
			}
			if len(minutes) != 2 {
				fail("offset", "a two-digit minute (MM)")
			}
			if num(hours) > 23 {
				fail("offset", "hours between 00 and 23")
			}
			if num(minutes) > 59 {
				fail("offset", "minutes between 00 and 59")
			}
			if num(hours) == 0 && num(minutes) == 0 {
				kind = '+'
			}
			out.WriteString(string(kind) + hours + ":" + minutes)
		case 0:
		default:
			fail("offset", "`Z`, +OFFSET, -OFFSET")
		}
	}
	if pos < len(s) {
		fail("datetime", "")
	}
	return tomlDatetime(out.String())
}
