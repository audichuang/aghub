// Package serdeyaml reads and writes YAML the way the Rust CLI does with
// serde_yaml over libyaml: YAML 1.2 scalar types, custom tags, serde_yaml's
// limits and error wording, and libyaml's block style.
package serdeyaml

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/jsonc"
)

// Scalar types.
const (
	Str   = "!!str"
	Int   = "!!int"
	Float = "!!float"
	Bool  = "!!bool"
	Null  = "!!null"
)

// Kind is the shape of a Node.
type Kind int

const (
	Scalar Kind = iota
	Sequence
	Mapping
)

// Node is serde_yaml's Value.
type Node struct {
	Kind Kind
	// Tag is a scalar's type.
	Tag string
	// Custom is a "!local" tag, "" when there is none.
	Custom string
	// Value is a scalar's text in serde_yaml's spelling.
	Value string
	// Content holds sequence items, or mapping keys and values alternating.
	Content []*Node
}

// String is a string node.
func String(s string) *Node { return &Node{Tag: Str, Value: s} }

// Boolean is a bool node.
func Boolean(b bool) *Node { return &Node{Tag: Bool, Value: strconv.FormatBool(b)} }

// NewMapping is an empty mapping.
func NewMapping() *Node { return &Node{Kind: Mapping} }

// pair is the index of the untagged string key in a mapping, -1 when absent.
func pair(m *Node, key string) int {
	if m == nil || m.Kind != Mapping {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := m.Content[i]; k.Kind == Scalar && k.Custom == "" && k.Tag == Str && k.Value == key {
			return i
		}
	}
	return -1
}

// Get is the value under a string key, nil when absent.
func Get(m *Node, key string) *Node {
	if i := pair(m, key); i >= 0 {
		return m.Content[i+1]
	}
	return nil
}

// Set replaces the value under key in place, or appends the pair.
func Set(m *Node, key string, value *Node) {
	if i := pair(m, key); i >= 0 {
		m.Content[i+1] = value
		return
	}
	m.Content = append(m.Content, String(key), value)
}

// Remove drops key as serde_yaml does: the last pair takes its place.
func Remove(m *Node, key string) {
	if i := pair(m, key); i >= 0 {
		last := len(m.Content) - 2
		m.Content[i], m.Content[i+1] = m.Content[last], m.Content[last+1]
		m.Content = m.Content[:last]
	}
}

// ── reading ─────────────────────────────────────────────────────────────────

// Parse reads a single document into a Value; nil for an empty one.
func Parse(content string) (*Node, error) {
	d := NewDecoder(content)
	if len(d.events) == 0 && d.err == nil {
		return nil, nil
	}
	n, err := d.Value("", 0)
	if err == nil {
		err = d.Close()
	}
	if err != nil {
		return nil, err
	}
	return n, nil
}

var errManyDocuments = errors.New("deserializing from YAML containing more than one document is not supported")

// Decoder turns the events of a document into values under serde_yaml's limits.
// Like serde_yaml it reads what precedes a syntax error first, so a wrong value
// there is the error reported.
type Decoder struct {
	// Plain refuses custom tags, as deserializing into anything but a Value
	// does (serde's buffered "flatten" content).
	Plain   bool
	events  []event
	targets map[int]int
	many    bool
	err     error // the syntax error after events
	pos     int
	jumps   int
}

func NewDecoder(content string) *Decoder {
	d := &Decoder{}
	d.events, d.targets, d.many, d.err = parse(content)
	return d
}

// Close is called after the root value, and reports what follows it.
func (d *Decoder) Close() error {
	if d.err == nil && d.many {
		return errManyDocuments
	}
	return d.err
}

const (
	maxDepth = 128
	yamlTag  = "tag:yaml.org,2002:"
)

func (d *Decoder) peek() (event, error) {
	if d.pos < len(d.events) {
		return d.events[d.pos], nil
	}
	return event{}, d.err
}

// jump runs read at the event an alias stands for.
func (d *Decoder) jump(alias event, read func() error) error {
	if d.jumps++; d.jumps > len(d.events)*100 {
		return errors.New("repetition limit exceeded")
	}
	back := d.pos
	d.pos = d.targets[alias.anchor]
	err := read()
	d.pos = back
	return err
}

