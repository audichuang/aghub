package jsonc

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The plain JSON the Rust CLI reads with serde_json, which differs from
// encoding/json in what it accepts (case-sensitive keys, a struct written as an
// array, repeated fields, lone surrogates) and in how it words and positions
// every failure.

// Decode reads data into t, or into any value when t is nil. A struct is an
// *Object of the fields that were present, and of the other keys if it flattens.
func Decode(data []byte, t *Type) (any, error) {
	r := &reader{data: data}
	v, err := r.value(t, 0)
	if err != nil {
		return nil, err
	}
	if _, more := r.peek(); more {
		return nil, r.failNext("trailing characters")
	}
	return v, nil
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

func (r *reader) value(t *Type, depth int) (any, error) {
	c, ok := r.peek()
	if !ok {
		return nil, r.failNext("EOF while parsing a value")
	}
	if c != '[' && c != '{' {
		v, err := r.scalar(c)
		if err != nil {
			return nil, err
		}
		if problem := t.check(v, Describe); problem != "" {
			return nil, r.fail(problem)
		}
		return v, nil
	}
	var empty any = []any{}
	if c == '{' {
		empty = NewObject()
	}
	if problem := t.check(empty, Describe); problem != "" {
		return nil, r.fail(problem)
	}
	if depth++; depth == 128 {
		return nil, r.failNext("recursion limit exceeded")
	}
	r.pos++
	switch {
	case c == '{':
		return r.object(t, depth)
	case t != nil && t.Kind == Struct:
		return r.positional(t, depth)
	}
	return r.list(t.elem(""), depth)
}

func (r *reader) scalar(c byte) (any, error) {
	switch {
	case c == 'n':
		return nil, r.ident("null")
	case c == 't':
		return true, r.ident("true")
	case c == 'f':
		return false, r.ident("false")
	case c == '"':
		r.pos++
		return r.str(true)
	case c != '-' && (c < '0' || c > '9'):
		return nil, r.failNext("expected value")
	}
	start := r.pos
	if err := r.skipNumber("EOF while parsing a value"); err != nil {
		return nil, err
	}
	text := string(r.data[start:r.pos])
	if text == "-0" {
		return Number("-0.0"), nil
	}
	n, ok := number(text)
	if !ok {
		return nil, r.fail("number out of range")
	}
	return n, nil
}

// object reads the members of an object after its "{".
func (r *reader) object(t *Type, depth int) (any, error) {
	o := NewObject()
	seen := map[string]bool{}
	for first := true; ; first = false {
		c, ok := r.peek()
		switch {
		case !ok:
			return nil, r.failNext("EOF while parsing an object")
		case c == '}':
			r.pos++
			if t != nil {
				for _, f := range t.Fields {
					if !f.Type.Optional && !seen[f.Name] {
						return nil, r.fail("missing field `" + f.Name + "`")
					}
				}
			}
			return o, nil
		case !first && c != ',':
			return nil, r.failNext("expected `,` or `}`")
		case !first:
			r.pos++
			switch c, ok = r.peek(); {
			case !ok:
				return nil, r.failNext("EOF while parsing a value")
			case c == '}':
				return nil, r.failNext("trailing comma")
			}
		}
		if c != '"' {
			return nil, r.failNext("key must be a string")
		}
		r.pos++
		key, err := r.str(true)
		if err != nil {
			return nil, err
		}
		field := t.field(key)
		if field != nil {
			key = field.Name
			if seen[key] {
				// serde_json still tries to close the object before it
				// takes the position.
				if c, _ := r.peek(); c == '}' {
					r.pos++
				}
				return nil, r.fail("duplicate field `" + key + "`")
			}
			seen[key] = true
		}
		switch c, ok = r.peek(); {
		case !ok:
			return nil, r.failNext("EOF while parsing an object")
		case c != ':':
			return nil, r.failNext("expected `:`")
		}
		r.pos++
		if t != nil && t.Kind == Struct && !t.Flatten && field == nil {
			if err := r.ignore(); err != nil {
				return nil, err
			}
			continue
		}
		v, err := r.value(t.elem(key), depth)
		if err != nil {
			return nil, err
		}
		o.Set(key, v)
	}
}

// positional reads a struct written as a list, after its "[".
// shortcut: a missing field is not reported, as the one struct read here has
// only optional ones.
func (r *reader) positional(t *Type, depth int) (any, error) {
	o := NewObject()
	for i, f := range t.Fields {
		done, err := r.element(i == 0)
		if err != nil {
			return nil, err
		}
		if done {
			break
		}
		v, err := r.value(f.Type, depth)
		if err != nil {
			return nil, err
		}
		o.Set(f.Name, v)
	}
	switch c, ok := r.peek(); {
	case !ok:
		return nil, r.failNext("EOF while parsing a list")
	case c == ']':
		r.pos++
		return o, nil
	case c == ',':
		r.pos++
		if c, ok = r.peek(); ok && c == ']' {
			return nil, r.failNext("trailing comma")
		}
	}
	return nil, r.failNext("trailing characters")
}

func (r *reader) list(elem *Type, depth int) (any, error) {
	out := []any{}
	for {
		done, err := r.element(len(out) == 0)
		if err != nil {
			return nil, err
		}
		if done {
			r.pos++
			return out, nil
		}
		v, err := r.value(elem, depth)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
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

func (r *reader) ident(word string) error {
	for i := range len(word) {
		c, ok := r.next()
		if !ok {
			return r.fail("EOF while parsing a value")
		}
		if c != word[i] {
			return r.fail("expected ident")
		}
	}
	return nil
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
		return r.ident("null")
	case c == 't':
		return r.ident("true")
	case c == 'f':
		return r.ident("false")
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

// str reads a string after its opening quote. Surrogates and UTF-8 are only
// checked when the value is wanted (validate).
func (r *reader) str(validate bool) (string, error) {
	var out []byte
	for {
		c, ok := r.next()
		switch {
		case !ok:
			return "", r.fail(eofString)
		case c == '"':
			if bad := invalidAt(out); validate && bad >= 0 {
				// serde_json counts back from the closing quote by what is
				// left of the decoded string.
				return "", r.errAt(r.pos-(len(out)-bad), "invalid unicode code point")
			}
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

// invalidAt is the offset of the first byte that is not UTF-8, -1 if none.
func invalidAt(b []byte) int {
	for i := 0; i < len(b); {
		c, size := utf8.DecodeRune(b[i:])
		if c == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}
