// Package jsonc reads and patches JSONC the way the Rust CLI does with
// jsonc-parser and serde_json: comments and trailing commas are accepted, and
// an edit keeps the formatting of everything it does not change.
package jsonc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/skill/unidata"
)

// Number is a JSON number in the spelling serde_json would write.
type Number string

// Object is a JSON object that keeps its key order. Values are nil, bool,
// Number, string, []any or *Object.
type Object struct {
	keys []string
	m    map[string]any
}

// NewObject builds an object from alternating keys and values.
func NewObject(pairs ...any) *Object {
	o := &Object{m: map[string]any{}}
	for i := 0; i < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

// Set replaces a value in place or appends a new key.
func (o *Object) Set(key string, value any) {
	if o.m == nil {
		o.m = map[string]any{}
	}
	if _, ok := o.m[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.m[key] = value
}

// Get reports the value of key; a nil object has none.
func (o *Object) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.m[key]
	return v, ok
}

// Delete removes key, keeping the order of the others.
func (o *Object) Delete(key string) {
	if _, ok := o.m[key]; ok {
		delete(o.m, key)
		o.keys = slices.DeleteFunc(o.keys, func(k string) bool { return k == key })
	}
}

// Keys lists the keys in order. The result must not be modified.
func (o *Object) Keys() []string { return o.keys }

// All ranges over the members in order.
func (o *Object) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for _, k := range o.keys {
			if !yield(k, o.m[k]) {
				return
			}
		}
	}
}

// Len is the number of keys.
func (o *Object) Len() int { return len(o.keys) }

// Clone copies the object, not the values.
func (o *Object) Clone() *Object {
	c := NewObject()
	for _, k := range o.keys {
		c.Set(k, o.m[k])
	}
	return c
}

// MarshalJSON keeps the key order.
func (o *Object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(k); err != nil {
			return nil, err
		}
		b.WriteByte(':')
		if err := enc.Encode(o.m[k]); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// MarshalJSON writes the number as is.
func (n Number) MarshalJSON() ([]byte, error) { return []byte(n), nil }

// Equal is serde_json's Value equality: key order is irrelevant.
func Equal(a, b any) bool {
	switch x := a.(type) {
	case *Object:
		y, ok := b.(*Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.keys {
			v, ok := y.Get(k)
			if !ok || !Equal(x.m[k], v) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, Equal)
	}
	return a == b
}

// number normalizes a literal to serde_json's spelling; ok is false when it is
// out of range.
func number(raw string) (Number, bool) {
	if i, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return Number(strconv.FormatInt(i, 10)), true
	}
	if u, err := strconv.ParseUint(raw, 10, 64); err == nil {
		return Number(strconv.FormatUint(u, 10)), true
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil && f != 0 {
		return "", false
	}
	return Number(FormatFloat(f)), true
}

// FormatFloat writes a finite float as serde_json does.
func FormatFloat(f float64) string {
	if a := math.Abs(f); a != 0 && (a < 1e-5 || a >= 1e16) {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		return strings.Replace(strings.Replace(s, "e-0", "e-", 1), "e+0", "e+", 1)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// Quote is Rust's {:?} of a string.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range s {
		switch c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case 0:
			b.WriteString(`\0`)
		default:
			if unidata.NeedsEscape(c) {
				fmt.Fprintf(&b, `\u{%x}`, c)
			} else {
				b.WriteRune(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// CutMark splits off the byte order mark Windows editors put at the start of a
// file. The parsers here refuse one, as Rust's do; whoever reads a config cuts
// it first and puts it back when writing.
func CutMark(text string) (mark, rest string) {
	if rest, ok := strings.CutPrefix(text, "\ufeff"); ok {
		return "\ufeff", rest
	}
	return "", text
}
