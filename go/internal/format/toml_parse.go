package format

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The reader of the Rust toml 1.x crates (toml_parser lexer and grammar, toml
// document builder), ported because its error text reaches the user verbatim.
// Only the first error is reported, and every grammar error outranks every
// decoding or duplicate-key error, so parsing runs before building.

// DecodeTOML parses a document into map[string]any, []any, string, bool, int64,
// float64 and tomlDatetime values.
func DecodeTOML(content string) (out map[string]any, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(tomlError)
			if !ok {
				panic(r)
			}
			err = errors.New(e.render(content))
		}
	}()
	p := &tomlParser{src: content, toks: lexTOML(content)}
	p.document()
	return convertTOML(p.build()).(map[string]any), nil
}

type tomlError struct {
	msg        string
	start, end int // start < 0: no position
}

func failTOML(msg string, start, end int) { panic(tomlError{msg, start, end}) }

func (e tomlError) render(input string) string {
	if e.start < 0 {
		return e.msg + "\n"
	}
	index := min(e.start, len(input)-1)
	lineStart := strings.LastIndexByte(input[:index], '\n') + 1
	line := strings.Count(input[:lineStart], "\n")
	column := index - lineStart
	if part := input[lineStart : index+1]; utf8.ValidString(part) {
		column = utf8.RuneCountInString(part) - 1
	}
	column += e.start - index
	content := strings.Split(input, "\n")[line]
	carets := max(1, min(e.end-e.start, len(content)-column))
	num := strconv.Itoa(line + 1)
	gutter := strings.Repeat(" ", len(num)+1)
	return fmt.Sprintf("TOML parse error at line %s, column %d\n%s|\n%s | %s\n%s|%s%s\n%s\n",
		num, column+1, gutter, num, content, gutter, strings.Repeat(" ", column+1), strings.Repeat("^", carets), e.msg)
}

type tomlKind int

const (
	tkWhitespace tomlKind = iota
	tkNewline
	tkComment
	tkEOF
	tkLBracket
	tkRBracket
	tkLCurly
	tkRCurly
	tkDot
	tkEquals
	tkComma
	tkAtom
	// The quoted kinds double as string encodings; tkAtom is "unquoted".
	tkLiteral
	tkBasic
	tkMlLiteral
	tkMlBasic
)

type tomlToken struct {
	kind       tomlKind
	start, end int
}

func lexTOML(s string) []tomlToken {
	var toks []tomlToken
	i := 0
	if strings.HasPrefix(s, "\ufeff") {
		i = 3
	}
	// upTo is the offset just past the first delim at or after from, or the end.
	upTo := func(from int, delim string) int {
		if n := strings.Index(s[from:], delim); n >= 0 {
			return from + n + len(delim)
		}
		return len(s)
	}
	until := func(from int, stop string) int {
		if n := strings.IndexAny(s[from:], stop); n >= 0 {
			return from + n
		}
		return len(s)
	}
	for i < len(s) {
		kind, end := tkAtom, i+1
		switch s[i] {
		case '.':
			kind = tkDot
		case '=':
			kind = tkEquals
		case ',':
			kind = tkComma
		case '[':
			kind = tkLBracket
		case ']':
			kind = tkRBracket
		case '{':
			kind = tkLCurly
		case '}':
			kind = tkRCurly
		case '\n':
			kind = tkNewline
		case '\r':
			kind = tkNewline
			if strings.HasPrefix(s[i:], "\r\n") {
				end++
			}
		case ' ', '\t':
			kind = tkWhitespace
			for end < len(s) && (s[end] == ' ' || s[end] == '\t') {
				end++
			}
		case '#':
			kind, end = tkComment, until(i, "\r\n")
		case '\'':
			if strings.HasPrefix(s[i:], "'''") {
				kind, end = tkMlLiteral, upTo(i+3, "'''")
				for n := 0; n < 2 && end < len(s) && s[end] == '\''; n++ {
					end++
				}
			} else {
				kind, end = tkLiteral, until(i+1, "'\n")
				if end < len(s) && s[end] == '\'' {
					end++
				}
			}
		case '"':
			multiline := strings.HasPrefix(s[i:], `"""`)
			kind, end = tkBasic, i+1
			if multiline {
				kind, end = tkMlBasic, i+3
			}
			for end < len(s) {
				if s[end] == '\\' {
					end++
					if end < len(s) && (s[end] == '\\' || s[end] == '"') {
						end++
					}
					continue
				}
				if multiline && strings.HasPrefix(s[end:], `"""`) {
					end += 3
					for n := 0; n < 2 && end < len(s) && s[end] == '"'; n++ {
						end++
					}
					break
				}
				if !multiline && s[end] == '"' {
					end++
					break
				}
				if !multiline && s[end] == '\n' {
					break
				}
				end++
			}
		default:
			end = until(i, ".=,[]{} \t#\r\n")
		}
		toks = append(toks, tomlToken{kind, i, end})
		i = end
	}
	return append(toks, tomlToken{tkEOF, len(s), len(s)})
}

