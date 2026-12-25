package serdeyaml

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// A port of libyaml's reader, scanner and parser as unsafe-libyaml 0.2.11 (MIT)
// has them. Go's YAML libraries accept and reject other documents than libyaml
// does, and word their errors differently, so none of them can stand in for it.

type mark struct{ index, line, column int }

// at is serde_yaml's " at line L column C", left out for the first character.
func (m mark) at() string {
	if m.line == 0 && m.column == 0 {
		return ""
	}
	return fmt.Sprintf(" at line %d column %d", m.line+1, m.column+1)
}

type tokenKind int

const (
	streamStart tokenKind = iota
	streamEnd
	versionDirective
	tagDirective
	documentStart
	documentEnd
	blockSequenceStart
	blockMappingStart
	blockEnd
	flowSequenceStart
	flowSequenceEnd
	flowMappingStart
	flowMappingEnd
	blockEntry
	flowEntry
	keyToken
	valueToken
	aliasToken
	anchorToken
	tagToken
	scalarToken
)

type token struct {
	kind       tokenKind
	start, end mark
	// handle is that of a tag or %TAG directive, or the version of a %YAML one.
	handle string
	value  string
	plain  bool // an unquoted scalar
}

type simpleKey struct {
	possible, required bool
	number             int
	mark               mark
}

// syntaxError is panicked with inside the parser and recovered in parse.
type syntaxError string

func fail(context string, contextMark mark, problem string, problemMark mark) {
	message := problem + problemMark.at()
	if context != "" {
		message += ", " + context
		if contextMark.line != problemMark.line || contextMark.column != problemMark.column {
			message += contextMark.at()
		}
	}
	panic(syntaxError(message))
}

// ── reader ──────────────────────────────────────────────────────────────────

const rawBuffer = 16384

type parser struct {
	in   string
	mark mark
	// loaded is how much of in libyaml would have decoded: a control character
	// is an error only once its buffer is read. unread counts the characters of
	// it not consumed yet.
	loaded, unread int
	depth          int // open collections

	flowLevel        int
	indent           int
	indents          []int
	simpleKeyAllowed bool
	simpleKeys       []simpleKey // one per flow level
	impossibleKeys   int         // how many at the front are known not to be possible
	tokens           []token
	tokensParsed     int
	available        bool

	directives map[string]string
	events     []event
	// anchors numbers each anchor, targets has the event each number stands for.
	anchors map[string]int
	targets map[int]int
}

func (p *parser) cache(n int) {
	for p.unread < n && p.loaded < len(p.in) {
		end := min(p.loaded+rawBuffer, len(p.in))
		for end < len(p.in) && p.in[end]&0xc0 == 0x80 {
			end--
		}
		for i, c := range p.in[p.loaded:end] {
			if !(printable(c) || c == '\t' || c == '\r' || c == 0x85 || c == 0xfeff) {
				problem := "control characters are not allowed"
				if i += p.loaded; i > 0 {
					problem += fmt.Sprintf(" at position %d", i)
				}
				panic(syntaxError(problem))
			}
		}
		p.unread += utf8.RuneCountInString(p.in[p.loaded:end])
		p.loaded = end
	}
}

// at is the byte i ahead, 0 past the end.
func (p *parser) at(i int) byte {
	i += p.mark.index
	if i >= p.loaded {
		p.cache(p.unread + 1)
	}
	if i < len(p.in) {
		return p.in[i]
	}
	return 0
}

func (p *parser) is(chars string) bool {
	c := p.at(0)
	return c != 0 && strings.IndexByte(chars, c) >= 0
}

func (p *parser) end() bool { return p.at(0) == 0 }

func (p *parser) blank(i int) bool { return p.at(i) == ' ' || p.at(i) == '\t' }

func (p *parser) lineBreak(i int) bool {
	switch p.at(i) {
	case '\r', '\n':
		return true
	case 0xc2:
		return p.at(i+1) == 0x85
	case 0xe2:
		return p.at(i+1) == 0x80 && (p.at(i+2) == 0xa8 || p.at(i+2) == 0xa9)
	}
	return false
}

func (p *parser) breakOrEnd() bool { return p.lineBreak(0) || p.end() }

func (p *parser) blankOrEnd(i int) bool { return p.blank(i) || p.lineBreak(i) || p.at(i) == 0 }

func (p *parser) alpha() bool {
	c := p.at(0)
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '-'
}

// documentIndicator is a "---" or "..." of its own at the start of a line.
func (p *parser) documentIndicator(c byte) bool {
	return p.mark.column == 0 && p.at(0) == c && p.at(1) == c && p.at(2) == c && p.blankOrEnd(3)
}