// Struct reads the root as serde reads a struct: its keys are scalars, passed
// to field, which reads the value.
func (d *Decoder) Struct(field func(key string) error) error {
	if len(d.events) == 0 && d.err == nil {
		return nil
	}
	root, err := d.peek()
	if err != nil {
		return err
	}
	d.pos++
	switch {
	case root.kind == scalarEvent && root.plain && root.value == "":
		return d.Close()
	case root.kind != mappingStartEvent:
		return errNotScalarOrMapping
	}
	for {
		e, err := d.peek()
		if err != nil {
			return err
		}
		if e.kind == mappingEndEvent {
			return d.Close()
		}
		key, err := d.Text()
		if err != nil {
			return err
		}
		if err := field(key); err != nil {
			return err
		}
	}
}

// The callers of Struct and Text only need to know that they failed.
var errNotScalarOrMapping = errors.New("invalid type")

// Text reads any scalar as its text, whatever its tag.
func (d *Decoder) Text() (text string, err error) {
	e, err := d.peek()
	if err != nil {
		return "", err
	}
	d.pos++
	switch e.kind {
	case aliasEvent:
		err = d.jump(e, func() (err error) {
			text, err = d.Text()
			return err
		})
		return text, err
	case scalarEvent:
		return e.value, nil
	}
	return "", errNotScalarOrMapping
}

// OptionalText is Text, or nil for a plain null. A value tagged "!!null" has to
// be one, and any other tag makes it a value.
func (d *Decoder) OptionalText() (text *string, err error) {
	e, err := d.peek()
	if err != nil {
		return nil, err
	}
	if e.kind == aliasEvent {
		d.pos++
		err = d.jump(e, func() (err error) {
			text, err = d.OptionalText()
			return err
		})
		return text, err
	}
	if e.kind == scalarEvent && e.plain {
		tag, _ := resolve(e.value)
		null := tag == Null && (e.value != "" || e.tag == nil)
		if e.tag != nil && *e.tag == yamlTag+"null" && !null {
			return nil, errNotScalarOrMapping
		}
		if null && (e.tag == nil || *e.tag == yamlTag+"null") {
			d.pos++
			return nil, nil
		}
	}
	s, err := d.Text()
	return &s, err
}

// customTag is serde_yaml's name for a "!local" tag, "!" for the non-specific
// one and "" for any other.
func customTag(tag *string) string {
	if tag == nil || !strings.HasPrefix(*tag, "!") || !utf8.ValidString(*tag) {
		return ""
	}
	name := *tag
	for range 2 { // serde_yaml strips one on reading and one on writing
		if len(name) > 1 {
			name = strings.TrimPrefix(name, "!")
		}
	}
	if name == "!" {
		return name
	}
	return "!" + name
}