type tomlKeySpan struct {
	kind       tomlKind
	start, end int
}

// tomlNode is a value: a scalar (kind is its encoding), an array (tkLBracket)
// or an inline table (tkLCurly).
type tomlNode struct {
	kind       tomlKind
	start, end int
	items      []tomlNode
	entries    []tomlEntry
}

type tomlEntry struct {
	keys  []tomlKeySpan
	value tomlNode
}

type tomlStatement struct {
	header, array bool
	tomlEntry
}

type tomlParser struct {
	src   string
	toks  []tomlToken
	i     int
	depth int
	stmts []tomlStatement
}

func (p *tomlParser) next() (tomlToken, bool) {
	if p.i >= len(p.toks) {
		return tomlToken{}, false
	}
	p.i++
	return p.toks[p.i-1], true
}

func (p *tomlParser) nextIf(kind tomlKind) (tomlToken, bool) {
	if p.i < len(p.toks) && p.toks[p.i].kind == kind {
		return p.next()
	}
	return tomlToken{}, false
}

func (p *tomlParser) whitespace() { p.nextIf(tkWhitespace) }

// previousEnd is where the last consumed token that is not blank ends.
func (p *tomlParser) previousEnd() int {
	for i := p.i - 1; i >= 0; i-- {
		switch p.toks[i].kind {
		case tkWhitespace, tkComment, tkNewline, tkEOF:
		default:
			return p.toks[i].end
		}
	}
	return 0
}

func (p *tomlParser) newline(t tomlToken) {
	if p.src[t.start:t.end] == "\r" {
		failTOML("carriage return must be followed by newline, expected newline", t.end, t.end)
	}
}

// comment validates a comment and takes the line break after it.
func (p *tomlParser) comment(t tomlToken) {
	for i := t.start; i < t.end; i++ {
		if c := p.src[i]; c != '\t' && (c < 0x20 || c == 0x7f) {
			failTOML("invalid comment character, expected printable characters", i, i)
		}
	}
	if n, ok := p.next(); ok && n.kind == tkNewline {
		p.newline(n)
	}
}

func (p *tomlParser) document() {
	for {
		t, ok := p.next()
		if !ok {
			return
		}
		switch t.kind {
		case tkLBracket:
			p.table(t)
		case tkRBracket:
			failTOML("missing table open, expected `[`", t.start, t.start)
		case tkAtom, tkLiteral, tkBasic, tkMlLiteral, tkMlBasic:
			keys, _ := p.dotKeys([]tomlKeySpan{{t.kind, t.start, t.end}})
			p.assignment(keys, "key with no value")
		case tkEquals:
			p.i--
			p.assignment([]tomlKeySpan{{tkAtom, t.start, t.start}}, "")
		case tkDot:
			p.i--
			keys, _ := p.dotKeys([]tomlKeySpan{{tkAtom, t.start, t.start}})
			p.assignment(keys, "missing value for key")
		case tkComma, tkLCurly, tkRCurly:
			failTOML("invalid key-value pair, expected key", t.start, t.start)
		case tkNewline:
			p.newline(t)
		case tkComment:
			p.comment(t)
		case tkEOF:
			return
		}
	}
}