// read consumes one character.
func (p *parser) read() string {
	start, width := p.mark.index, 1
	switch c := p.at(0); {
	case c >= 0xf0:
		width = 4
	case c >= 0xe0:
		width = 3
	case c >= 0xc0:
		width = 2
	}
	p.mark.index += width
	p.mark.column++
	p.unread--
	return p.in[start:p.mark.index]
}

func (p *parser) skip(n int) {
	for range n {
		p.read()
	}
}

// readLine consumes a line break, if there is one, and normalizes it.
func (p *parser) readLine() string {
	if !p.lineBreak(0) {
		return ""
	}
	out, width := "\n", 1
	switch p.at(0) {
	case '\r':
		if p.at(1) == '\n' {
			width = 2
		}
	case 0xc2:
		width = 2
	case 0xe2:
		width = 3
		out = p.in[p.mark.index : p.mark.index+3]
	}
	p.unread -= utf8.RuneCountInString(p.in[p.mark.index : p.mark.index+width])
	p.mark = mark{p.mark.index + width, p.mark.line + 1, 0}
	return out
}

func (p *parser) skipBlanks() {
	for p.blank(0) {
		p.skip(1)
	}
}

func (p *parser) skipComment() {
	if p.at(0) == '#' {
		for !p.breakOrEnd() {
			p.skip(1)
		}
	}
}

// ── scanner ─────────────────────────────────────────────────────────────────

// fail is a scanner error at the current position.
func (p *parser) fail(context string, contextMark mark, problem string) {
	fail(context, contextMark, problem, p.mark)
}

func (p *parser) peek() token {
	for !p.available {
		needMore := len(p.tokens) == 0
		if !needMore {
			p.staleSimpleKeys()
			needMore = slices.ContainsFunc(p.simpleKeys[p.impossibleKeys:], func(k simpleKey) bool {
				return k.possible && k.number == p.tokensParsed
			})
		}
		if !needMore {
			p.available = true
			break
		}
		p.fetchToken()
	}
	return p.tokens[0]
}

func (p *parser) next() token {
	t := p.peek()
	p.available = false
	p.tokensParsed++
	p.tokens = p.tokens[1:]
	return t
}

func (p *parser) enqueue(kind tokenKind, start mark) {
	p.tokens = append(p.tokens, token{kind: kind, start: start, end: p.mark})
}

// indicator consumes n characters as a token.
func (p *parser) indicator(kind tokenKind, n int) {
	start := p.mark
	p.skip(n)
	p.enqueue(kind, start)
}

func (p *parser) fetchToken() {
	p.cache(1)
	if p.simpleKeys == nil {
		p.indent = -1
		p.simpleKeys = []simpleKey{{}}
		p.simpleKeyAllowed = true
		p.enqueue(streamStart, p.mark)
		return
	}
	p.skipToToken()
	p.staleSimpleKeys()
	p.unrollIndent(p.mark.column)
	p.cache(4)
	c := p.at(0)
	switch {
	case c == 0:
		if p.mark.column != 0 {
			p.mark.column = 0
			p.mark.line++
		}
		p.outOfBlocks()
		p.enqueue(streamEnd, p.mark)
	case p.mark.column == 0 && c == '%':
		p.outOfBlocks()
		p.scanDirective()
	case p.documentIndicator('-'):
		p.outOfBlocks()
		p.indicator(documentStart, 3)
	case p.documentIndicator('.'):
		p.outOfBlocks()
		p.indicator(documentEnd, 3)
	case c == '[' || c == '{':
		p.saveSimpleKey()
		p.simpleKeys = append(p.simpleKeys, simpleKey{})
		p.flowLevel++
		p.simpleKeyAllowed = true
		if c == '[' {
			p.indicator(flowSequenceStart, 1)
		} else {
			p.indicator(flowMappingStart, 1)
		}
	case c == ']' || c == '}':
		p.removeSimpleKey()
		if p.flowLevel > 0 {
			p.flowLevel--
			p.simpleKeys = p.simpleKeys[:len(p.simpleKeys)-1]
			p.impossibleKeys = min(p.impossibleKeys, len(p.simpleKeys))
		}
		p.simpleKeyAllowed = false
		if c == ']' {
			p.indicator(flowSequenceEnd, 1)
		} else {
			p.indicator(flowMappingEnd, 1)
		}
	case c == ',':
		p.removeSimpleKey()
		p.simpleKeyAllowed = true
		p.indicator(flowEntry, 1)
	case c == '-' && p.blankOrEnd(1):
		p.enterBlock(blockSequenceStart, "block sequence entries are not allowed in this context")
		p.removeSimpleKey()
		p.simpleKeyAllowed = true
		p.indicator(blockEntry, 1)
	case c == '?' && (p.flowLevel > 0 || p.blankOrEnd(1)):
		p.enterBlock(blockMappingStart, "mapping keys are not allowed in this context")
		p.removeSimpleKey()
		p.simpleKeyAllowed = p.flowLevel == 0
		p.indicator(keyToken, 1)
	case c == ':' && (p.flowLevel > 0 || p.blankOrEnd(1)):
		if key := &p.simpleKeys[len(p.simpleKeys)-1]; key.possible {
			i := key.number - p.tokensParsed
			p.tokens = slices.Insert(p.tokens, i, token{kind: keyToken, start: key.mark, end: key.mark})
			p.rollIndent(blockMappingStart, key.mark, i)
			key.possible = false
			p.simpleKeyAllowed = false
		} else {
			p.enterBlock(blockMappingStart, "mapping values are not allowed in this context")
			p.simpleKeyAllowed = p.flowLevel == 0
		}
		p.indicator(valueToken, 1)
	case c == '*' || c == '&':
		p.saveSimpleKey()
		p.simpleKeyAllowed = false
		p.scanAnchor(c == '&')
	case c == '!':
		p.saveSimpleKey()
		p.simpleKeyAllowed = false
		p.scanTag()
	case (c == '|' || c == '>') && p.flowLevel == 0:
		p.removeSimpleKey()
		p.simpleKeyAllowed = true
		p.scanBlockScalar(c == '|')
	case c == '\'' || c == '"':
		p.saveSimpleKey()
		p.simpleKeyAllowed = false
		p.scanQuoted(c)
	case !(p.blankOrEnd(0) || p.is("-?:,[]{}#&*!|>'\"%@`")) || c == '-' && !p.blank(1) ||
		p.flowLevel == 0 && (c == '?' || c == ':') && !p.blankOrEnd(1):
		p.saveSimpleKey()
		p.simpleKeyAllowed = false
		p.scanPlain()
	default:
		p.fail("while scanning for the next token", p.mark, "found character that cannot start any token")
	}
}

