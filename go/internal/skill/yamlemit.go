package skill

// The block-style subset of the libyaml emitter that serde_yaml::to_string
// drives (unicode on, unlimited width). go-yaml's encoder picks other quoting.

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type scalarStyle int

const (
	plainStyle scalarStyle = iota
	singleStyle
	literalStyle
	doubleStyle
)

type yamlEmitter struct {
	out                   strings.Builder
	indent, column        int
	whitespace, indention bool
}

// encodeYAML is serde_yaml::to_string, which never ends the stream: no "..."
// after a "|+" block. It is "" where serde_yaml fails.
func encodeYAML(v any) string {
	if unserializable(v) {
		return ""
	}
	e := &yamlEmitter{indent: -1, whitespace: true, indention: true}
	e.node(v, false, false)
	e.writeIndent()
	return e.out.String()
}

// unserializable reproduces serde_yaml's SerializeNestedEnum: an untagged
// one-entry map whose key is itself tagged or a one-entry map loses its mapping
// start.
func unserializable(v any) bool {
	switch v := v.(type) {
	case yamlTag:
		if m, ok := v.value.(*yamlMap); ok {
			return slices.ContainsFunc(m.keys, unserializable) || slices.ContainsFunc(m.values, unserializable)
		}
		return unserializable(v.value)
	case []any:
		return slices.ContainsFunc(v, unserializable)
	case *yamlMap:
		if len(v.keys) == 1 {
			if _, tagged := v.keys[0].(yamlTag); tagged {
				return true
			}
			if m, ok := v.keys[0].(*yamlMap); ok && len(m.keys) == 1 {
				return true
			}
		}
		return slices.ContainsFunc(v.keys, unserializable) || slices.ContainsFunc(v.values, unserializable)
	}
	return false
}

func (e *yamlEmitter) put(s string) {
	e.out.WriteString(s)
	e.column += utf8.RuneCountInString(s)
}

func (e *yamlEmitter) lineBreak(r rune) {
	e.out.WriteRune(r)
	e.column = 0
}

func (e *yamlEmitter) writeIndent() {
	indent := max(e.indent, 0)
	if !e.indention || e.column > indent || e.column == indent && !e.whitespace {
		e.lineBreak('\n')
	}
	for e.column < indent {
		e.put(" ")
	}
	e.whitespace, e.indention = true, true
}

func (e *yamlEmitter) indicator(s string, needSpace, isSpace, isIndention bool) {
	if needSpace && !e.whitespace {
		e.put(" ")
	}
	e.put(s)
	e.whitespace = isSpace
	e.indention = e.indention && isIndention
}

// nested runs body one indent level deeper and restores the level.
func (e *yamlEmitter) nested(flow, indentless bool, body func()) {
	old := e.indent
	switch {
	case e.indent < 0 && flow:
		e.indent = 2
	case e.indent < 0:
		e.indent = 0
	case !indentless:
		e.indent += 2
	}
	body()
	e.indent = old
}

func splitTag(v any) (string, any) {
	if t, ok := v.(yamlTag); ok {
		if strings.HasPrefix(t.tag, "!") {
			return t.tag, t.value
		}
		return "!" + t.tag, t.value
	}
	return "", v
}