// Value reads the next value; path is serde_yaml's name for it ("" for the root,
// "." for an alias at the root) and depth the number of collections already
// around it.
func (d *Decoder) Value(path string, depth int) (*Node, error) {
	e, err := d.peek()
	if err != nil {
		return nil, err
	}
	d.pos++
	fail := func(format string, args ...any) error {
		message := fmt.Sprintf(format, args...)
		if path != "" && path != "." {
			message = path + ": " + message
		}
		return errors.New(message + e.mark.at())
	}
	if e.kind == aliasEvent {
		var n *Node
		err := d.jump(e, func() (err error) {
			n, err = d.Value(cmp.Or(path, "."), depth)
			return err
		})
		return n, err
	}
	out := &Node{Custom: customTag(e.tag)}
	if out.Custom != "" && d.Plain {
		return nil, fail("untagged and internally tagged enums do not support enum input")
	}
	if e.kind == scalarEvent {
		out.Tag, out.Value = Str, e.value
		switch {
		case e.tag != nil && strings.HasPrefix(*e.tag, yamlTag):
			ok, expected := false, ""
			switch "!!" + strings.TrimPrefix(*e.tag, yamlTag) {
			case Bool:
				out.Tag, out.Value = resolve(e.value)
				ok, expected = out.Tag == Bool, "a boolean"
			case Int:
				var wide string
				if out.Value, wide, ok = integer(e.value); wide != "" {
					return nil, fail("invalid type: integer `%s` as %s, expected any YAML value", out.Value, wide)
				}
				out.Tag, expected = Int, "an integer"
			case Float:
				var f float64
				f, ok = float(e.value)
				out.Tag, out.Value, expected = Float, formatFloat(f), "a float"
			case Null:
				out.Tag, out.Value = resolve(e.value)
				ok, expected = out.Tag == Null && e.value != "", "null"
			}
			if expected != "" && !ok {
				return nil, fail("invalid value: string %s, expected %s", jsonc.Quote(e.value), expected)
			}
		case e.plain && (e.tag == nil || strings.HasPrefix(*e.tag, "!")):
			if value, wide, _ := integer(e.value); wide != "" {
				return nil, fail("invalid type: integer `%s` as %s, expected any YAML value", value, wide)
			}
			out.Tag, out.Value = resolve(e.value)
		}
		return out, nil
	}
	if depth >= maxDepth {
		return nil, errors.New("recursion limit exceeded" + e.mark.at())
	}
	if e.kind == sequenceStartEvent {
		out.Kind = Sequence
		for i := 0; ; i++ {
			next, err := d.peek()
			if err != nil {
				return nil, err
			}
			if next.kind == sequenceEndEvent {
				d.pos++
				return out, nil
			}
			item, err := d.Value(fmt.Sprintf("%s[%d]", cmp.Or(path, "."), i), depth+1)
			if err != nil {
				return nil, err
			}
			out.Content = append(out.Content, item)
		}
	}
	out.Kind = Mapping
	seen := map[string]*Node{}
	for {
		next, err := d.peek()
		if err != nil {
			return nil, err
		}
		if next.kind == mappingEndEvent {
			d.pos++
			return out, nil
		}
		key, err := d.Value(path, depth+1)
		if err != nil {
			return nil, err
		}
		id := key.identity()
		if first := seen[id]; first != nil { // 0.0 and -0.0 are equal but not alike
			return nil, fail("duplicate entry %s", first.describeKey())
		}
		seen[id] = key
		step := "?"
		if next.kind == scalarEvent {
			step = next.value
		}
		if path != "" {
			step = path + "." + step
		}
		value, err := d.Value(step, depth+1)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, key, value)
	}
}

// identity is equal for equal Values; a mapping's order does not matter.
func (n *Node) identity() string {
	parts := make([]string, len(n.Content))
	for i, c := range n.Content {
		parts[i] = c.identity()
	}
	if n.Kind == Mapping {
		pairs := make([]string, len(parts)/2)
		for i := range pairs {
			pairs[i] = parts[2*i] + parts[2*i+1]
		}
		slices.Sort(pairs)
		parts = pairs
	}
	value := n.Value
	if n.Tag == Float && value == "-0.0" {
		value = "0.0"
	}
	// Lengths, not quoting, keep the parts apart: quotes in quotes grow
	// exponentially with the nesting.
	return fmt.Sprintf("%d %d:%s %s %d:%s %d%s", n.Kind, len(n.Custom), n.Custom, n.Tag,
		len(value), value, len(parts), strings.Join(parts, ""))
}

func (n *Node) describeKey() string {
	switch {
	case n.Custom != "" || n.Kind != Scalar:
		return "in YAML map"
	case n.Tag == Null:
		return "with null key"
	case n.Tag == Bool:
		return "with key `" + n.Value + "`"
	case n.Tag == Str:
		return "with key " + jsonc.Quote(n.Value)
	}
	return "with key " + n.Value
}

// digitsButNotNumber is a leading zero followed by digits, which stays a string.
func digitsButNotNumber(s string) bool {
	if s != "" && (s[0] == '-' || s[0] == '+') {
		s = s[1:]
	}
	return len(s) > 1 && s[0] == '0' && strings.Trim(s[1:], "0123456789") == ""
}