// staleSimpleKeys gives up on keys that ended their line or grew past 1024 bytes.
func (p *parser) staleSimpleKeys() {
	for i := p.impossibleKeys; i < len(p.simpleKeys); i++ {
		key := &p.simpleKeys[i]
		if key.possible && (key.mark.line < p.mark.line || key.mark.index+1024 < p.mark.index) {
			p.dropKey(key)
		}
		if !key.possible && i == p.impossibleKeys {
			p.impossibleKeys++
		}
	}
}

func (p *parser) removeSimpleKey() { p.dropKey(&p.simpleKeys[len(p.simpleKeys)-1]) }

func (p *parser) dropKey(key *simpleKey) {
	if key.possible && key.required {
		p.fail("while scanning a simple key", key.mark, "could not find expected ':'")
	}
	key.possible = false
}

func (p *parser) saveSimpleKey() {
	if p.simpleKeyAllowed {
		p.removeSimpleKey()
		top := len(p.simpleKeys) - 1
		p.impossibleKeys = min(p.impossibleKeys, top)
		p.simpleKeys[top] = simpleKey{
			possible: true,
			required: p.flowLevel == 0 && p.indent == p.mark.column,
			number:   p.tokensParsed + len(p.tokens),
			mark:     p.mark,
		}
	}
}

// enterBlock opens a block collection at the current column if needed.
func (p *parser) enterBlock(kind tokenKind, notAllowed string) {
	if p.flowLevel == 0 {
		if !p.simpleKeyAllowed {
			p.fail("", p.mark, notAllowed)
		}
		p.rollIndent(kind, p.mark, len(p.tokens))
	}
}

func (p *parser) rollIndent(kind tokenKind, m mark, i int) {
	if p.flowLevel == 0 && p.indent < m.column {
		p.indents = append(p.indents, p.indent)
		p.indent = m.column
		p.tokens = slices.Insert(p.tokens, i, token{kind: kind, start: m, end: m})
	}
}

func (p *parser) unrollIndent(column int) {
	for p.flowLevel == 0 && p.indent > column {
		p.enqueue(blockEnd, p.mark)
		p.indent = p.indents[len(p.indents)-1]
		p.indents = p.indents[:len(p.indents)-1]
	}
}

func (p *parser) outOfBlocks() {
	p.unrollIndent(-1)
	p.removeSimpleKey()
	p.simpleKeyAllowed = false
}

func (p *parser) skipToToken() {
	for {
		if p.mark.column == 0 && p.at(0) == 0xef && p.at(1) == 0xbb && p.at(2) == 0xbf {
			p.skip(1)
		}
		for p.at(0) == ' ' || p.at(0) == '\t' && (p.flowLevel > 0 || !p.simpleKeyAllowed) {
			p.skip(1)
		}
		p.skipComment()
		if !p.lineBreak(0) {
			return
		}
		p.readLine()
		if p.flowLevel == 0 {
			p.simpleKeyAllowed = true
		}
	}
}