func (p *tomlParser) assignment(keys []tomlKeySpan, missing string) {
	p.whitespace()
	if _, ok := p.nextIf(tkEquals); !ok {
		at := p.toks[p.i].start
		failTOML(missing+", expected `=`", at, at)
	}
	p.whitespace()
	value := p.value()
	p.endLine()
	p.stmts = append(p.stmts, tomlStatement{tomlEntry: tomlEntry{keys, value}})
}

func (p *tomlParser) table(open tomlToken) {
	_, array := p.nextIf(tkLBracket)
	p.whitespace()
	keys, valid := p.headerKey()
	p.whitespace()
	closing, closed := p.nextIf(tkRBracket)
	switch {
	case closed && array:
		if _, ok := p.nextIf(tkRBracket); !ok {
			failTOML("unclosed array table, expected `]`", closing.end, closing.end)
		}
	case !closed && valid:
		end := open.end
		for i := p.i - 1; i >= 0; i-- {
			if p.toks[i].kind != tkWhitespace {
				end = p.toks[i].end
				break
			}
		}
		if array {
			failTOML("unclosed array table, expected `]]`", end, end)
		}
		failTOML("unclosed table, expected `]`", end, end)
	}
	p.stmts = append(p.stmts, tomlStatement{header: true, array: array, tomlEntry: tomlEntry{keys: keys}})
	if closed {
		p.endLine()
		return
	}
	// The empty key fails when building; a later grammar error still wins.
	for {
		t, ok := p.next()
		if !ok || t.kind == tkEOF {
			return
		}
		if t.kind == tkNewline {
			p.newline(t)
			return
		}
		if t.kind == tkComment {
			p.comment(t)
			return
		}
	}
}

// headerKey reads the key of a table header; ok is false when a part is empty
// at its end.
func (p *tomlParser) headerKey() (keys []tomlKeySpan, ok bool) {
	for {
		t, _ := p.next()
		switch t.kind {
		case tkWhitespace:
		case tkDot:
			keys = append(keys, tomlKeySpan{tkAtom, t.start, t.start})
		case tkAtom, tkLiteral, tkBasic, tkMlLiteral, tkMlBasic:
			return p.dotKeys(append(keys, tomlKeySpan{t.kind, t.start, t.end}))
		default:
			p.i--
			return append(keys, tomlKeySpan{tkAtom, t.start, t.start}), false
		}
	}
}

// dotKeys reads the ".part" suffixes of a key. A missing part is an empty key,
// which fails when decoded.
func (p *tomlParser) dotKeys(keys []tomlKeySpan) ([]tomlKeySpan, bool) {
	p.whitespace()
	for {
		if _, ok := p.nextIf(tkDot); !ok {
			return keys, true
		}
	part:
		for {
			t, _ := p.next()
			switch t.kind {
			case tkWhitespace:
			case tkDot:
				keys = append(keys, tomlKeySpan{tkAtom, t.start, t.start})
			case tkAtom, tkLiteral, tkBasic, tkMlLiteral, tkMlBasic:
				keys = append(keys, tomlKeySpan{t.kind, t.start, t.end})
				p.whitespace()
				break part
			default:
				p.i--
				return append(keys, tomlKeySpan{tkAtom, t.start, t.start}), false
			}
		}
	}
}

func (p *tomlParser) endLine() {
	for {
		t, ok := p.next()
		if !ok {
			return
		}
		switch t.kind {
		case tkWhitespace:
		case tkComment:
			p.comment(t)
			return
		case tkNewline:
			p.newline(t)
			return
		case tkEOF:
			return
		default:
			failTOML("unexpected key or value, expected newline, `#`", t.start, t.start)
		}
	}
}

