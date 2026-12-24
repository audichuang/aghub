package settings

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/jsonc"
)

// The oracle reads agents.json with serde_json into a derived struct, which
// differs from encoding/json in what it accepts (case-sensitive keys, a struct
// written as an array, duplicate fields, lone surrogates) and in how it words
// and positions every failure. This is that behaviour for one struct.

type agentFile struct {
	enabled, disabled *[]string
}

type reader struct {
	data []byte
	pos  int
}

// errAt is an error positioned before data[i], as serde_json counts it.
func (r *reader) errAt(i int, msg string) error {
	start := bytes.LastIndexByte(r.data[:i], '\n') + 1
	return fmt.Errorf("%s at line %d column %d", msg, 1+bytes.Count(r.data[:start], []byte("\n")), i-start)
}

// fail points at the last consumed byte, failNext at the one not yet consumed.
func (r *reader) fail(msg string) error     { return r.errAt(r.pos, msg) }
func (r *reader) failNext(msg string) error { return r.errAt(min(len(r.data), r.pos+1), msg) }

// peek skips whitespace and returns the next byte without consuming it.
func (r *reader) peek() (byte, bool) {
	for ; r.pos < len(r.data); r.pos++ {
		switch r.data[r.pos] {
		case ' ', '\n', '\t', '\r':
		default:
			return r.data[r.pos], true
		}
	}
	return 0, false
}

func (r *reader) next() (byte, bool) {
	if r.pos == len(r.data) {
		return 0, false
	}
	r.pos++
	return r.data[r.pos-1], true
}

func parseAgentFile(data []byte) (file agentFile, err error) {
	r := &reader{data: data}
	switch c, ok := r.peek(); {
	case !ok:
		return file, r.failNext("EOF while parsing a value")
	case c == '{':
		err = r.object(&file)
	case c == '[':
		err = r.array(&file)
	default:
		err = r.invalidType("struct AgentSettingsFile")
	}
	if err != nil {
		return file, err
	}
	if _, more := r.peek(); more {
		return file, r.failNext("trailing characters")
	}
	return file, nil
}

// SyntaxError is what serde_json says about data that is not a JSON object or
// array it can read, nil when the syntax is fine. A wrongly shaped document
// gets no message here.
func SyntaxError(data []byte) error {
	r := &reader{data: data}
	c, ok := r.peek()
	if !ok {
		return r.failNext("EOF while parsing a value")
	}
	var err error
	switch c {
	case '{', '[':
		err = r.ignore()
	default:
		// Where a struct is wanted, a bad literal fails inside the literal.
		if err = r.invalidType("struct"); err != nil && strings.HasPrefix(err.Error(), "invalid type") {
			err = nil
		}
	}
	if err != nil {
		return err
	}
	if _, more := r.peek(); more {
		return r.failNext("trailing characters")
	}
	return nil
}

// object reads the struct written as {"enabled": [...], ...}.
func (r *reader) object(file *agentFile) error {
	r.pos++
	seen := map[string]bool{}
	for first := true; ; first = false {
		c, ok := r.peek()
		switch {
		case !ok:
			return r.failNext("EOF while parsing an object")
		case c == '}':
			r.pos++
			return nil
		case !first && c != ',':
			return r.failNext("expected `,` or `}`")
		case !first:
			r.pos++
			switch c, ok = r.peek(); {
			case !ok:
				return r.failNext("EOF while parsing a value")
			case c == '}':
				return r.failNext("trailing comma")
			}
		}
		if c != '"' {
			return r.failNext("key must be a string")
		}
		r.pos++
		key, err := r.str(true)
		if err != nil {
			return err
		}
		field := map[string]**[]string{"enabled": &file.enabled, "disabled": &file.disabled}[key]
		if field != nil && seen[key] {
			// serde_json still tries to close the object before it
			// takes the position.
			if c, _ := r.peek(); c == '}' {
				r.pos++
			}
			return r.fail("duplicate field `" + key + "`")
		}
		seen[key] = true
		switch c, ok = r.peek(); {
		case !ok:
			return r.failNext("EOF while parsing an object")
		case c != ':':
			return r.failNext("expected `:`")
		}
		r.pos++
		if field == nil {
			err = r.ignore()
		} else {
			*field, err = r.optionalStrings()
		}
		if err != nil {
			return err
		}
	}
}

// array reads the struct written positionally, [enabled, disabled].
func (r *reader) array(file *agentFile) error {
	r.pos++
	for i, field := range []**[]string{&file.enabled, &file.disabled} {
		done, err := r.element(i == 0)
		if err != nil {
			return err
		}
		if done {
			break
		}
		if *field, err = r.optionalStrings(); err != nil {
			return err
		}
	}
	switch c, ok := r.peek(); {
	case !ok:
		return r.failNext("EOF while parsing a list")
	case c == ']':
		r.pos++
		return nil
	case c == ',':
		r.pos++
		if c, ok = r.peek(); ok && c == ']' {
			return r.failNext("trailing comma")
		}
	}
	return r.failNext("trailing characters")
}