func (p *parser) scanDirective() {
	const context = "while scanning a directive"
	t := token{start: p.mark}
	p.skip(1)
	name := p.word()
	switch {
	case name == "":
		p.fail(context, t.start, "could not find expected directive name")
	case !p.blankOrEnd(0):
		p.fail(context, t.start, "found unexpected non-alphabetical character")
	case name == "YAML":
		t.kind = versionDirective
		p.skipBlanks()
		t.handle = p.versionNumber(t.start)
		if p.at(0) != '.' {
			p.fail("while scanning a %YAML directive", t.start, "did not find expected digit or '.' character")
		}
		p.skip(1)
		t.handle += "." + p.versionNumber(t.start)
	case name == "TAG":
		t.kind = tagDirective
		p.skipBlanks()
		t.handle = p.tagHandle(true, t.start)
		if !p.blank(0) {
			p.fail("while scanning a %TAG directive", t.start, "did not find expected whitespace")
		}
		p.skipBlanks()
		t.value = p.tagURI(true, true, "", t.start)
		if !p.blankOrEnd(0) {
			p.fail("while scanning a %TAG directive", t.start, "did not find expected whitespace or line break")
		}
	default:
		p.fail(context, t.start, "found unknown directive name")
	}
	t.end = p.mark
	p.skipBlanks()
	p.skipComment()
	if !p.breakOrEnd() {
		p.fail(context, t.start, "did not find expected comment or line break")
	}
	p.readLine()
	p.tokens = append(p.tokens, t)
}

func (p *parser) word() string {
	start := p.mark.index
	for p.alpha() {
		p.skip(1)
	}
	return p.in[start:p.mark.index]
}

func (p *parser) versionNumber(start mark) string {
	const context = "while scanning a %YAML directive"
	digits := ""
	for p.is("0123456789") {
		if len(digits) == 9 {
			p.fail(context, start, "found extremely long version number")
		}
		digits += p.read()
	}
	if digits == "" {
		p.fail(context, start, "did not find expected version number")
	}
	if digits = strings.TrimLeft(digits, "0"); digits == "" {
		return "0"
	}
	return digits
}

func (p *parser) scanAnchor(anchor bool) {
	t := token{kind: aliasToken, start: p.mark}
	context := "while scanning an alias"
	if anchor {
		t.kind, context = anchorToken, "while scanning an anchor"
	}
	p.skip(1)
	t.value = p.word()
	if t.value == "" || !(p.blankOrEnd(0) || p.is("?:,]}%@`")) {
		p.fail(context, t.start, "did not find expected alphabetic or numeric character")
	}
	t.end = p.mark
	p.tokens = append(p.tokens, t)
}

func (p *parser) scanTag() {
	const context = "while scanning a tag"
	t := token{kind: tagToken, start: p.mark}
	if p.at(1) == '<' {
		p.skip(2)
		t.value = p.tagURI(true, false, "", t.start)
		if p.at(0) != '>' {
			p.fail(context, t.start, "did not find the expected '>'")
		}
		p.skip(1)
	} else if t.handle = p.tagHandle(false, t.start); len(t.handle) > 1 && strings.HasSuffix(t.handle, "!") {
		t.value = p.tagURI(false, false, "", t.start)
	} else {
		t.value = p.tagURI(false, false, t.handle, t.start)
		if t.handle = "!"; t.value == "" {
			t.handle, t.value = "", "!"
		}
	}
	if !p.blankOrEnd(0) && (p.flowLevel == 0 || p.at(0) != ',') {
		p.fail(context, t.start, "did not find expected whitespace or line break")
	}
	t.end = p.mark
	p.tokens = append(p.tokens, t)
}

func (p *parser) tagHandle(directive bool, start mark) string {
	if p.at(0) != '!' {
		context := "while scanning a tag"
		if directive {
			context = "while scanning a tag directive"
		}
		p.fail(context, start, "did not find expected '!'")
	}
	handle := p.read() + p.word()
	if p.at(0) == '!' {
		return handle + p.read()
	}
	if directive && handle != "!" {
		p.fail("while parsing a tag directive", start, "did not find expected '!'")
	}
	return handle
}

