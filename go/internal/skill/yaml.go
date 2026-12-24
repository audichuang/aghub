package skill

// serde_yaml 0.9: the same typing, limits and error messages, over the events of
// the libyaml port in package libyaml.

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/libyaml"
	"github.com/audichuang/aghub/go/internal/skill/unidata"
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

type yamlBuilder struct {
	events []libyaml.Event
	err    error // what ended the events early
	jumps  int
}

// decodeYAML is serde_yaml::from_str::<Value>.
func decodeYAML(text string) (any, error) {
	events, loadErr, more := libyaml.Load(text)
	if len(events) == 0 && loadErr == nil {
		return nil, nil
	}
	b := &yamlBuilder{events: events, err: loadErr}
	pos := 0
	v, err := b.build(&pos, yamlPath{root: true}, 128, false)
	switch {
	case err != nil:
		return nil, invalidYAML(err.Error())
	case loadErr != nil:
		return nil, invalidYAML(loadErr.Error())
	case more:
		return nil, invalidYAML("deserializing from YAML containing more than one document is not supported")
	}
	return v, nil
}

func nodeError(ev libyaml.Event, path yamlPath, message string) error {
	if path.text != "" {
		message = path.text + ": " + message
	}
	return errors.New(message + ev.Mark.String())
}

// ended reports whether the next event is kind, and consumes it if so.
func (b *yamlBuilder) ended(pos *int, kind libyaml.EventKind) (bool, error) {
	if *pos >= len(b.events) {
		return false, b.err
	}
	if b.events[*pos].Kind != kind {
		return false, nil
	}
	*pos++
	return true, nil
}

// build deserializes the node at *pos and moves past it. depth is how many more
// collections may nest; tagged means the node's own local tag has already been
// consumed.
func (b *yamlBuilder) build(pos *int, path yamlPath, depth int, tagged bool) (any, error) {
	if *pos >= len(b.events) {
		return nil, b.err
	}
	ev := b.events[*pos]
	*pos++
	if ev.Kind == libyaml.Alias {
		if b.jumps++; b.jumps > len(b.events)*100 {
			return nil, errors.New("repetition limit exceeded")
		}
		path.root = false
		return b.build(&ev.Target, path, depth, false)
	}
	if strings.HasPrefix(ev.Tag, "!") && utf8.ValidString(ev.Tag) && !tagged {
		*pos--
		v, err := b.build(pos, path, depth, true)
		tag := ev.Tag
		if tag != "!" {
			tag = tag[1:]
		}
		return yamlTag{tag, v}, err
	}
	if ev.Kind == libyaml.Scalar {
		return buildScalar(ev, path, tagged)
	}
	if depth == 0 {
		return nil, errors.New("recursion limit exceeded" + ev.Mark.String())
	}
	if ev.Kind == libyaml.SequenceStart {
		list := []any{}
		for {
			if end, err := b.ended(pos, libyaml.SequenceEnd); end || err != nil {
				return list, err
			}
			v, err := b.build(pos, yamlPath{text: path.String() + "[" + strconv.Itoa(len(list)) + "]"}, depth-1, false)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
	}
	m := &yamlMap{}
	seen := map[string]bool{}
	for {
		if end, err := b.ended(pos, libyaml.MappingEnd); end || err != nil {
			return m, err
		}
		name := "?"
		if first := b.events[*pos]; first.Kind == libyaml.Scalar {
			name = first.Value
		}
		key, err := b.build(pos, path, depth-1, false)
		if err != nil {
			return nil, err
		}
		id := identity(key)
		if seen[id] {
			return nil, nodeError(ev, path, "duplicate entry "+describeKey(key))
		}
		seen[id] = true
		value, err := b.build(pos, path.key(name), depth-1, false)
		if err != nil {
			return nil, err
		}
		m.keys, m.values = append(m.keys, key), append(m.values, value)
	}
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
			if unidata.NeedsEscape(r) {
				fmt.Fprintf(&out, `\u{%x}`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

func buildScalar(ev libyaml.Event, path yamlPath, tagConsumed bool) (any, error) {
	wrong := func(expected string) (any, error) {
		return nil, nodeError(ev, path, "invalid value: string "+rustQuote(ev.Value)+", expected "+expected)
	}
	const core = "tag:yaml.org,2002:"
	tag := ""
	if ev.Tagged && !tagConsumed {
		tag = ev.Tag
	}
	var v any
	switch {
	case tag == core+"bool":
		b, ok := parseBool(ev.Value)
		if !ok {
			return wrong("a boolean")
		}
		return b, nil
	case tag == core+"int":
		if v = parseInt(ev.Value); v == nil {
			return wrong("an integer")
		}
	case tag == core+"float":
		f, ok := parseFloat(ev.Value)
		if !ok {
			return wrong("a float")
		}
		return f, nil
	case tag == core+"null":
		if !isNullWord(ev.Value) {
			return wrong("null")
		}
		return nil, nil
	case ev.Plain && (!ev.Tagged || tagConsumed || strings.HasPrefix(tag, "!")):
		v = infer(ev.Value)
	default:
		return ev.Value, nil
	}
	if huge, ok := v.(hugeInt); ok {
		return nil, nodeError(ev, path, "invalid type: integer `"+huge.text+"` as "+huge.kind+", expected any YAML value")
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
