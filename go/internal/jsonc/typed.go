package jsonc

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Kind is the shape a Type accepts.
type Kind int

const (
	String Kind = iota
	Bool
	U32
	U64
	List
	Map
	Struct
	Enum // of unit variants
	Raw  // any value, kept as its text (a []byte) for a second decode
)

// Type describes the serde type a document is read into; nil takes anything. The
// Rust CLI checks types while it scans, so an error is the first problem in the
// text, whether that is a wrong type, a repeated field or bad syntax.
type Type struct {
	Kind     Kind
	Optional bool                   // null, or absent
	Elem     *Type                  // of a List or Map
	Name     string                 // of a Struct
	Fields   []Field                // of a Struct, in declaration order
	Flatten  bool                   // the Struct keeps its other keys, so it cannot be a list
	Variants []string               // of an Enum
	Exact    bool                   // a Struct written as a list names every field
	Check    func(raw []byte) error // of a Raw: refuses it where it stands
}

// Field is a named member of a Struct.
type Field struct {
	Name  string
	Type  *Type
	Alias string // another spelling
}

// check words the error for a value of the wrong type; the content of a
// container does not matter.
func (t *Type) check(v any, describe func(any) string) string {
	if t == nil || v == nil && t.Optional {
		return ""
	}
	problem, ok := "invalid type: ", false
	switch x := v.(type) {
	case bool:
		ok = t.Kind == Bool
	case string:
		ok = t.Kind == String
	case []any:
		ok = t.Kind == List || t.Kind == Struct && !t.Flatten
	case *Object:
		ok = t.Kind == Map || t.Kind == Struct
	case Number:
		if bits := map[Kind]int{U32: 32, U64: 64}[t.Kind]; bits > 0 && !strings.Contains(string(x), ".") && !strings.Contains(string(x), "e") {
			_, err := strconv.ParseUint(string(x), 10, bits)
			ok, problem = err == nil, "invalid value: "
		}
	}
	if ok {
		return ""
	}
	want := "struct " + t.Name
	if t.Kind != Struct {
		want = [...]string{"a string", "a boolean", "u32", "u64", "a sequence", "a map"}[t.Kind]
	}
	return problem + describe(v) + ", expected " + want
}

// field is the declared field key names, nil for a free one.
func (t *Type) field(key string) *Field {
	if t == nil {
		return nil
	}
	if i := slices.IndexFunc(t.Fields, func(f Field) bool { return f.Name == key || f.Alias != "" && f.Alias == key }); i >= 0 {
		return &t.Fields[i]
	}
	return nil
}

// elem is the type of the value at key.
func (t *Type) elem(key string) *Type {
	if t == nil {
		return nil
	}
	if f := t.field(key); f != nil {
		return f.Type
	}
	return t.Elem
}

// Describe names a value as serde_json's "invalid type" errors do.
func Describe(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return fmt.Sprintf("boolean `%t`", x)
	case string:
		return "string " + Quote(x)
	case []any:
		return "sequence"
	case Number:
		if strings.ContainsAny(string(x), ".e") {
			return "floating point `" + string(x) + "`"
		}
		return "integer `" + string(x) + "`"
	}
	return "map"
}

// describeJSONC is Describe for jsonc-parser: serde itself has another word for
// null, and writes floats without an exponent.
func describeJSONC(v any) string {
	switch x := v.(type) {
	case nil:
		return "unit value"
	case Number:
		if strings.ContainsAny(string(x), ".e") {
			f, _ := strconv.ParseFloat(string(x), 64)
			text := strconv.FormatFloat(f, 'f', -1, 64)
			if !strings.Contains(text, ".") {
				text += ".0"
			}
			return "floating point `" + text + "`"
		}
	}
	return Describe(v)
}