// tagURI reads a tag's text after head, the handle that turned out to be part
// of it. libyaml's strings end at an escaped NUL.
func (p *parser) tagURI(anyChar, directive bool, head string, start mark) string {
	context := "while parsing a tag"
	if directive {
		context = "while parsing a %TAG directive"
	}
	chars := ";/?:@&=+$.%!~*'()"
	if anyChar {
		chars += ",[]"
	}
	uri := []byte(strings.TrimPrefix(head, "!"))
	empty := head == ""
	for ; p.alpha() || p.is(chars); empty = false {
		if p.at(0) == '%' {
			uri = p.uriEscapes(uri, context, start)
		} else {
			uri = append(uri, p.read()...)
		}
	}
	if empty {
		p.fail(context, start, "did not find expected tag URI")
	}
	text, _, _ := strings.Cut(string(uri), "\x00")
	return text
}

// uriEscapes reads the "%XX" of one UTF-8 character.
func (p *parser) uriEscapes(uri []byte, context string, start mark) []byte {
	for width := 0; ; {
		high, ok1 := hex(p.at(1))
		low, ok2 := hex(p.at(2))
		if p.at(0) != '%' || !ok1 || !ok2 {
			p.fail(context, start, "did not find URI escaped octet")
		}
		octet := byte(high<<4 | low)
		switch {
		case width > 0:
			if octet&0xc0 != 0x80 {
				p.fail(context, start, "found an incorrect trailing UTF-8 octet")
			}
		case octet&0x80 == 0:
			width = 1
		case octet&0xe0 == 0xc0:
			width = 2
		case octet&0xf0 == 0xe0:
			width = 3
		case octet&0xf8 == 0xf0:
			width = 4
		default:
			p.fail(context, start, "found an incorrect leading UTF-8 octet")
		}
		uri = append(uri, octet)
		p.skip(3)
		if width--; width == 0 {
			return uri
		}
	}
}

func hex(c byte) (rune, bool) {
	switch {
	case c >= '0' && c <= '9':
		return rune(c - '0'), true
	case c >= 'A' && c <= 'F':
		return rune(c-'A') + 10, true
	case c >= 'a' && c <= 'f':
		return rune(c-'a') + 10, true
	}
	return 0, false
}

func (p *parser) scalar(start, end mark, value string, plain bool) {
	p.tokens = append(p.tokens, token{kind: scalarToken, start: start, end: end, value: value, plain: plain})
}

func (p *parser) scanBlockScalar(literal bool) {
	const context = "while scanning a block scalar"
	start := p.mark
	p.skip(1)
	var chomping byte
	increment := 0
	chomp := func() {
		if p.is("+-") {
			chomping = p.read()[0]
		}
	}
	chomp()
	if p.at(0) == '0' {
		p.fail(context, start, "found an indentation indicator equal to 0")
	}
	if p.is("123456789") {
		increment = int(p.read()[0] - '0')
		if chomping == 0 {
			chomp()
		}
	}
	p.skipBlanks()
	p.skipComment()
	if !p.breakOrEnd() {
		p.fail(context, start, "did not find expected comment or line break")
	}
	p.readLine()
	end := p.mark
	indent := 0
	if increment > 0 {
		indent = max(p.indent, 0) + increment
	}
	// breaks reads blank lines, and finds the indentation if it is not known.
	breaks := func() string {
		out, widest := "", 0
		end = p.mark
		for {
			for (indent == 0 || p.mark.column < indent) && p.at(0) == ' ' {
				p.skip(1)
			}
			widest = max(widest, p.mark.column)
			if (indent == 0 || p.mark.column < indent) && p.at(0) == '\t' {
				p.fail(context, start, "found a tab character where an indentation space is expected")
			}
			if !p.lineBreak(0) {
				break
			}
			out += p.readLine()
			end = p.mark
		}
		if indent == 0 {
			indent = max(widest, p.indent+1, 1)
		}
		return out
	}
	var text strings.Builder
	leadingBreak, trailingBreaks, leadingBlank := "", breaks(), false
	for p.mark.column == indent && !p.end() {
		if !literal && leadingBreak == "\n" && !leadingBlank && !p.blank(0) {
			if trailingBreaks == "" {
				text.WriteByte(' ')
			}
		} else {
			text.WriteString(leadingBreak)
		}
		text.WriteString(trailingBreaks)
		leadingBlank = p.blank(0)
		for !p.breakOrEnd() {
			text.WriteString(p.read())
		}
		leadingBreak = p.readLine()
		trailingBreaks = breaks()
	}
	if chomping != '-' {
		text.WriteString(leadingBreak)
	}
	if chomping == '+' {
		text.WriteString(trailingBreaks)
	}
	p.scalar(start, end, text.String(), false)
}

// folding is the white space between two words of a flow scalar.
type folding struct {
	blanks, leadingBreak, trailingBreaks string
	leadingBlanks                        bool // a line break was seen
}

func (f *folding) readBreak(p *parser) {
	if f.leadingBlanks {
		f.trailingBreaks += p.readLine()
	} else {
		f.blanks, f.leadingBreak, f.leadingBlanks = "", p.readLine(), true
	}
}

