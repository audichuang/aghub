package jsonc

import (
	"strconv"
	"strings"
)

// Kind is the shape a Type accepts.
type Kind int

const (
	String Kind = iota
	Bool
	Uint
	List
	Map
	Struct
)

// Type describes the serde type a document is read into. The Rust CLI checks
// types while it scans, so an error is the first problem in the text, whether
// that is a wrong type, a repeated field or bad syntax.
type Type struct {
	Kind     Kind
	Optional bool              // accepts null, and a value missing at the end of the input
	Name     string            // of a Struct
	Elem     *Type             // of a List or Map
	Fields   map[string]*Type  // of a Struct; it may hold any other key once or more
	Aliases  map[string]string // other spellings of a field
}

// check words the error for a value of the wrong type; the content of a
// container does not matter.
func (t *Type) check(v any) string {
	if t == nil || v == nil && t.Optional {
		return ""
	}
	var got, want string
	problem, ok := "invalid type: ", false
	switch x := v.(type) {
	case nil:
		got = "unit value"
	case bool:
		got, ok = "boolean `"+strconv.FormatBool(x)+"`", t.Kind == Bool
	case string:
		got, ok = "string "+Quote(x), t.Kind == String
	case []any:
		got, ok = "sequence", t.Kind == List
	case *Object:
		got, ok = "map", t.Kind == Map || t.Kind == Struct
	case Number:
		if strings.ContainsAny(string(x), ".e") {
			// serde writes floats without an exponent, unlike serde_json.
			f, _ := strconv.ParseFloat(string(x), 64)
			text := strconv.FormatFloat(f, 'f', -1, 64)
			if !strings.Contains(text, ".") {
				text += ".0"
			}
			got = "floating point `" + text + "`"
			break
		}
		got = "integer `" + string(x) + "`"
		if t.Kind == Uint {
			ok, problem = x[0] != '-', "invalid value: "
		}
	}
	if ok {
		return ""
	}
	switch t.Kind {
	case String:
		want = "a string"
	case Bool:
		want = "a boolean"
	case Uint:
		want = "u64"
	case List:
		want = "a sequence"
	case Map:
		want = "a map"
	case Struct:
		want = "struct " + t.Name
	}
	return problem + got + ", expected " + want
}

// field is the declared name of key, or "" for a free one.
func (t *Type) field(key string) string {
	if t == nil {
		return ""
	}
	if name, ok := t.Aliases[key]; ok {
		return name
	}
	if _, ok := t.Fields[key]; ok {
		return key
	}
	return ""
}

// elem is the type of the value at key.
func (t *Type) elem(key string) *Type {
	if t == nil {
		return nil
	}
	if t.Kind == Struct {
		return t.Fields[t.field(key)]
	}
	return t.Elem
}