// element moves to the next list element; done means "]" is next.
func (r *reader) element(first bool) (done bool, err error) {
	c, ok := r.peek()
	switch {
	case !ok:
		return false, r.failNext("EOF while parsing a list")
	case c == ']':
		return true, nil
	case first:
		return false, nil
	case c != ',':
		return false, r.failNext("expected `,` or `]`")
	}
	r.pos++
	switch c, ok = r.peek(); {
	case !ok:
		return false, r.failNext("EOF while parsing a value")
	case c == ']':
		return false, r.failNext("trailing comma")
	}
	return false, nil
}

func (r *reader) optionalStrings() (*[]string, error) {
	c, ok := r.peek()
	switch {
	case !ok:
		return nil, r.failNext("EOF while parsing a value")
	case c == 'n':
		r.pos++
		return nil, r.ident("ull")
	case c != '[':
		return nil, r.invalidType("a sequence")
	}
	r.pos++
	list := []string{}
	for first := true; ; first = false {
		done, err := r.element(first)
		if err != nil {
			return nil, err
		}
		if done {
			r.pos++
			return &list, nil
		}
		if c, ok := r.peek(); !ok {
			return nil, r.failNext("EOF while parsing a value")
		} else if c != '"' {
			return nil, r.invalidType("a string")
		}
		r.pos++
		value, err := r.str(true)
		if err != nil {
			return nil, err
		}
		list = append(list, value)
	}
}

func (r *reader) ident(rest string) error {
	for i := range len(rest) {
		c, ok := r.next()
		if !ok {
			return r.fail("EOF while parsing a value")
		}
		if c != rest[i] {
			return r.fail("expected ident")
		}
	}
	return nil
}

// invalidType reads as much of the unwanted value as serde_json does and
// reports it.
func (r *reader) invalidType(want string) error {
	var got string
	var err error
	switch c := r.data[r.pos]; {
	case c == 'n':
		r.pos++
		got, err = "null", r.ident("ull")
	case c == 't':
		r.pos++
		got, err = "boolean `true`", r.ident("rue")
	case c == 'f':
		r.pos++
		got, err = "boolean `false`", r.ident("alse")
	case c == '"':
		r.pos++
		var s string
		s, err = r.str(true)
		got = "string " + jsonc.Quote(s)
	case c == '-' || c >= '0' && c <= '9':
		got, err = r.number()
	case c == '[':
		got = "sequence"
	case c == '{':
		got = "map"
	default:
		return r.failNext("expected value")
	}
	if err != nil {
		return err
	}
	return r.fail("invalid type: " + got + ", expected " + want)
}

// number consumes a number and describes it.
func (r *reader) number() (string, error) {
	start := r.pos
	if err := r.skipNumber("EOF while parsing a value"); err != nil {
		return "", err
	}
	text := string(r.data[start:r.pos])
	if !strings.ContainsAny(text, ".eE") && text != "-0" {
		if n, err := strconv.ParseUint(text, 10, 64); err == nil {
			return fmt.Sprintf("integer `%d`", n), nil
		}
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return fmt.Sprintf("integer `%d`", n), nil
		}
	}
	// shortcut: serde_json rounds very long numbers less exactly, so the
	// last digits quoted for one can differ.
	f, err := strconv.ParseFloat(text, 64)
	if errors.Is(err, strconv.ErrRange) && math.IsInf(f, 0) {
		return "", r.fail("number out of range")
	}
	format := byte('f')
	if abs := math.Abs(f); abs != 0 && (abs >= 1e16 || abs < 1e-5) {
		format = 'e'
	}
	out := strconv.FormatFloat(f, format, -1, 64)
	if format == 'e' {
		out = strings.NewReplacer("e+0", "e+", "e-0", "e-").Replace(out)
	} else if !strings.Contains(out, ".") {
		out += ".0"
	}
	return "floating point `" + out + "`", nil
}