func (p *tomlParser) value() tomlNode {
	t, _ := p.next()
	switch t.kind {
	case tkEquals:
		failTOML("extra `=`, expected nothing", t.start, t.end)
	case tkComment, tkComma, tkNewline, tkEOF, tkWhitespace:
		p.i--
		return tomlNode{kind: tkAtom, start: t.start, end: t.start}
	case tkLCurly:
		return p.inlineTable(t)
	case tkRCurly:
		failTOML("missing inline table opening, expected `{`", t.start, t.start)
	case tkLBracket:
		return p.array(t)
	case tkRBracket:
		failTOML("missing array opening, expected `[`", t.start, t.start)
	}
	return p.scalarNode(t)
}

// scalarNode joins the atoms and dots of an unquoted value, including
// "date time" separated by a space.
func (p *tomlParser) scalarNode(t tomlToken) tomlNode {
	n := tomlNode{kind: t.kind, start: t.start, end: t.end}
	if t.kind != tkAtom && t.kind != tkDot {
		return n
	}
	n.kind = tkAtom
	for p.i < len(p.toks) {
		switch next := p.toks[p.i]; {
		case next.kind == tkDot || next.kind == tkAtom:
			n.end = next.end
			p.i++
		case next.kind == tkWhitespace && p.i+1 < len(p.toks) && p.toks[p.i+1].kind == tkAtom:
			n.end = p.toks[p.i+1].end
			p.i += 2
		default:
			return n
		}
	}
	return n
}

func (p *tomlParser) enter(open tomlToken) {
	if p.depth++; p.depth > 80 {
		failTOML("cannot recurse further; max recursion depth met", open.start, open.end)
	}
}

func (p *tomlParser) array(open tomlToken) tomlNode {
	p.enter(open)
	defer func() { p.depth-- }()
	n := tomlNode{kind: tkLBracket}
	needsValue := true
	item := func(t tomlToken) {
		if !needsValue {
			failTOML("missing comma between array elements, expected `,`", t.start, t.start)
		}
		needsValue = false
	}
loop:
	for {
		t, ok := p.next()
		if !ok {
			break
		}
		switch t.kind {
		case tkWhitespace:
		case tkComment:
			p.comment(t)
		case tkNewline:
			p.newline(t)
		case tkEOF:
			break loop
		case tkComma:
			if needsValue {
				failTOML("extra comma in array, expected value", t.start, t.end)
			}
			needsValue = true
		case tkEquals:
			failTOML("unexpected `=` in array, expected value, `]`", t.start, t.end)
		case tkLCurly:
			item(t)
			n.items = append(n.items, p.inlineTable(t))
		case tkRCurly:
			item(t)
			failTOML("missing inline table opening, expected `{`", t.start, t.start)
		case tkLBracket:
			item(t)
			n.items = append(n.items, p.array(t))
		case tkRBracket:
			return n
		default:
			item(t)
			n.items = append(n.items, p.scalarNode(t))
		}
	}
	end := p.previousEnd()
	failTOML("unclosed array, expected `]`", end, end)
	return n
}