// resolve types a plain scalar.
func resolve(s string) (tag, value string) {
	switch s {
	case "", "null", "Null", "NULL", "~":
		return Null, "null"
	case "true", "True", "TRUE":
		return Bool, "true"
	case "false", "False", "FALSE":
		return Bool, "false"
	}
	if v, _, ok := integer(s); ok {
		return Int, v
	}
	if !digitsButNotNumber(s) {
		if f, ok := float(s); ok {
			return Float, formatFloat(f)
		}
	}
	return Str, s
}

func formatFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return ".nan"
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	}
	// serde_yaml writes exponents without "+", serde_json with it.
	return strings.Replace(jsonc.FormatFloat(f), "e+", "e", 1)
}

// integer reads s in decimal spelling; wide names the 128-bit type serde_yaml
// would need, which no Value can hold.
func integer(s string) (value, wide string, ok bool) {
	negative := strings.HasPrefix(s, "-")
	rest := s
	if negative || strings.HasPrefix(s, "+") {
		rest = s[1:]
	}
	if rest == "" || rest[0] == '-' || rest[0] == '+' {
		return "", "", false
	}
	base := 10
	for prefix, b := range map[string]int{"0x": 16, "0o": 8, "0b": 2} {
		if digits, ok := strings.CutPrefix(rest, prefix); ok {
			rest, base = digits, b
			break
		}
	}
	if base == 10 && digitsButNotNumber(s) || rest == "" || rest[0] == '-' || rest[0] == '+' {
		return "", "", false
	}
	n, ok := new(big.Int).SetString(rest, base)
	if !ok {
		return "", "", false
	}
	if negative {
		n.Neg(n)
		switch {
		case n.IsInt64():
		case n.Cmp(new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 127))) >= 0:
			wide = "i128"
		default:
			return "", "", false
		}
	} else if !n.IsUint64() {
		if n.BitLen() > 128 {
			return "", "", false
		}
		wide = "u128"
	}
	return n.String(), wide, true
}

func float(s string) (float64, bool) {
	rest := s
	if after, ok := strings.CutPrefix(s, "+"); ok {
		if after == "" || after[0] == '-' || after[0] == '+' {
			return 0, false
		}
		rest = after
	}
	switch rest {
	case ".inf", ".Inf", ".INF":
		return math.Inf(1), true
	}
	switch s {
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1), true
	case ".nan", ".NaN", ".NAN":
		return math.NaN(), true
	}
	// Rust's float grammar has no hex, underscores or words but these.
	if strings.Trim(rest, "0123456789.eE+-") != "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(rest, 64)
	return f, err == nil && !math.IsInf(f, 0)
}

// ── writing ─────────────────────────────────────────────────────────────────

type emitter struct {
	strings.Builder
	column                int
	whitespace, indention bool
}

func (e *emitter) put(s string) {
	e.WriteString(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		e.column = len([]rune(s[i+1:]))
	} else {
		e.column += len([]rune(s))
	}
}

func (e *emitter) indent(to int) {
	to = max(to, 0)
	if !e.indention || e.column > to || e.column == to && !e.whitespace {
		e.put("\n")
	}
	if e.column < to {
		e.put(strings.Repeat(" ", to-e.column))
	}
	e.whitespace, e.indention = true, true
}

func (e *emitter) indicator(s string, needSpace, isSpace, isIndention bool) {
	if needSpace && !e.whitespace {
		e.put(" ")
	}
	e.put(s)
	e.whitespace = isSpace
	e.indention = e.indention && isIndention
}

// Marshal is serde_yaml::to_string.
func Marshal(n *Node) (string, error) {
	if unwritable(n) {
		return "", errors.New("expected SCALAR, SEQUENCE-START, MAPPING-START, or ALIAS")
	}
	e := &emitter{whitespace: true, indention: true}
	e.node(n, -1, itemContext)
	e.indent(0)
	return e.String(), nil
}

// unwritable reports what serde_yaml reads but fails to write: it takes an
// untagged one-entry mapping for a possible tag, and loses its start when the
// key is a tagged value or a one-entry mapping itself.
func unwritable(n *Node) bool {
	if n.Kind == Mapping && n.Custom == "" && len(n.Content) == 2 {
		if key := n.Content[0]; key.Custom != "" || key.Kind == Mapping && len(key.Content) == 2 {
			return true
		}
	}
	return slices.ContainsFunc(n.Content, unwritable)
}

