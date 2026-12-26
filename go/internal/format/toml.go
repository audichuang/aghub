package format

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Tables are map[string]any, as the parser returns them. The writer below is
// the Rust toml crate's: sorted keys, values before sub-tables, comments gone.

// tables returns v as an array of tables; ok is false unless it is a non-empty
// array of nothing but tables.
func tables(v any) (out []map[string]any, ok bool) {
	list, _ := v.([]any)
	for _, e := range list {
		t, ok := e.(map[string]any)
		if !ok {
			return nil, false
		}
		out = append(out, t)
	}
	return out, len(out) > 0
}

// EncodeTOML is toml::to_string_pretty, or toml::to_string when not pretty
// (they differ only in how arrays are laid out).
func EncodeTOML(root map[string]any, pretty bool) string {
	w := &tomlWriter{pretty: pretty, newline: "\n"}
	w.table(nil, root, false)
	return w.String()
}

type tomlWriter struct {
	strings.Builder
	pretty  bool
	newline string // ends every line, but not those inside a value
}

func (w *tomlWriter) table(path []string, t map[string]any, element bool) {
	var values, children []string
	for _, k := range slices.Sorted(maps.Keys(t)) {
		_, isTable := t[k].(map[string]any)
		if _, isArray := tables(t[k]); isTable || isArray {
			children = append(children, k)
		} else {
			values = append(values, k)
		}
	}
	if len(path) > 0 && (element || len(values) > 0 || len(children) == 0) {
		if w.Len() > 0 {
			w.WriteString(w.newline)
		}
		if element {
			fmt.Fprintf(w, "[[%s]]%s", strings.Join(path, "."), w.newline)
		} else {
			fmt.Fprintf(w, "[%s]%s", strings.Join(path, "."), w.newline)
		}
	}
	for _, k := range values {
		w.WriteString(tomlKey(k) + " = ")
		w.value(t[k])
		w.WriteString(w.newline)
	}
	for _, k := range children {
		sub := append(slices.Clone(path), tomlKey(k))
		if child, ok := t[k].(map[string]any); ok {
			w.table(sub, child, false)
			continue
		}
		list, _ := tables(t[k])
		for _, child := range list {
			w.table(sub, child, true)
		}
	}
}

func (w *tomlWriter) value(v any) {
	if list, ok := v.([]any); ok {
		broken := w.pretty && len(list) > 1
		w.WriteByte('[')
		for i, e := range list {
			switch {
			case broken:
				w.WriteString("\n    ")
			case i > 0:
				w.WriteString(", ")
			}
			w.value(e)
			if broken {
				w.WriteByte(',')
			}
		}
		if broken {
			w.WriteByte('\n')
		}
		w.WriteByte(']')
		return
	}
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			w.WriteString("{}")
			return
		}
		w.WriteString("{ ")
		for i, k := range slices.Sorted(maps.Keys(x)) {
			if i > 0 {
				w.WriteString(", ")
			}
			w.WriteString(tomlKey(k) + " = ")
			w.value(x[k])
		}
		w.WriteString(" }")
	case string:
		w.WriteString(tomlString(x))
	case bool:
		w.WriteString(strconv.FormatBool(x))
	case int64:
		w.WriteString(strconv.FormatInt(x, 10))
	case float64:
		w.WriteString(tomlFloat(x))
	case tomlDatetime:
		w.WriteString(string(x))
	}
}

func tomlFloat(f float64) string {
	switch {
	case math.IsNaN(f) && math.Signbit(f):
		return "-nan"
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func bareKey(c rune) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isControl(c rune) bool { return c != '\t' && c != '\n' && (c < 0x20 || c == 0x7f) }

func tomlKey(s string) string {
	if s != "" && strings.IndexFunc(s, func(c rune) bool { return !bareKey(c) }) < 0 {
		return s
	}
	control := strings.ContainsRune(s, '\n') || strings.IndexFunc(s, isControl) >= 0
	switch {
	case !control && !strings.ContainsAny(s, `\"`):
		return `"` + s + `"`
	case !control && !strings.Contains(s, "'"):
		return "'" + s + "'"
	}
	return `"` + tomlEscape(s, false) + `"`
}

func tomlString(s string) string {
	control := strings.IndexFunc(s, isControl) >= 0
	newline := strings.Contains(s, "\n")
	backslash := strings.Contains(s, `\`)
	open := ""
	if newline {
		open = "\n"
	}
	switch {
	case !control && !backslash && !newline && !strings.Contains(s, `"`):
		// Only a tab can still need an escape here.
		return `"` + tomlEscape(s, false) + `"`
	case !control && !newline && !strings.Contains(s, "'"):
		return "'" + s + "'"
	case !control && !backslash && !strings.Contains(s, `"""`):
		return `"""` + open + tomlEscape(s, true) + `"""`
	case !control && !strings.Contains(s, "'''"):
		return "'''" + open + s + "'''"
	case newline:
		return `"""` + open + tomlEscape(s, true) + `"""`
	}
	return `"` + tomlEscape(s, false) + `"`
}

// tomlEscape writes the body of a basic string; a multiline one keeps its
// newlines and up to two quotes in a row.
func tomlEscape(s string, multiline bool) string {
	var b strings.Builder
	quotes := 0
	for _, c := range s {
		if c == '"' {
			quotes++
			if !multiline || quotes > 2 {
				b.WriteString(`\"`)
				quotes = 0
				continue
			}
			b.WriteRune(c)
			continue
		}
		quotes = 0
		switch {
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\n' && !multiline:
			b.WriteString(`\n`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\\':
			b.WriteString(`\\`)
		case c != '\n' && (c < 0x20 || c == 0x7f):
			fmt.Fprintf(&b, `\u%04X`, c)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}
