package lock

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Object is a JSON object that keeps its key order, as serde_json's
// preserve_order Map does. Values are *Object, []any, string, json.Number (in
// serde_json's spelling), bool or nil.
type Object struct {
	Keys   []string
	Values map[string]any
	// overwritten holds the earlier values of repeated keys: serde rejects a
	// repeated struct field, and decodes every value of a map key but keeps the last.
	overwritten map[string][]any
}

func (o *Object) set(key string, value any) {
	if old, ok := o.Values[key]; ok {
		if o.overwritten == nil {
			o.overwritten = map[string][]any{}
		}
		o.overwritten[key] = append(o.overwritten[key], old)
	} else {
		o.Keys = append(o.Keys, key)
	}
	o.Values[key] = value
}

func newObject() *Object { return &Object{Values: map[string]any{}} }

var errJSON = errors.New("not valid JSON for a skill lock")

// parseJSON reads data with serde_json's acceptance rules.
func parseJSON(data []byte) (any, error) {
	if !utf8.Valid(data) || !json.Valid(data) || loneSurrogate(data) {
		return nil, errJSON
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return parseValue(dec, 0)
}

// loneSurrogate reports a \uD800-style escape without its pair, which
// encoding/json replaces with U+FFFD and serde_json rejects. data is otherwise
// valid JSON, so backslashes only occur inside strings.
func loneSurrogate(data []byte) bool {
	hex := func(i int) (uint64, bool) {
		if i+6 > len(data) || data[i] != '\\' || data[i+1] != 'u' {
			return 0, false
		}
		v, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 32)
		return v, err == nil
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		v, ok := hex(i)
		switch {
		case !ok:
			i++
		case v >= 0xD800 && v < 0xDC00:
			low, ok := hex(i + 6)
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return true
			}
			i += 11
		case v >= 0xDC00 && v <= 0xDFFF:
			return true
		default:
			i += 5
		}
	}
	return false
}

func parseValue(dec *json.Decoder, depth int) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := token.(type) {
	case json.Number:
		return number(string(t))
	case json.Delim:
		// serde_json's recursion limit.
		if depth++; depth >= 128 {
			return nil, errJSON
		}
		if t == '[' {
			list := []any{}
			for dec.More() {
				v, err := parseValue(dec, depth)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err = dec.Token()
			return list, err
		}
		o := newObject()
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := parseValue(dec, depth)
			if err != nil {
				return nil, err
			}
			o.set(key.(string), v)
		}
		_, err = dec.Token()
		return o, err
	}
	return token, nil
}

