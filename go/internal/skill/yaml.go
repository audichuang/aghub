package skill

// serde_yaml 0.9 (over unsafe-libyaml) on top of go-yaml's node tree: the same
// typing, limits and error messages. go-yaml is also a libyaml port, but keeps
// the column and context of a syntax error private, hence the reflect reads;
// TestYAMLErrors fails if an upgrade renames those fields.

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// A decoded value is nil, bool, int64 (negative integers), uint64, float64,
// string, []any, *yamlMap or yamlTag.
type yamlMap struct{ keys, values []any }

// yamlTag is a value under a local "!tag"; tag has the "!" removed unless it is
// the whole tag.
type yamlTag struct {
	tag   string
	value any
}

func untag(v any) any {
	for {
		t, ok := v.(yamlTag)
		if !ok {
			return v
		}
		v = t.value
	}
}

// yamlPath is where an error happened, as serde_yaml prints it.
type yamlPath struct {
	text string // "" at the root
	root bool
}

func (p yamlPath) String() string {
	if p.text == "" {
		return "."
	}
	return p.text
}

func (p yamlPath) key(name string) yamlPath {
	if p.root {
		return yamlPath{text: name}
	}
	return yamlPath{text: p.String() + "." + name}
}

type yamlBuilder struct{ jumps, events int }

// decodeYAML is serde_yaml::from_str::<Value>.
func decodeYAML(text string) (any, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	var doc, second yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, syntaxError(dec, err)
	}
	var v any
	if len(doc.Content) > 0 {
		b := &yamlBuilder{events: countEvents(doc.Content[0])}
		var err error
		if v, err = b.build(doc.Content[0], yamlPath{root: true}, 128, false); err != nil {
			return nil, err
		}
	}
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		return nil, invalidYAML("deserializing from YAML containing more than one document is not supported")
	}
	return v, nil
}

func countEvents(n *yaml.Node) int {
	count := 1
	if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
		count = 2
		for _, child := range n.Content {
			count += countEvents(child)
		}
	}
	return count
}

// markText is libyaml's zero-based mark as serde_yaml appends it.
func markText(line, column int) string {
	if line == 0 && column == 0 {
		return ""
	}
	return fmt.Sprintf(" at line %d column %d", line+1, column+1)
}