func (f *folding) readBlank(p *parser) {
	if c := p.read(); !f.leadingBlanks {
		f.blanks += c
	}
}

// flush returns what the white space folds to.
func (f *folding) flush() string {
	out := f.blanks
	if f.leadingBlanks {
		if out = f.leadingBreak + f.trailingBreaks; f.leadingBreak == "\n" {
			if out = f.trailingBreaks; out == "" {
				out = " "
			}
		}
	}
	*f = folding{}
	return out
}

func (p *parser) scanQuoted(quote byte) {
	start := p.mark
	p.skip(1)
	var text strings.Builder
	for {
		p.cache(4)
		if p.documentIndicator('-') || p.documentIndicator('.') {
			p.fail("while scanning a quoted scalar", start, "found unexpected document indicator")
		}
		if p.end() {
			p.fail("while scanning a quoted scalar", start, "found unexpected end of stream")
		}
		p.cache(2)
		var space folding
		for !p.blankOrEnd(0) {
			if quote == '\'' && p.at(0) == '\'' && p.at(1) == '\'' {
				text.WriteByte('\'')
				p.skip(2)
			} else if p.at(0) == quote {
				break
			} else if quote == '"' && p.at(0) == '\\' {
				if p.lineBreak(1) {
					p.skip(1)
					p.readLine()
					space.leadingBlanks = true
					break
				}
				text.WriteString(p.escape(start))
			} else {
				text.WriteString(p.read())
			}
			p.cache(2)
		}
		if p.at(0) == quote {
			break
		}
		for p.blank(0) || p.lineBreak(0) {
			if p.blank(0) {
				space.readBlank(p)
			} else {
				space.readBreak(p)
			}
		}
		text.WriteString(space.flush())
	}
	p.skip(1)
	p.scalar(start, p.mark, text.String(), false)
}

var escapes = map[byte]string{
	'0': "\x00", 'a': "\a", 'b': "\b", 't': "\t", '\t': "\t", 'n': "\n", 'v': "\v", 'f': "\f",
	'r': "\r", 'e': "\x1b", ' ': " ", '"': "\"", '/': "/", '\\': "\\",
	'N': "\u0085", '_': "\u00a0", 'L': "\u2028", 'P': "\u2029",
}

func (p *parser) escape(start mark) string {
	const context = "while parsing a quoted scalar"
	c := p.at(1)
	length := map[byte]int{'x': 2, 'u': 4, 'U': 8}[c]
	text, ok := escapes[c]
	if !ok && length == 0 {
		p.fail(context, start, "found unknown escape character")
	}
	p.skip(2)
	if length == 0 {
		return text
	}
	p.cache(length)
	var value uint32
	for i := range length {
		digit, ok := hex(p.at(i))
		if !ok {
			p.fail(context, start, "did not find expected hexadecimal number")
		}
		value = value<<4 | uint32(digit)
	}
	if value >= 0xd800 && value <= 0xdfff || value > 0x10ffff {
		p.fail(context, start, "found invalid Unicode character escape code")
	}
	p.skip(length)
	return string(rune(value))
}

func (p *parser) scanPlain() {
	const context = "while scanning a plain scalar"
	start, end := p.mark, p.mark
	indent := p.indent + 1
	var text strings.Builder
	var space folding
	for {
		p.cache(4)
		if p.documentIndicator('-') || p.documentIndicator('.') || p.at(0) == '#' {
			break
		}
		for !p.blankOrEnd(0) {
			if p.flowLevel > 0 && p.at(0) == ':' && p.at(1) != 0 && strings.IndexByte(",?[]{}", p.at(1)) >= 0 {
				p.fail(context, start, "found unexpected ':'")
			}
			if p.at(0) == ':' && p.blankOrEnd(1) || p.flowLevel > 0 && p.is(",[]{}") {
				break
			}
			text.WriteString(space.flush())
			text.WriteString(p.read())
			end = p.mark
			p.cache(2)
		}
		if !p.blank(0) && !p.lineBreak(0) {
			break
		}
		for p.blank(0) || p.lineBreak(0) {
			if !p.blank(0) {
				space.readBreak(p)
				continue
			}
			if space.leadingBlanks && p.mark.column < indent && p.at(0) == '\t' {
				p.fail(context, start, "found a tab character that violates indentation")
			}
			space.readBlank(p)
		}
		if p.flowLevel == 0 && p.mark.column < indent {
			break
		}
	}
	if space.leadingBlanks {
		p.simpleKeyAllowed = true
	}
	p.scalar(start, end, text.String(), true)
}

// ── parser ──────────────────────────────────────────────────────────────────

type eventKind int