// writtenTag is libyaml's spelling of a local tag.
func writtenTag(tag string) string {
	if tag == "!" {
		return "!<%21>" // libyaml escapes a tag without a handle in full
	}
	var b strings.Builder
	b.WriteByte('!')
	for _, c := range []byte(tag[1:]) {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || strings.IndexByte("_-;/?:@&=+$,.~*'()[]", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// inlineKey is whether libyaml writes a key as "key:" rather than "? key".
func inlineKey(n *Node) bool {
	if n.Kind == Scalar {
		return !strings.ContainsFunc(n.Value, isBreak) && len(n.Custom)+len(n.Value) <= 128
	}
	return len(n.Content) == 0 && len(n.Custom) <= 128
}

type context int

const (
	itemContext context = iota
	mappingContext
	keyContext
)

func (e *emitter) node(n *Node, indent int, ctx context) {
	if n.Custom != "" {
		e.indicator(writtenTag(n.Custom), true, false, false)
	}
	child := 0
	if indent >= 0 {
		child = indent + 2
	}
	switch {
	case n.Kind == Mapping && len(n.Content) == 0:
		e.indicator("{", true, true, false)
		e.indicator("}", false, false, false)
	case n.Kind == Sequence && len(n.Content) == 0:
		e.indicator("[", true, true, false)
		e.indicator("]", false, false, false)
	case n.Kind == Mapping:
		for i := 0; i+1 < len(n.Content); i += 2 {
			e.indent(child)
			if key := n.Content[i]; inlineKey(key) {
				e.node(key, child, keyContext)
				e.indicator(":", false, false, false)
			} else {
				e.indicator("?", true, false, true)
				e.node(key, child, mappingContext)
				e.indent(child)
				e.indicator(":", true, false, true)
			}
			e.node(n.Content[i+1], child, mappingContext)
		}
	case n.Kind == Sequence:
		if ctx != itemContext && !e.indention && indent >= 0 {
			child = indent
		}
		for _, item := range n.Content {
			e.indent(child)
			e.indicator("-", true, false, true)
			e.node(item, child, itemContext)
		}
	default:
		e.scalar(n, indent, ctx == keyContext)
	}
}

func isBreak(c rune) bool { return c == '\r' || c == '\n' || c == 0x85 || c == 0x2028 || c == 0x2029 }

func printable(c rune) bool {
	return c == '\n' || c >= 0x20 && c <= 0x7e ||
		c >= 0xa0 && c <= 0xd7ff || c >= 0xe000 && c <= 0xfffd && c != 0xfeff || c >= 0x10000
}

// analyze says which styles libyaml allows for a scalar outside flow context.
func analyze(s string) (plain, single, block bool) {
	if s == "" {
		return true, true, false
	}
	r := []rune(s)
	blank := func(i int) bool { return i >= len(r) || r[i] == ' ' || r[i] == '\t' || isBreak(r[i]) }
	indicators := strings.HasPrefix(s, "---") || strings.HasPrefix(s, "...")
	var breaks, special, breakSpace, spaceBreak, prevSpace, prevBreak bool
	for i, c := range r {
		switch {
		case i == 0 && strings.ContainsRune("#,[]{}&*!|>'\"%@`", c):
			indicators = true
		case i == 0 && (c == '?' || c == ':' || c == '-') && blank(1):
			indicators = true
		case i > 0 && c == ':' && blank(i+1):
			indicators = true
		case i > 0 && c == '#' && blank(i-1):
			indicators = true
		}
		if !printable(c) {
			special = true
		}
		breaks = breaks || isBreak(c)
		switch {
		case c == ' ':
			breakSpace = breakSpace || prevBreak
			prevSpace, prevBreak = true, false
		case isBreak(c):
			spaceBreak = spaceBreak || prevSpace
			prevSpace, prevBreak = false, true
		default:
			prevSpace, prevBreak = false, false
		}
	}
	first, last := r[0], r[len(r)-1]
	edge := first == ' ' || isBreak(first) || last == ' ' || isBreak(last)
	plain = !(edge || breakSpace || spaceBreak || special || breaks || indicators)
	single = !(breakSpace || spaceBreak || special)
	block = !(last == ' ' || spaceBreak || special)
	return plain, single, block
}

type style int

const (
	plainStyle style = iota
	singleStyle
	doubleStyle
	literalStyle
)

func (e *emitter) scalar(n *Node, indent int, key bool) {
	want := plainStyle
	if n.Tag == Str {
		tag, _ := resolve(n.Value)
		switch {
		case strings.Contains(n.Value, "\n"):
			want = literalStyle
		case tag != Str || digitsButNotNumber(n.Value):
			want = singleStyle
		}
	}
	plain, single, block := analyze(n.Value)
	if want == plainStyle && (!plain || n.Value == "" && key) {
		want = singleStyle
	}
	if want == singleStyle && !single || want == literalStyle && (!block || key) {
		want = doubleStyle
	}
	switch want {
	case plainStyle:
		if n.Value != "" && !e.whitespace {
			e.put(" ")
		}
		e.put(n.Value)
		e.whitespace, e.indention = false, false
	case singleStyle:
		e.indicator("'", true, false, false)
		e.quoted(n.Value, max(indent, 0)+2)
		e.indicator("'", false, false, false)
	case doubleStyle:
		e.indicator(`"`, true, false, false)
		e.put(escapeDouble(n.Value))
		e.indicator(`"`, false, false, false)
	case literalStyle:
		e.literal(n.Value, max(indent, 0)+2)
	}
}

// quoted writes the body of a single-quoted scalar. A line break other than
// "\n" (U+2028, say) is followed by the continuation indent.
func (e *emitter) quoted(s string, indent int) {
	breaks := false
	for _, c := range s {
		if isBreak(c) {
			if !breaks && c == '\n' {
				e.put("\n")
			}
			e.lineBreak(c)
			e.indention, breaks = true, true
			continue
		}
		if breaks {
			e.indent(indent)
		}
		if c == '\'' {
			e.put("'")
		}
		e.put(string(c))
		e.indention, breaks = false, false
	}
	if breaks {
		e.indent(indent)
	}
}

func (e *emitter) lineBreak(c rune) {
	e.put(string(c))
	if c != '\n' {
		e.column = 0
	}
}

func escapeDouble(s string) string {
	short := map[rune]string{
		0: "0", 7: "a", 8: "b", 9: "t", 10: "n", 11: "v", 12: "f", 13: "r", 27: "e",
		'"': `"`, '\\': `\`, 0x85: "N", 0xa0: "_", 0x2028: "L", 0x2029: "P",
	}
	var b strings.Builder
	for _, c := range s {
		switch {
		case printable(c) && !isBreak(c) && c != '"' && c != '\\':
			b.WriteRune(c)
		case short[c] != "":
			b.WriteString(`\` + short[c])
		case c <= 0xff:
			fmt.Fprintf(&b, `\x%02X`, c)
		case c <= 0xffff:
			fmt.Fprintf(&b, `\u%04X`, c)
		default:
			fmt.Fprintf(&b, `\U%08X`, c)
		}
	}
	return b.String()
}

func (e *emitter) literal(s string, indent int) {
	e.indicator("|", true, false, false)
	r := []rune(s)
	if r[0] == ' ' || isBreak(r[0]) {
		e.indicator("2", false, false, false)
	}
	switch last := len(r) - 1; {
	case !isBreak(r[last]):
		e.indicator("-", false, false, false)
	case last == 0 || isBreak(r[last-1]):
		e.indicator("+", false, false, false)
	}
	e.put("\n")
	e.whitespace, e.indention = true, true
	breaks := true
	for _, c := range r {
		if isBreak(c) {
			e.lineBreak(c)
			e.indention, breaks = true, true
			continue
		}
		if breaks {
			e.indent(indent)
		}
		e.put(string(c))
		e.indention, breaks = false, false
	}
}