func (p *tomlParser) inlineTable(open tomlToken) tomlNode {
	p.enter(open)
	defer func() { p.depth-- }()
	const (
		needsKey = iota
		needsEquals
		needsValue
		needsComma
	)
	expected := [...]string{"key", "`=`", "value", "`,`"}
	n := tomlNode{kind: tkLCurly}
	state := needsKey
	var keys []tomlKeySpan
	fail := func(what string, t tomlToken) { failTOML(what+", expected "+expected[state], t.start, t.start) }
	add := func(v tomlNode) {
		n.entries = append(n.entries, tomlEntry{keys, v})
		state = needsComma
	}
	// nested handles "{" and "[", which can only be a value.
	nested := func(t tomlToken, parse func(tomlToken) tomlNode) {
		switch state {
		case needsKey, needsComma:
			fail("missing key for inline table element", t)
		case needsEquals:
			fail("missing assignment between key-value pairs", t)
		}
		add(parse(t))
	}
loop:
	for {
		t, ok := p.next()
		if !ok {
			break
		}
		switch t.kind {
		case tkWhitespace:
		case tkComment:
			p.comment(t)
		case tkNewline:
			p.newline(t)
		case tkEOF:
			break loop
		case tkComma:
			if state != needsComma {
				fail("extra comma in inline table", t)
			}
			state = needsKey
		case tkEquals:
			switch state {
			case needsKey:
				keys = []tomlKeySpan{{tkAtom, t.start, t.start}}
			case needsValue, needsComma:
				fail("extra assignment between key-value pairs", t)
			}
			state = needsValue
		case tkLCurly:
			nested(t, p.inlineTable)
		case tkLBracket:
			nested(t, p.array)
		case tkRCurly:
			// A key without a value reads as a broken literal string.
			if state == needsEquals || state == needsValue {
				add(tomlNode{kind: tkLiteral, start: t.start, end: t.start})
			}
			return n
		case tkRBracket:
			if state == needsValue {
				failTOML("missing array opening, expected `[`", t.start, t.start)
			}
			fail("invalid inline table element", t)
		default:
			switch state {
			case needsKey:
				if t.kind == tkDot {
					p.i--
					keys, _ = p.dotKeys([]tomlKeySpan{{tkAtom, t.start, t.start}})
				} else {
					keys, _ = p.dotKeys([]tomlKeySpan{{t.kind, t.start, t.end}})
				}
				state = needsEquals
			case needsEquals:
				fail("missing assignment between key-value pairs", t)
			case needsValue:
				add(p.scalarNode(t))
			case needsComma:
				fail("missing comma between key-value pairs", t)
			}
		}
	}
	end := p.previousEnd()
	failTOML("unclosed inline table, expected `}`", end, end)
	return n
}

// Building.

type tomlTable struct {
	m                        map[string]any
	implicit, dotted, inline bool
}

type tomlArray struct {
	items    []any
	ofTables bool
}

type tomlInteger struct {
	text              string
	radix, start, end int
}

type tomlFloatText struct {
	text       string
	start, end int
}

func newTomlTable() *tomlTable { return &tomlTable{m: map[string]any{}} }

type tomlKeyName struct {
	name       string
	start, end int
}

func (k tomlKeyName) duplicate() { failTOML("duplicate key", k.start, k.end) }

func (p *tomlParser) keys(spans []tomlKeySpan) (path []tomlKeyName, key tomlKeyName) {
	names := make([]tomlKeyName, len(spans))
	for i, s := range spans {
		names[i] = tomlKeyName{decodeTOMLKey(s, p.src[s.start:s.end]), s.start, s.end}
	}
	if len(names)-1 >= 80 {
		failTOML("recursion limit", -1, -1)
	}
	return names[:len(names)-1], names[len(names)-1]
}

func (p *tomlParser) build() *tomlTable {
	root, current := newTomlTable(), newTomlTable()
	var headerPath []tomlKeyName
	var header *tomlKeyName
	array := false
	finish := func() {
		if header == nil {
			root = current
		} else {
			parent := descendTOML(root, headerPath, false, false)
			if !array {
				parent.m[header.name] = current
			} else {
				if _, ok := parent.m[header.name]; !ok {
					parent.m[header.name] = &tomlArray{ofTables: true}
				}
				list, ok := parent.m[header.name].(*tomlArray)
				if !ok || !list.ofTables {
					header.duplicate()
				}
				list.items = append(list.items, current)
			}
		}
		current = newTomlTable()
	}
	for _, s := range p.stmts {
		if s.header {
			finish()
			path, key := p.keys(s.keys)
			if !s.array {
				parent := descendTOML(root, path, false, false)
				if old, ok := parent.m[key.name]; ok {
					delete(parent.m, key.name)
					t, isTable := old.(*tomlTable)
					if !isTable || !t.implicit || t.dotted {
						key.duplicate()
					}
					current = t
				}
			}
			current.implicit, current.dotted = false, false
			headerPath, header, array = path, &key, s.array
			continue
		}
		path, key := p.keys(s.keys)
		value := p.node(s.value)
		parent := descendTOML(current, path, len(path) > 0, false)
		if len(path) > 0 && !parent.implicit {
			key.duplicate()
		}
		if _, ok := parent.m[key.name]; ok {
			key.duplicate()
		}
		parent.m[key.name] = value
	}
	finish()
	return root
}