const (
	aliasEvent eventKind = iota
	scalarEvent
	sequenceStartEvent
	sequenceEndEvent
	mappingStartEvent
	mappingEndEvent
)

type event struct {
	kind eventKind
	mark mark
	// tag is nil when none is written.
	tag   *string
	value string
	plain bool
	// anchor is the number an alias refers to.
	anchor int
	// end is where a scalar or alias stops, a byte offset; flow marks the start
	// of a [ ] or { } collection. Only Layout reads them.
	end  int
	flow bool
}

// parse reads the first document. Its events up to a syntax error are kept,
// because serde_yaml reports a wrong value before that error. many is set when
// anything follows the document.
func parse(content string) (events []event, targets map[int]int, many bool, err error) {
	p := &parser{in: content, anchors: map[string]int{}, targets: map[int]int{}}
	guard := func(f func()) (err error) {
		defer func() {
			if r := recover(); r != nil {
				problem, ok := r.(syntaxError)
				if !ok {
					panic(r)
				}
				err = errors.New(string(problem))
			}
		}()
		f()
		return nil
	}
	err = guard(func() {
		p.next()
		p.document()
	})
	if err == nil {
		trailing := guard(func() {
			for p.peek().kind == documentEnd {
				p.next()
			}
			many = p.peek().kind != streamEnd
		})
		many = many || trailing != nil
	}
	return p.events, p.targets, many, err
}

func (p *parser) document() {
	switch p.peek().kind {
	case streamEnd:
		return
	case versionDirective, tagDirective, documentStart:
		p.readDirectives()
		if t := p.peek(); t.kind != documentStart {
			fail("", mark{}, "did not find expected <document start>", t.start)
		}
		p.next()
		switch t := p.peek(); t.kind {
		case versionDirective, tagDirective, documentStart, documentEnd, streamEnd:
			p.empty(t.start)
		default:
			p.node(true, false)
		}
	default:
		p.readDirectives()
		p.node(true, false)
	}
	if p.peek().kind == documentEnd {
		p.next()
	}
}

func (p *parser) readDirectives() {
	p.directives = map[string]string{}
	version := false
	for {
		switch t := p.peek(); t.kind {
		case versionDirective:
			if version {
				fail("", mark{}, "found duplicate %YAML directive", t.start)
			}
			if t.handle != "1.1" && t.handle != "1.2" {
				fail("", mark{}, "found incompatible YAML document", t.start)
			}
			version = true
		case tagDirective:
			if _, dup := p.directives[t.handle]; dup {
				fail("", mark{}, "found duplicate %TAG directive", t.start)
			}
			p.directives[t.handle] = t.value
		default:
			for handle, prefix := range map[string]string{"!": "!", "!!": yamlTag} {
				if _, ok := p.directives[handle]; !ok {
					p.directives[handle] = prefix
				}
			}
			return
		}
		p.next()
	}
}

func (p *parser) emit(kind eventKind, m mark) {
	p.events = append(p.events, event{kind: kind, mark: m})
}

func (p *parser) empty(m mark) {
	p.events = append(p.events, event{kind: scalarEvent, mark: m, end: m.index, plain: true})
}

func (p *parser) node(block, indentless bool) {
	t := p.peek()
	start := t.start
	if t.kind == aliasToken {
		p.next()
		id, ok := p.anchors[t.value]
		if !ok {
			panic(syntaxError("unknown anchor" + start.at()))
		}
		p.events = append(p.events, event{kind: aliasEvent, mark: start, end: t.end.index, anchor: id})
		return
	}
	var anchor, tag *token
	for t.kind == anchorToken && anchor == nil || t.kind == tagToken && tag == nil {
		read := p.next()
		if t.kind == anchorToken {
			anchor = &read
		} else {
			tag = &read
		}
		t = p.peek()
	}
	e := event{kind: sequenceStartEvent, mark: start}
	for _, prop := range []*token{anchor, tag} {
		if prop != nil {
			e.end = max(e.end, prop.end.index)
		}
	}
	if tag != nil {
		prefix, ok := p.directives[tag.handle]
		if !ok && tag.handle != "" {
			fail("while parsing a node", start, "found undefined tag handle", tag.start)
		}
		full := prefix + tag.value
		e.tag = &full
	}
	var content func()
	switch {
	case indentless && t.kind == blockEntry:
		content = p.indentlessSequence
	case t.kind == scalarToken:
		p.next()
		e.kind, e.value, e.plain, e.end = scalarEvent, t.value, t.plain, t.end.index
	case t.kind == flowSequenceStart:
		content, e.flow = p.flowSequence, true
	case t.kind == flowMappingStart:
		e.kind, content, e.flow = mappingStartEvent, p.flowMapping, true
	case block && t.kind == blockSequenceStart:
		content = p.blockSequence
	case block && t.kind == blockMappingStart:
		e.kind, content = mappingStartEvent, p.blockMapping
	case anchor != nil || tag != nil:
		e.kind, e.plain = scalarEvent, true
	default:
		context := "while parsing a flow node"
		if block {
			context = "while parsing a block node"
		}
		fail(context, start, "did not find expected node content", t.start)
	}
	if anchor != nil {
		// serde_yaml counts distinct names, so redefining one makes the next new
		// anchor reuse its number, and the aliases of both follow the last.
		id := len(p.anchors)
		p.anchors[anchor.value] = id
		p.targets[id] = len(p.events)
	}
	p.events = append(p.events, e)
	if content != nil {
		// serde_yaml stops at 128, whatever comes after. libyaml keeps its states
		// on the heap, but here a hostile document would exhaust the stack.
		if p.depth++; p.depth > 2*maxDepth {
			panic(syntaxError("recursion limit exceeded"))
		}
		content()
		p.depth--
	}
}