// number respells s the way serde_json writes it back: integers that fit u64 or
// i64 stay integers, everything else is an f64 as serde_json 1.0.157 prints it.
func number(s string) (json.Number, error) {
	if !strings.ContainsAny(s, ".eE") && s != "-0" {
		if _, err := strconv.ParseUint(s, 10, 64); err == nil {
			return json.Number(s), nil
		}
		if _, err := strconv.ParseInt(s, 10, 64); err == nil {
			return json.Number(s), nil
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return "", errJSON
	}
	return json.Number(formatFloat(f)), nil
}

func formatFloat(f float64) string {
	sci := strconv.FormatFloat(f, 'e', -1, 64)
	sign := ""
	if sci[0] == '-' {
		sign, sci = "-", sci[1:]
	}
	mantissa, expText, _ := strings.Cut(sci, "e")
	exp, _ := strconv.Atoi(expText)
	digits := strings.Replace(mantissa, ".", "", 1)
	point := exp + 1 // position of the decimal point within digits
	switch {
	case digits == "0":
		return sign + "0.0"
	case point >= len(digits) && point <= 16:
		return sign + digits + strings.Repeat("0", point-len(digits)) + ".0"
	case point > 0 && point <= 16:
		return sign + digits[:point] + "." + digits[point:]
	case point > -5 && point <= 0:
		return sign + "0." + strings.Repeat("0", -point) + digits
	}
	if len(digits) > 1 {
		digits = digits[:1] + "." + digits[1:]
	}
	if exp > 0 {
		return sign + digits + "e+" + strconv.Itoa(exp)
	}
	return sign + digits + "e" + strconv.Itoa(exp)
}

// appendJSON writes v as serde_json::to_string_pretty does.
func appendJSON(b []byte, v any, indent int) []byte {
	newline := func(b []byte, n int) []byte {
		b = append(b, '\n')
		return append(b, strings.Repeat("  ", n)...)
	}
	switch t := v.(type) {
	case *Object:
		if len(t.Keys) == 0 {
			return append(b, "{}"...)
		}
		b = append(b, '{')
		for i, k := range t.Keys {
			if i > 0 {
				b = append(b, ',')
			}
			b = newline(b, indent+1)
			b = appendString(b, k)
			b = append(b, ": "...)
			b = appendJSON(b, t.Values[k], indent+1)
		}
		return append(newline(b, indent), '}')
	case []any:
		if len(t) == 0 {
			return append(b, "[]"...)
		}
		b = append(b, '[')
		for i, item := range t {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendJSON(newline(b, indent+1), item, indent+1)
		}
		return append(newline(b, indent), ']')
	case string:
		return appendString(b, t)
	case json.Number:
		return append(b, t...)
	case bool:
		return strconv.AppendBool(b, t)
	case nil:
		return append(b, "null"...)
	}
	panic("lock: unsupported JSON value")
}

func appendString(b []byte, s string) []byte {
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\\':
			b = append(b, '\\', c)
		case '\b':
			b = append(b, '\\', 'b')
		case '\t':
			b = append(b, '\\', 't')
		case '\n':
			b = append(b, '\\', 'n')
		case '\f':
			b = append(b, '\\', 'f')
		case '\r':
			b = append(b, '\\', 'r')
		default:
			if c < 0x20 {
				const digits = "0123456789abcdef"
				b = append(b, '\\', 'u', '0', '0', digits[c>>4], digits[c&15])
			} else {
				b = append(b, c)
			}
		}
	}
	return append(b, '"')
}

// fields decodes a serde struct with a flattened extra map: known fields are
// taken out by name and the first type error sticks.
type fields struct {
	o     *Object
	known []string
	err   error
}

func structFields(v any) *fields {
	o, ok := v.(*Object)
	if !ok {
		return &fields{o: newObject(), err: errJSON}
	}
	return &fields{o: o}
}

func (f *fields) take(name string) (any, bool) {
	f.known = append(f.known, name)
	v, ok := f.o.Values[name]
	if len(f.o.overwritten[name]) > 0 {
		f.err = errJSON
	}
	return v, ok
}

func (f *fields) string(name string) string {
	v, _ := f.take(name)
	s, ok := v.(string)
	if !ok {
		f.err = errJSON
	}
	return s
}

func (f *fields) optional(name string) *string {
	v, _ := f.take(name)
	if v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		f.err = errJSON
	}
	return &s
}

func (f *fields) version() uint32 {
	v, _ := f.take("version")
	n, _ := v.(json.Number)
	u, err := strconv.ParseUint(string(n), 10, 32)
	if err != nil {
		f.err = errJSON
	}
	return uint32(u)
}

func (f *fields) extra() map[string]any {
	extra := map[string]any{}
	for _, k := range f.o.Keys {
		if !slices.Contains(f.known, k) {
			extra[k] = f.o.Values[k]
		}
	}
	return extra
}

func (o *Object) optional(key string, value *string) {
	if value != nil {
		o.set(key, *value)
	}
}

// flatten appends the unmodelled fields in BTreeMap (byte) order.
func (o *Object) flatten(extra map[string]any) {
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		if _, ok := o.Values[k]; !ok {
			o.set(k, extra[k])
		}
	}
}