// skipNumber consumes a number. cutOff words an input that ends inside it,
// which serde_json says differently when it wants the value.
func (r *reader) skipNumber(cutOff string) error {
	invalid := func() string {
		if r.pos == len(r.data) {
			return cutOff
		}
		return "invalid number"
	}
	digit := func() bool {
		return r.pos < len(r.data) && r.data[r.pos] >= '0' && r.data[r.pos] <= '9'
	}
	digits := func() {
		for digit() {
			r.pos++
		}
	}
	if r.data[r.pos] == '-' {
		r.pos++
	}
	switch {
	case !digit():
		msg := invalid()
		r.next()
		return r.fail(msg)
	case r.data[r.pos] == '0':
		r.pos++
		if digit() {
			return r.failNext("invalid number")
		}
	default:
		digits()
	}
	if r.pos < len(r.data) && r.data[r.pos] == '.' {
		r.pos++
		if !digit() {
			return r.failNext(invalid())
		}
		digits()
	}
	if r.pos < len(r.data) && (r.data[r.pos] == 'e' || r.data[r.pos] == 'E') {
		r.pos++
		if r.pos < len(r.data) && (r.data[r.pos] == '+' || r.data[r.pos] == '-') {
			r.pos++
		}
		if !digit() {
			msg := invalid()
			r.next()
			return r.fail(msg)
		}
		digits()
	}
	return nil
}

// ignore skips the value of an unknown key.
func (r *reader) ignore() error {
	c, ok := r.peek()
	if !ok {
		return r.failNext("EOF while parsing a value")
	}
	switch {
	case c == 'n':
		r.pos++
		return r.ident("ull")
	case c == 't':
		r.pos++
		return r.ident("rue")
	case c == 'f':
		r.pos++
		return r.ident("alse")
	case c == '-' || c >= '0' && c <= '9':
		return r.skipNumber("invalid number")
	case c == '"':
		r.pos++
		_, err := r.str(false)
		return err
	case c != '[' && c != '{':
		return r.failNext("expected value")
	}
	r.pos++
	end, eof, comma := byte(']'), "EOF while parsing a list", "expected `,` or `]`"
	if c == '{' {
		end, eof, comma = '}', "EOF while parsing an object", "expected `,` or `}`"
	}
	for first := true; ; first = false {
		next, ok := r.peek()
		switch {
		case !ok:
			return r.failNext(eof)
		case next == end:
			r.pos++
			return nil
		case !first && next != ',':
			return r.failNext(comma)
		case !first:
			r.pos++
		}
		if c == '{' {
			switch next, ok = r.peek(); {
			case !ok:
				return r.failNext(eof)
			case next != '"':
				return r.failNext("key must be a string")
			}
			r.pos++
			if _, err := r.str(false); err != nil {
				return err
			}
			switch next, ok = r.peek(); {
			case !ok:
				return r.failNext(eof)
			case next != ':':
				return r.failNext("expected `:`")
			}
			r.pos++
		}
		if err := r.ignore(); err != nil {
			return err
		}
	}
}

const eofString = "EOF while parsing a string"

// str reads a string after its opening quote. Surrogates are only checked
// when the value is wanted (validate).
func (r *reader) str(validate bool) (string, error) {
	var out []byte
	for {
		c, ok := r.next()
		switch {
		case !ok:
			return "", r.fail(eofString)
		case c == '"':
			return string(out), nil
		case c == '\\':
			var err error
			if out, err = r.escape(out, validate); err != nil {
				return "", err
			}
		case c < 0x20:
			const msg = "control character (\\u0000-\\u001F) found while parsing a string"
			if validate {
				return "", r.fail(msg)
			}
			return "", r.errAt(r.pos-1, msg)
		default:
			out = append(out, c)
		}
	}
}

func (r *reader) escape(out []byte, validate bool) ([]byte, error) {
	c, ok := r.next()
	if !ok {
		return nil, r.fail(eofString)
	}
	if i := strings.IndexByte(`"\/bfnrt`, c); i >= 0 {
		return append(out, "\"\\/\b\f\n\r\t"[i]), nil
	}
	if c != 'u' {
		return nil, r.fail("invalid escape")
	}
	n, err := r.hex()
	if err != nil || !validate {
		return utf8.AppendRune(out, n), err
	}
	if n >= 0xDC00 && n <= 0xDFFF {
		return nil, r.fail("lone leading surrogate in hex escape")
	}
	if n < 0xD800 || n > 0xDBFF {
		return utf8.AppendRune(out, n), nil
	}
	for _, want := range []byte{'\\', 'u'} {
		c, ok := r.next()
		if !ok {
			return nil, r.fail(eofString)
		}
		if c != want {
			return nil, r.fail("unexpected end of hex escape")
		}
	}
	low, err := r.hex()
	if err != nil {
		return nil, err
	}
	if low < 0xDC00 || low > 0xDFFF {
		return nil, r.fail("lone leading surrogate in hex escape")
	}
	return utf8.AppendRune(out, utf16.DecodeRune(n, low)), nil
}

func (r *reader) hex() (rune, error) {
	if len(r.data)-r.pos < 4 {
		r.pos = len(r.data)
		return 0, r.fail(eofString)
	}
	n, err := strconv.ParseUint(string(r.data[r.pos:r.pos+4]), 16, 16)
	r.pos += 4
	if err != nil {
		return 0, r.fail("invalid escape")
	}
	return rune(n), nil
}