// tagText writes a tag as libyaml does: "!" plus the escaped suffix, and the
// verbatim form for a lone "!", which has no suffix.
func tagText(tag string) string {
	var out strings.Builder
	for _, c := range []byte(strings.TrimPrefix(tag, "!")) {
		if c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' || strings.IndexByte("-_;/?:@&=+$,.~*'()[]", c) >= 0 {
			out.WriteByte(c)
		} else {
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	if tag == "!" {
		return "!<%21>"
	}
	return "!" + out.String()
}

func (e *yamlEmitter) node(v any, inMapping, simpleKey bool) {
	tag, v := splitTag(v)
	writeTag := func() {
		if tag != "" {
			e.indicator(tagText(tag), true, false, false)
		}
	}
	switch v := v.(type) {
	case []any:
		writeTag()
		if len(v) == 0 {
			e.indicator("[", true, true, false)
			e.indicator("]", false, false, false)
			return
		}
		e.nested(false, inMapping && !e.indention, func() {
			for _, item := range v {
				e.writeIndent()
				e.indicator("-", true, false, true)
				e.node(item, false, false)
			}
		})
	case *yamlMap:
		writeTag()
		if len(v.keys) == 0 {
			e.indicator("{", true, true, false)
			e.indicator("}", false, false, false)
			return
		}
		e.nested(false, false, func() {
			for i, key := range v.keys {
				e.writeIndent()
				if simpleKeyAllowed(key) {
					e.node(key, true, true)
					e.indicator(":", false, false, false)
				} else {
					e.indicator("?", true, false, true)
					e.node(key, true, false)
					e.writeIndent()
					e.indicator(":", true, false, true)
				}
				e.node(v.values[i], true, false)
			}
		})
	default:
		text, style := scalarText(v)
		a := analyzeScalar(text)
		if simpleKey && a.multiline {
			style = doubleStyle
		}
		if style == plainStyle && (!a.plain || text == "" && simpleKey) {
			style = singleStyle
		}
		if style == singleStyle && !a.single {
			style = doubleStyle
		}
		if style == literalStyle && (!a.block || simpleKey) {
			style = doubleStyle
		}
		writeTag()
		e.nested(true, false, func() { e.scalar(text, style) })
	}
}

// simpleKeyAllowed: whether "key: value" fits, else libyaml writes "? key".
func simpleKeyAllowed(key any) bool {
	tag, v := splitTag(key)
	switch v := v.(type) {
	case []any:
		return len(v) == 0 && len(tag) <= 128
	case *yamlMap:
		return len(v.keys) == 0 && len(tag) <= 128
	}
	text, _ := scalarText(v)
	return !analyzeScalar(text).multiline && len(tag)+len(text) <= 128
}

// scalarText is the text and preferred style serde_yaml gives a scalar.
func scalarText(v any) (string, scalarStyle) {
	switch v := v.(type) {
	case nil:
		return "null", plainStyle
	case bool:
		return strconv.FormatBool(v), plainStyle
	case string:
		if strings.Contains(v, "\n") {
			return v, literalStyle
		}
		if _, ok := infer(v).(string); !ok || digitsButNotNumber(v) {
			return v, singleStyle
		}
		return v, plainStyle
	}
	return numberText(v), plainStyle
}

// numberText is serde_yaml's Display of a number (ryu for floats).
func numberText(v any) string {
	switch v := v.(type) {
	case int64:
		return strconv.FormatInt(v, 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	}
	f := v.(float64)
	switch {
	case math.IsNaN(f):
		return ".nan"
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	}
	sign := ""
	if math.Signbit(f) {
		sign, f = "-", -f
	}
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	exp, _ := strconv.Atoi(exponent)
	point := exp + 1 // digits before the decimal point
	switch {
	case f == 0:
		return sign + "0.0"
	case len(digits) <= point && point <= 16:
		return sign + digits + strings.Repeat("0", point-len(digits)) + ".0"
	case 0 < point && point <= 16:
		return sign + digits[:point] + "." + digits[point:]
	case -5 < point && point <= 0:
		return sign + "0." + strings.Repeat("0", -point) + digits
	}
	return sign + mantissa + "e" + strconv.Itoa(exp)
}

type scalarAnalysis struct{ multiline, plain, single, block bool }

func isBreak(r rune) bool { return r == '\r' || r == '\n' || r == 0x85 || r == 0x2028 || r == 0x2029 }

func isPrintable(r rune) bool {
	return r == '\n' || r >= 0x20 && r <= 0x7E || r >= 0xA0 && r <= 0xD7FF ||
		r >= 0xE000 && r <= 0xFFFD && r != 0xFEFF || r >= 0x10000
}

// analyzeScalar is yaml_emitter_analyze_scalar in block context.
func analyzeScalar(s string) scalarAnalysis {
	if s == "" {
		return scalarAnalysis{plain: true, single: true}
	}
	var indicators, breaks, special, edgeSpace, trailingSpace, breakSpace, spaceBreak, previousSpace, previousBreak bool
	indicators = strings.HasPrefix(s, "---") || strings.HasPrefix(s, "...")
	runes := []rune(s)
	blankAt := func(i int) bool {
		return i >= len(runes) || runes[i] == ' ' || runes[i] == '\t' || runes[i] == 0 || isBreak(runes[i])
	}
	for i, r := range runes {
		switch {
		case i == 0 && strings.ContainsRune("#,[]{}&*!|>'\"%@`", r):
			indicators = true
		case (r == '?' && i == 0 || r == ':' || r == '-' && i == 0) && blankAt(i+1):
			indicators = true
		case r == '#' && i > 0 && blankAt(i-1):
			indicators = true
		}
		if !isPrintable(r) {
			special = true
		}
		switch {
		case r == ' ':
			edgeSpace = edgeSpace || i == 0
			trailingSpace = trailingSpace || i == len(runes)-1
			breakSpace = breakSpace || previousBreak
			previousSpace, previousBreak = true, false
		case isBreak(r):
			breaks = true
			edgeSpace = edgeSpace || i == 0 || i == len(runes)-1
			spaceBreak = spaceBreak || previousSpace
			previousSpace, previousBreak = false, true
		default:
			previousSpace, previousBreak = false, false
		}
	}
	return scalarAnalysis{
		multiline: breaks,
		plain:     !(edgeSpace || trailingSpace || breakSpace || spaceBreak || special || breaks || indicators),
		single:    !(breakSpace || spaceBreak || special),
		block:     !(trailingSpace || spaceBreak || special),
	}
}

func (e *yamlEmitter) scalar(s string, style scalarStyle) {
	switch style {
	case plainStyle:
		if s != "" && !e.whitespace {
			e.put(" ")
		}
		e.put(s)
		e.whitespace, e.indention = false, false
	case singleStyle:
		e.indicator("'", true, false, false)
		broke := false
		for i, r := range s {
			if isBreak(r) {
				if !broke && r == '\n' {
					e.lineBreak('\n')
				}
				e.lineBreak(r)
				e.indention, broke = true, true
				continue
			}
			if broke && r != ' ' {
				e.writeIndent()
			}
			if r == '\'' {
				e.put("'")
			}
			e.put(s[i : i+utf8.RuneLen(r)])
			if r != ' ' {
				e.indention, broke = false, false
			}
		}
		if broke {
			e.writeIndent()
		}
		e.indicator("'", false, false, false)
		e.whitespace, e.indention = false, false
	case doubleStyle:
		e.indicator(`"`, true, false, false)
		for _, r := range s {
			if isPrintable(r) && !isBreak(r) && r != 0xFEFF && r != '"' && r != '\\' {
				e.put(string(r))
				continue
			}
			e.put(`\` + escape(r))
		}
		e.indicator(`"`, false, false, false)
		e.whitespace, e.indention = false, false
	case literalStyle:
		e.indicator("|", true, false, false)
		runes := []rune(s)
		if runes[0] == ' ' || isBreak(runes[0]) {
			e.indicator("2", false, false, false)
		}
		switch n := len(runes); {
		case !isBreak(runes[n-1]):
			e.indicator("-", false, false, false)
		case n == 1 || isBreak(runes[n-2]):
			e.indicator("+", false, false, false)
		}
		e.lineBreak('\n')
		e.indention, e.whitespace = true, true
		broke := true
		for _, r := range runes {
			if isBreak(r) {
				e.lineBreak(r)
				e.indention, broke = true, true
				continue
			}
			if broke {
				e.writeIndent()
			}
			e.put(string(r))
			e.indention, broke = false, false
		}
	}
}

func escape(r rune) string {
	short := map[rune]string{
		0: "0", 7: "a", 8: "b", 9: "t", 10: "n", 11: "v", 12: "f", 13: "r", 27: "e",
		'"': `"`, '\\': `\`, 0x85: "N", 0xA0: "_", 0x2028: "L", 0x2029: "P",
	}
	if s, ok := short[r]; ok {
		return s
	}
	letter, width := "x", 2
	switch {
	case r > 0xFFFF:
		letter, width = "U", 8
	case r > 0xFF:
		letter, width = "u", 4
	}
	hex := strings.ToUpper(strconv.FormatInt(int64(r), 16))
	return letter + strings.Repeat("0", width-len(hex)) + hex
}