// nodeUnless reads a node, or an empty one at m if the next token is a stop.
func (p *parser) nodeUnless(m mark, block, indentless bool, stops ...tokenKind) {
	if slices.Contains(stops, p.peek().kind) {
		p.empty(m)
	} else {
		p.node(block, indentless)
	}
}

func (p *parser) blockSequence() {
	start := p.next().start
	for {
		switch t := p.peek(); t.kind {
		case blockEntry:
			p.next()
			p.nodeUnless(t.end, true, false, blockEntry, blockEnd)
		case blockEnd:
			p.emit(sequenceEndEvent, t.start)
			p.next()
			return
		default:
			fail("while parsing a block collection", start, "did not find expected '-' indicator", t.start)
		}
	}
}

func (p *parser) indentlessSequence() {
	for p.peek().kind == blockEntry {
		p.nodeUnless(p.next().end, true, false, blockEntry, keyToken, valueToken, blockEnd)
	}
	p.emit(sequenceEndEvent, p.peek().start)
}

func (p *parser) blockMapping() {
	start := p.next().start
	for {
		switch t := p.peek(); t.kind {
		case keyToken:
			p.next()
			p.nodeUnless(t.end, true, true, keyToken, valueToken, blockEnd)
			if t = p.peek(); t.kind == valueToken {
				p.next()
				p.nodeUnless(t.end, true, true, keyToken, valueToken, blockEnd)
			} else {
				p.empty(t.start)
			}
		case blockEnd:
			p.emit(mappingEndEvent, t.start)
			p.next()
			return
		default:
			fail("while parsing a block mapping", start, "did not find expected key", t.start)
		}
	}
}

// flowSeparator reads the "," before every entry but the first, and reports
// whether the collection goes on.
func (p *parser) flowSeparator(first bool, end tokenKind, context string, start mark, problem string) bool {
	if t := p.peek(); t.kind != end && !first {
		if t.kind != flowEntry {
			fail(context, start, problem, t.start)
		}
		p.next()
	}
	return p.peek().kind != end
}

func (p *parser) flowSequence() {
	start := p.next().start
	for first := true; p.flowSeparator(first, flowSequenceEnd, "while parsing a flow sequence", start, "did not find expected ',' or ']'"); first = false {
		t := p.peek()
		if t.kind != keyToken {
			p.node(false, false)
			continue
		}
		p.emit(mappingStartEvent, t.start)
		p.next()
		switch t = p.peek(); t.kind {
		case valueToken, flowEntry, flowSequenceEnd:
			p.next() // libyaml drops this token, "[? : a]" and all
			p.empty(t.end)
		default:
			p.node(false, false)
		}
		p.flowValue(flowSequenceEnd)
		p.emit(mappingEndEvent, p.peek().start)
	}
	p.emit(sequenceEndEvent, p.next().start)
}

func (p *parser) flowMapping() {
	start := p.next().start
	for first := true; p.flowSeparator(first, flowMappingEnd, "while parsing a flow mapping", start, "did not find expected ',' or '}'"); first = false {
		if p.peek().kind != keyToken {
			p.node(false, false)
			p.empty(p.peek().start)
			continue
		}
		p.next()
		p.nodeUnless(p.peek().start, false, false, valueToken, flowEntry, flowMappingEnd)
		p.flowValue(flowMappingEnd)
	}
	p.emit(mappingEndEvent, p.next().start)
}

// flowValue reads ": value" or the empty value of a key without one.
func (p *parser) flowValue(end tokenKind) {
	if p.peek().kind != valueToken {
		p.empty(p.peek().start)
		return
	}
	p.next()
	p.nodeUnless(p.peek().start, false, false, flowEntry, end)
}