func syntaxError(dec *yaml.Decoder, err error) error {
	outer := reflect.ValueOf(dec).Elem().FieldByName("parser").Elem()
	p := outer.FieldByName("parser")
	mark := func(v reflect.Value) (int, int) {
		return int(v.FieldByName("line").Int()), int(v.FieldByName("column").Int())
	}
	if p.FieldByName("error").Int() == 0 { // the composer, not the parser
		if strings.Contains(err.Error(), "unknown anchor") {
			return invalidYAML("unknown anchor" + markText(mark(outer.FieldByName("event").FieldByName("start_mark"))))
		}
		return invalidYAML(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	// go-yaml's one typo against libyaml.
	message := strings.Replace(p.FieldByName("problem").String(), "hexdecimal", "hexadecimal", 1)
	line, column := mark(p.FieldByName("problem_mark"))
	if at := markText(line, column); at != "" {
		message += at
	} else if offset := p.FieldByName("problem_offset").Int(); offset != 0 {
		message += " at position " + strconv.FormatInt(offset, 10)
	}
	if context := p.FieldByName("context").String(); context != "" {
		message += ", " + context
		if l, c := mark(p.FieldByName("context_mark")); l != line || c != column {
			message += markText(l, c)
		}
	}
	return invalidYAML(message)
}

func nodeError(n *yaml.Node, path yamlPath, message string) error {
	if path.text != "" {
		message = path.text + ": " + message
	}
	return invalidYAML(message + markText(n.Line-1, n.Column-1))
}

// build deserializes n. depth is how many more collections may nest; tagged
// means n's own local tag has already been consumed.
func (b *yamlBuilder) build(n *yaml.Node, path yamlPath, depth int, tagged bool) (any, error) {
	if n.Kind == yaml.AliasNode {
		if b.jumps++; b.jumps > b.events*100 {
			return nil, invalidYAML("repetition limit exceeded")
		}
		path.root = false
		return b.build(n.Alias, path, depth, false)
	}
	tag := ""
	if n.Style&yaml.TaggedStyle != 0 {
		tag = n.Tag
	}
	local := strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!")
	if local && !tagged {
		v, err := b.build(n, path, depth, true)
		if tag != "!" {
			tag = tag[1:]
		}
		return yamlTag{tag, v}, err
	}
	if n.Kind == yaml.ScalarNode {
		return buildScalar(n, path, tag, local)
	}
	if depth == 0 {
		return nil, invalidYAML("recursion limit exceeded" + markText(n.Line-1, n.Column-1))
	}
	if n.Kind == yaml.SequenceNode {
		list := []any{}
		for i, child := range n.Content {
			v, err := b.build(child, yamlPath{text: path.String() + "[" + strconv.Itoa(i) + "]"}, depth-1, false)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	}
	m := &yamlMap{}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, err := b.build(n.Content[i], path, depth-1, false)
		if err != nil {
			return nil, err
		}
		if id := identity(key); seen[id] {
			return nil, nodeError(n, path, "duplicate entry "+describeKey(key))
		} else {
			seen[id] = true
		}
		name := "?"
		if n.Content[i].Kind == yaml.ScalarNode {
			name = n.Content[i].Value
		}
		value, err := b.build(n.Content[i+1], path.key(name), depth-1, false)
		if err != nil {
			return nil, err
		}
		m.keys, m.values = append(m.keys, key), append(m.values, value)
	}
	return m, nil
}

// identity is equal for two values exactly when serde_yaml calls them equal.
func identity(v any) string {
	switch v := v.(type) {
	case float64:
		if v == 0 {
			v = 0 // -0.0
		}
		return "f" + strconv.FormatFloat(v, 'g', -1, 64)
	case string:
		return "s" + strconv.Quote(v)
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = identity(item)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case *yamlMap:
		parts := make([]string, len(v.keys))
		for i := range v.keys {
			parts[i] = identity(v.keys[i]) + ":" + identity(v.values[i])
		}
		slices.Sort(parts)
		return "{" + strings.Join(parts, ",") + "}"
	case yamlTag:
		return "!" + strconv.Quote(v.tag) + identity(v.value)
	}
	return fmt.Sprintf("%T%v", v, v)
}

func describeKey(key any) string {
	switch k := key.(type) {
	case nil:
		return "with null key"
	case bool:
		return fmt.Sprintf("with key `%t`", k)
	case int64, uint64, float64:
		return "with key " + numberText(k)
	case string:
		return "with key " + rustQuote(k)
	}
	return "in YAML map"
}

// rustQuote is Rust's {:?} of a str.
func rustQuote(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\t':
			out.WriteString(`\t`)
		case '\r':
			out.WriteString(`\r`)
		case '\n':
			out.WriteString(`\n`)
		case 0:
			out.WriteString(`\0`)
		default:
			if unicode.IsPrint(r) && !unicode.Is(unicode.Mn, r) {
				out.WriteRune(r)
			} else {
				fmt.Fprintf(&out, `\u{%x}`, r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

func buildScalar(n *yaml.Node, path yamlPath, tag string, local bool) (any, error) {
	const notPlain = yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
	wrong := func(expected string) (any, error) {
		return nil, nodeError(n, path, "invalid value: string "+rustQuote(n.Value)+", expected "+expected)
	}
	var v any
	switch {
	case tag == "!!bool":
		b, ok := parseBool(n.Value)
		if !ok {
			return wrong("a boolean")
		}
		return b, nil
	case tag == "!!int":
		if v = parseInt(n.Value); v == nil {
			return wrong("an integer")
		}
	case tag == "!!float":
		f, ok := parseFloat(n.Value)
		if !ok {
			return wrong("a float")
		}
		return f, nil
	case tag == "!!null":
		if !isNullWord(n.Value) {
			return wrong("null")
		}
		return nil, nil
	case (tag == "" || local) && n.Style&notPlain == 0:
		v = infer(n.Value)
	default:
		return n.Value, nil
	}
	if huge, ok := v.(hugeInt); ok {
		return nil, nodeError(n, path, "invalid type: integer `"+huge.text+"` as "+huge.kind+", expected any YAML value")
	}
	return v, nil
}

// hugeInt is an integer past 64 bits, which serde_yaml's Value refuses.
type hugeInt struct{ text, kind string }

func isNullWord(v string) bool { return v == "null" || v == "Null" || v == "NULL" || v == "~" }

func parseBool(v string) (bool, bool) {
	switch v {
	case "true", "True", "TRUE":
		return true, true
	case "false", "False", "FALSE":
		return false, true
	}
	return false, false
}

// infer types an untagged plain scalar.
func infer(v string) any {
	if v == "" || isNullWord(v) {
		return nil
	}
	if b, ok := parseBool(v); ok {
		return b
	}
	if n := parseInt(v); n != nil {
		return n
	}
	if !digitsButNotNumber(v) {
		if f, ok := parseFloat(v); ok {
			return f
		}
	}
	return v
}

// digitsButNotNumber: leading zeros make a string (YAML 1.2).
func digitsButNotNumber(v string) bool {
	if v != "" && (v[0] == '-' || v[0] == '+') {
		v = v[1:]
	}
	return len(v) > 1 && v[0] == '0' && strings.Trim(v, "0123456789") == ""
}

// parseInt returns a uint64, a negative int64, a hugeInt or nil.
func parseInt(v string) any {
	rest := strings.TrimPrefix(v, "+")
	negative := len(rest) == len(v) && strings.HasPrefix(rest, "-")
	if negative {
		rest = rest[1:]
	}
	base := 10
	for _, p := range []struct {
		prefix string
		base   int
	}{{"0x", 16}, {"0o", 8}, {"0b", 2}} {
		if digits, ok := strings.CutPrefix(rest, p.prefix); ok {
			rest, base = digits, p.base
			break
		}
	}
	if base == 10 && digitsButNotNumber(v) || rest == "" || rest[0] == '+' || rest[0] == '-' {
		return nil
	}
	n, ok := new(big.Int).SetString(rest, base)
	if !ok {
		return nil
	}
	if negative {
		n.Neg(n)
	}
	switch {
	case n.Sign() >= 0 && n.IsUint64(): // "-0" is the integer 0, not -0.0
		return n.Uint64()
	case n.Sign() < 0 && n.IsInt64():
		return n.Int64()
	case !negative && n.BitLen() <= 128:
		return hugeInt{n.String(), "u128"}
	case negative && (n.BitLen() <= 127 || n.BitLen() == 128 && n.TrailingZeroBits() == 127):
		return hugeInt{n.String(), "i128"}
	}
	return nil
}

func parseFloat(v string) (float64, bool) {
	unsigned := strings.TrimPrefix(v, "+")
	if len(unsigned) != len(v) && unsigned != "" && (unsigned[0] == '+' || unsigned[0] == '-') {
		return 0, false
	}
	switch unsigned {
	case ".inf", ".Inf", ".INF":
		return math.Inf(1), true
	}
	switch v {
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1), true
	case ".nan", ".NaN", ".NAN":
		return math.NaN(), true
	}
	// Go also reads "inf", "nan", "0x1p3" and "1_0", which Rust does not.
	if strings.Trim(unsigned, "0123456789.eE+-") != "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(unsigned, 64)
	return f, err == nil
}