func (p *tomlParser) node(n tomlNode) any {
	switch n.kind {
	case tkLBracket:
		list := &tomlArray{}
		for _, item := range n.items {
			list.items = append(list.items, p.node(item))
		}
		return list
	case tkLCurly:
		table := newTomlTable()
		table.inline = true
		for _, e := range n.entries {
			path, key := p.keys(e.keys)
			value := p.node(e.value)
			parent := descendTOML(table, path, true, true)
			if _, ok := parent.m[key.name]; ok {
				key.duplicate()
			}
			parent.m[key.name] = value
		}
		return table
	}
	return decodeTOMLScalar(n.kind, p.src[n.start:n.end], n.start)
}

// descendTOML walks a dotted path, creating the implicit tables it names.
func descendTOML(table *tomlTable, path []tomlKeyName, dotted, inline bool) *tomlTable {
	for _, k := range path {
		existing, ok := table.m[k.name]
		if !ok {
			child := newTomlTable()
			child.implicit, child.dotted, child.inline = true, dotted, inline
			table.m[k.name] = child
			table = child
			continue
		}
		if list, isArray := existing.(*tomlArray); isArray && !inline {
			if !list.ofTables {
				failTOML("cannot extend value of type array with a dotted key", k.start, k.end)
			}
			existing = list.items[len(list.items)-1]
			table = existing.(*tomlTable)
			continue
		}
		child, isTable := existing.(*tomlTable)
		if !isTable {
			failTOML("cannot extend value of type "+tomlTypeName(existing)+" with a dotted key", k.start, k.end)
		}
		if !inline {
			if child.inline {
				failTOML("cannot extend value of type inline table with a dotted key", k.start, k.end)
			}
			if dotted && child.implicit {
				child.dotted = true
			}
		}
		if dotted && !child.implicit {
			k.duplicate()
		}
		table = child
	}
	return table
}

func tomlTypeName(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case tomlInteger:
		return "integer"
	case tomlFloatText:
		return "float"
	case bool:
		return "boolean"
	case tomlDatetime:
		return "datetime"
	case *tomlArray:
		return "array"
	}
	return "table"
}

// tomlOverflow says why an integer does not fit toml::Value's i64.
func tomlOverflow(x tomlInteger) string {
	n, ok := new(big.Int).SetString(x.text, x.radix)
	if !ok {
		return "integer number overflowed"
	}
	if n.IsUint64() {
		return "u64 value was too large"
	}
	// The i128 minimum is the only one whose magnitude needs 128 bits.
	lowest := new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 127))
	kind := ""
	switch {
	case n.BitLen() <= 127 || n.Cmp(lowest) == 0:
		kind = "i128"
	case n.Sign() > 0 && n.BitLen() <= 128:
		kind = "u128"
	default:
		return "integer number overflowed"
	}
	return fmt.Sprintf("invalid type: integer `%s` as %s, expected any valid TOML value", n, kind)
}

// convertTOML turns the built document into plain values, in the order the
// Rust deserializer visits them, so the same out-of-range number is reported.
func convertTOML(v any) any {
	switch x := v.(type) {
	case *tomlTable:
		m := make(map[string]any, len(x.m))
		for _, k := range slices.Sorted(maps.Keys(x.m)) {
			m[k] = convertTOML(x.m[k])
		}
		return m
	case *tomlArray:
		list := make([]any, len(x.items))
		for i, e := range x.items {
			list[i] = convertTOML(e)
		}
		return list
	case tomlInteger:
		if n, err := strconv.ParseInt(x.text, x.radix, 64); err == nil {
			return n
		}
		failTOML(tomlOverflow(x), x.start, x.end)
	case tomlFloatText:
		switch x.text {
		case "+nan":
			return math.NaN()
		case "-nan":
			return math.Copysign(math.NaN(), -1)
		}
		f, err := strconv.ParseFloat(x.text, 64)
		if err != nil && math.IsInf(f, 0) {
			failTOML("floating-point number overflowed", x.start, x.end)
		}
		return f
	}
	return v
}
