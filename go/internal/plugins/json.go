package plugins

// Claude Code's JSON is read the way serde_json reads it: keys are case
// sensitive and keep their order, typed views fail on the first bad value, and
// every message is shown to users in warnings and error chains.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/output"
)

// Object is a JSON object that keeps the order of its keys.
type Object struct {
	Keys []string
	m    map[string]any
}

// Get returns the value of key; it is safe on a nil Object.
func (o *Object) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.m[key]
	return v, ok
}

// Set adds or replaces key, keeping the position of an existing one.
func (o *Object) Set(key string, v any) {
	if o.m == nil {
		o.m = map[string]any{}
	}
	if _, ok := o.m[key]; !ok {
		o.Keys = append(o.Keys, key)
	}
	o.m[key] = v
}

// Delete removes key.
func (o *Object) Delete(key string) {
	if _, ok := o.Get(key); !ok {
		return
	}
	delete(o.m, key)
	o.Keys = slices.DeleteFunc(o.Keys, func(k string) bool { return k == key })
}

// MarshalJSON writes the keys in order.
func (o *Object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, key := range o.Keys {
		k, err := output.Marshal(key)
		if err != nil {
			return nil, err
		}
		v, err := output.Marshal(o.m[key])
		if err != nil {
			return nil, err
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

type jsonReader struct {
	data       []byte
	pos, depth int
}

// errAt is an error positioned before data[i], as serde_json counts it.
func (r *jsonReader) errAt(i int, msg string) error {
	start := bytes.LastIndexByte(r.data[:i], '\n') + 1
	return fmt.Errorf("%s at line %d column %d", msg, 1+bytes.Count(r.data[:start], []byte("\n")), i-start)
}

// fail points at the last consumed byte, failNext at the one not yet consumed.
func (r *jsonReader) fail(msg string) error     { return r.errAt(r.pos, msg) }
func (r *jsonReader) failNext(msg string) error { return r.errAt(min(len(r.data), r.pos+1), msg) }

// peek skips whitespace and returns the next byte, 0 at the end.
func (r *jsonReader) peek() (byte, bool) {
	for ; r.pos < len(r.data); r.pos++ {
		switch r.data[r.pos] {
		case ' ', '\n', '\t', '\r':
		default:
			return r.data[r.pos], true
		}
	}
	return 0, false
}

func (r *jsonReader) end() error {
	if _, more := r.peek(); more {
		return r.failNext("trailing characters")
	}
	return nil
}

// parseJSON is serde_json::from_slice::<Value>. A value is nil, bool, string,
// json.Number, []any or *Object.
func parseJSON(data []byte) (any, error) {
	r := &jsonReader{data: data}
	v, err := r.value()
	if err == nil {
		err = r.end()
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// parseJSONArray is serde_json::from_slice::<Vec<Value>>, which reports a
// value of another type before looking at the rest.
func parseJSONArray(data []byte) ([]any, error) {
	r := &jsonReader{data: data}
	c, ok := r.peek()
	switch {
	case !ok || c == '[':
		v, err := parseJSON(data)
		list, _ := v.([]any)
		return list, err
	case c == '{':
		return nil, r.fail("invalid type: map, expected a sequence")
	}
	v, err := r.value()
	if err != nil {
		return nil, err
	}
	return nil, r.fail(invalidType(v, "a sequence").Error())
}

func (r *jsonReader) value() (any, error) {
	c, ok := r.peek()
	if !ok {
		return nil, r.failNext("EOF while parsing a value")
	}
	switch {
	case c == 'n':
		return nil, r.ident("null")
	case c == 't':
		return true, r.ident("true")
	case c == 'f':
		return false, r.ident("false")
	case c == '-' || c >= '0' && c <= '9':
		return r.number()
	case c == '"':
		r.pos++
		return r.str()
	case c != '[' && c != '{':
		return nil, r.failNext("expected value")
	}
	if r.depth++; r.depth == 128 {
		return nil, r.failNext("recursion limit exceeded")
	}
	defer func() { r.depth-- }()
	r.pos++
	list, obj := []any{}, &Object{}
	end, eof, comma := byte(']'), "EOF while parsing a list", "expected `,` or `]`"
	if c == '{' {
		end, eof, comma = '}', "EOF while parsing an object", "expected `,` or `}`"
	}
	for first := true; ; first = false {
		next, ok := r.peek()
		switch {
		case !ok:
			return nil, r.failNext(eof)
		case next == end:
			r.pos++
			if c == '{' {
				return obj, nil
			}
			return list, nil
		case !first && next != ',':
			return nil, r.failNext(comma)
		case !first:
			r.pos++
			switch next, ok = r.peek(); {
			case !ok:
				return nil, r.failNext("EOF while parsing a value")
			case next == end:
				return nil, r.failNext("trailing comma")
			}
		}
		var key string
		if c == '{' {
			if next != '"' {
				return nil, r.failNext("key must be a string")
			}
			r.pos++
			var err error
			if key, err = r.str(); err != nil {
				return nil, err
			}
			switch next, ok = r.peek(); {
			case !ok:
				return nil, r.failNext(eof)
			case next != ':':
				return nil, r.failNext("expected `:`")
			}
			r.pos++
		}
		v, err := r.value()
		if err != nil {
			return nil, err
		}
		if c == '{' {
			obj.Set(key, v)
		} else {
			list = append(list, v)
		}
	}
}

func (r *jsonReader) ident(word string) error {
	for i := range len(word) {
		if r.pos == len(r.data) {
			return r.fail("EOF while parsing a value")
		}
		r.pos++
		if r.data[r.pos-1] != word[i] {
			return r.fail("expected ident")
		}
	}
	return nil
}

func (r *jsonReader) digits() (n int) {
	for r.pos < len(r.data) && r.data[r.pos] >= '0' && r.data[r.pos] <= '9' {
		r.pos++
		n++
	}
	return n
}

func (r *jsonReader) number() (any, error) {
	start := r.pos
	// consumed tells whether serde_json has already eaten the offending byte.
	invalid := func(consumed bool) error {
		msg := "invalid number"
		if r.pos == len(r.data) {
			msg = "EOF while parsing a value"
		}
		if consumed {
			r.pos = min(r.pos+1, len(r.data))
			return r.fail(msg)
		}
		return r.failNext(msg)
	}
	if r.data[r.pos] == '-' {
		r.pos++
	}
	switch {
	case r.pos < len(r.data) && r.data[r.pos] == '0':
		r.pos++
		if r.pos < len(r.data) && r.data[r.pos] >= '0' && r.data[r.pos] <= '9' {
			return nil, r.failNext("invalid number")
		}
	case r.digits() == 0:
		return nil, invalid(true)
	}
	if r.pos < len(r.data) && r.data[r.pos] == '.' {
		r.pos++
		if r.digits() == 0 {
			return nil, invalid(false)
		}
	}
	if r.pos < len(r.data) && (r.data[r.pos] == 'e' || r.data[r.pos] == 'E') {
		r.pos++
		if r.pos < len(r.data) && (r.data[r.pos] == '+' || r.data[r.pos] == '-') {
			r.pos++
		}
		if r.digits() == 0 {
			return nil, invalid(true)
		}
	}
	text := string(r.data[start:r.pos])
	if f, err := strconv.ParseFloat(text, 64); errors.Is(err, strconv.ErrRange) && math.IsInf(f, 0) {
		return nil, r.fail("number out of range")
	}
	return json.Number(text), nil
}

// str reads a string after its opening quote.
func (r *jsonReader) str() (string, error) {
	var out []byte
	for {
		if r.pos == len(r.data) {
			return "", r.fail("EOF while parsing a string")
		}
		c := r.data[r.pos]
		r.pos++
		switch {
		case c == '"':
			if bad := invalidAt(out); bad >= 0 {
				// serde_json counts back from the closing quote by what is
				// left of the decoded string.
				return "", r.errAt(r.pos-(len(out)-bad), "invalid unicode code point")
			}
			return string(out), nil
		case c == '\\':
			var err error
			if out, err = r.escape(out); err != nil {
				return "", err
			}
		case c < 0x20:
			return "", r.fail("control character (\\u0000-\\u001F) found while parsing a string")
		default:
			out = append(out, c)
		}
	}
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

func (r *jsonReader) escape(out []byte) ([]byte, error) {
	next := func() (byte, error) {
		if r.pos == len(r.data) {
			return 0, r.fail("EOF while parsing a string")
		}
		r.pos++
		return r.data[r.pos-1], nil
	}
	c, err := next()
	if err != nil {
		return nil, err
	}
	if i := strings.IndexByte(`"\/bfnrt`, c); i >= 0 {
		return append(out, "\"\\/\b\f\n\r\t"[i]), nil
	}
	if c != 'u' {
		return nil, r.fail("invalid escape")
	}
	n, err := r.hex()
	switch {
	case err != nil:
		return nil, err
	case n >= 0xDC00 && n <= 0xDFFF:
		return nil, r.fail("lone leading surrogate in hex escape")
	case n < 0xD800 || n > 0xDBFF:
		return utf8.AppendRune(out, n), nil
	}
	for _, want := range []byte{'\\', 'u'} {
		c, err := next()
		if err != nil {
			return nil, err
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

func (r *jsonReader) hex() (rune, error) {
	if len(r.data)-r.pos < 4 {
		r.pos = len(r.data)
		return 0, r.fail("EOF while parsing a string")
	}
	n, err := strconv.ParseUint(string(r.data[r.pos:r.pos+4]), 16, 16)
	r.pos += 4
	if err != nil {
		return 0, r.fail("invalid escape")
	}
	return rune(n), nil
}

// ── Typed views ──

// describe names a value as serde's Unexpected does.
func describe(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return fmt.Sprintf("boolean `%t`", v)
	case string:
		return "string " + rustQuote(v)
	case []any:
		return "sequence"
	case json.Number:
		text := v.String()
		if !strings.ContainsAny(text, ".eE") && text != "-0" {
			if _, err := strconv.ParseUint(text, 10, 64); err == nil {
				return "integer `" + text + "`"
			}
			if _, err := strconv.ParseInt(text, 10, 64); err == nil {
				return "integer `" + text + "`"
			}
		}
		f, _ := strconv.ParseFloat(text, 64)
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
		return "floating point `" + out + "`"
	}
	return "map"
}

// rustQuote is Rust's Debug form of a string.
// shortcut: Unicode "printable" is approximated by unicode.IsPrint; only an
// error message about a wrongly typed string would differ.
func rustQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range s {
		switch c {
		case 0:
			b.WriteString(`\0`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(c)
		default:
			if unicode.IsPrint(c) {
				b.WriteRune(c)
			} else {
				fmt.Fprintf(&b, `\u{%x}`, c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func invalidType(v any, want string) error {
	return fmt.Errorf("invalid type: %s, expected %s", describe(v), want)
}

func missingField(name string) error { return fmt.Errorf("missing field `%s`", name) }

// field is one member of a derived struct.
type field struct {
	name     string
	optional bool // may be absent
	set      func(any) error
}

func intoString(p *string) func(any) error {
	return func(v any) error {
		s, ok := v.(string)
		if !ok {
			return invalidType(v, "a string")
		}
		*p = s
		return nil
	}
}

// intoOption is an Option<String>: null leaves it nil.
func intoOption(p **string) func(any) error {
	return func(v any) error {
		if v == nil {
			return nil
		}
		var s string
		if err := intoString(&s)(v); err != nil {
			return err
		}
		*p = &s
		return nil
	}
}

func intoBool(p *bool) func(any) error {
	return func(v any) error {
		b, ok := v.(bool)
		if !ok {
			return invalidType(v, "a boolean")
		}
		*p = b
		return nil
	}
}

// intoUint reads an unsigned integer of the given width.
func intoUint(p *uint64, bits int) func(any) error {
	return func(v any) error {
		want := fmt.Sprintf("u%d", bits)
		n, ok := v.(json.Number)
		if !ok || !strings.HasPrefix(describe(v), "integer") {
			return invalidType(v, want)
		}
		u, err := strconv.ParseUint(n.String(), 10, bits)
		if err != nil {
			return fmt.Errorf("invalid value: %s, expected %s", describe(v), want)
		}
		*p = u
		return nil
	}
}

func intoStrings(p *[]string) func(any) error {
	return func(v any) error {
		list, ok := v.([]any)
		if !ok {
			return invalidType(v, "a sequence")
		}
		out := make([]string, len(list))
		for i, item := range list {
			if err := intoString(&out[i])(item); err != nil {
				return err
			}
		}
		*p = out
		return nil
	}
}

func intoStringMap(p *map[string]string) func(any) error {
	return func(v any) error {
		o, ok := v.(*Object)
		if !ok {
			return invalidType(v, "a map")
		}
		out := map[string]string{}
		for _, key := range o.Keys {
			var s string
			if err := intoString(&s)(o.m[key]); err != nil {
				return err
			}
			out[key] = s
		}
		*p = out
		return nil
	}
}

// optionally skips null, as Option<T> does.
func optionally(set func(any) error) func(any) error {
	return func(v any) error {
		if v == nil {
			return nil
		}
		return set(v)
	}
}

// decodeFields reads the known members of an object in document order and then
// reports the first missing one in declaration order.
func decodeFields(o *Object, fields []field) error {
	for _, key := range o.Keys {
		for _, f := range fields {
			if f.name == key {
				if err := f.set(o.m[key]); err != nil {
					return err
				}
			}
		}
	}
	for _, f := range fields {
		if _, ok := o.m[f.name]; !ok && !f.optional {
			return missingField(f.name)
		}
	}
	return nil
}

// decodeStruct is serde's derived Deserialize, which takes an object or the
// members in order as an array.
func decodeStruct(v any, name string, fields []field) error {
	switch v := v.(type) {
	case *Object:
		return decodeFields(v, fields)
	case []any:
		for i, f := range fields {
			if i < len(v) {
				if err := f.set(v[i]); err != nil {
					return err
				}
			} else if !f.optional {
				return fmt.Errorf("invalid length %d, expected struct %s with %d elements", len(v), name, len(fields))
			}
		}
		if len(v) > len(fields) {
			return fmt.Errorf("invalid length %d, expected fewer elements in array", len(v))
		}
		return nil
	}
	return invalidType(v, "struct "+name)
}
