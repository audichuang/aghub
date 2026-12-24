package skill

// The scanner half of a libyaml port (after unsafe-libyaml 0.2.11, which
// serde_yaml uses). go-yaml, although a libyaml port too, tracks comments,
// accepts different input and drops a lone "!", so its verdicts and messages
// are not the Rust ones.

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// yamlMark is a zero-based position.
type yamlMark struct{ index, line, column int }

type yamlTokenKind int

const (
	tokStreamEnd yamlTokenKind = iota
	tokVersionDirective
	tokTagDirective
	tokDocumentStart
	tokDocumentEnd
	tokBlockSequenceStart
	tokBlockMappingStart
	tokBlockEnd
	tokFlowSequenceStart
	tokFlowSequenceEnd
	tokFlowMappingStart
	tokFlowMappingEnd
	tokBlockEntry
	tokFlowEntry
	tokKey
	tokValue
	tokAlias
	tokAnchor
	tokTag
	tokScalar
)

type yamlToken struct {
	kind         yamlTokenKind
	start, end   yamlMark
	value        string // scalar, anchor or alias name, or tag handle
	suffix       string // tag suffix
	plain        bool   // scalar style
	major, minor int    // version directive
}

// yamlError is a reader, scanner or parser failure; it is thrown with panic and
// recovered in loadYAML and followed.
type yamlError struct {
	problem     string
	mark        yamlMark
	offset      int // reader errors have only this
	context     string
	contextMark yamlMark
}

func (e *yamlError) Error() string {
	message := e.problem
	if at := e.mark.String(); at != "" {
		message += at
	} else if e.offset != 0 {
		message += " at position " + strconv.Itoa(e.offset)
	}
	if e.context != "" {
		message += ", " + e.context
		if e.contextMark.line != e.mark.line || e.contextMark.column != e.mark.column {
			message += e.contextMark.String()
		}
	}
	return message
}

// String is how serde_yaml appends a mark to a message: nothing at the origin.
func (m yamlMark) String() string {
	if m.line == 0 && m.column == 0 {
		return ""
	}
	return " at line " + strconv.Itoa(m.line+1) + " column " + strconv.Itoa(m.column+1)
}

type simpleKey struct {
	possible, required bool
	token              int
	mark               yamlMark
}

type yamlScanner struct {
	data    string
	limit   int // bytes decoded so far
	unread  int // characters decoded but not consumed
	drained bool
	mark    yamlMark

	tokens    []yamlToken
	parsed    int // tokens consumed
	available bool

	indent     int
	indents    []int
	flow       int
	keyAllowed bool
	keys       []simpleKey
	firstKey   int // no key before this one is possible
}

func newYAMLScanner(text string) yamlScanner {
	return yamlScanner{data: text, indent: -1, keyAllowed: true, keys: make([]simpleKey, 1), firstKey: 1}
}

func (s *yamlScanner) fail(context string, mark yamlMark, problem string) {
	panic(&yamlError{problem: problem, mark: s.mark, context: context, contextMark: mark})
}

// cache decodes ahead. Input is read in 16 KiB steps because a control character
// is reported when its step is decoded, before earlier syntax errors.
func (s *yamlScanner) cache(n int) {
	for s.unread < n && !s.drained {
		end := min(len(s.data), s.limit+16384)
		s.drained = s.limit == len(s.data)
		for s.limit < end {
			r, width := utf8.DecodeRuneInString(s.data[s.limit:])
			if s.limit+width > end {
				break
			}
			if !(r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0x7E || r == 0x85 || r >= 0xA0 && r <= 0xFFFD || r >= 0x10000) {
				panic(&yamlError{problem: "control characters are not allowed", offset: s.limit})
			}
			s.limit += width
			s.unread++
		}
	}
}

// at is the byte i after the current position, 0 past the end.
func (s *yamlScanner) at(i int) byte {
	if s.mark.index+i < len(s.data) {
		return s.data[s.mark.index+i]
	}
	return 0
}

func (s *yamlScanner) rest() string { return s.data[min(s.mark.index, len(s.data)):] }

func (s *yamlScanner) blankAt(i int) bool { return s.at(i) == ' ' || s.at(i) == '\t' }

// breakWidth is the byte length of the line break at i, or 0.
func (s *yamlScanner) breakWidth(i int) int {
	switch {
	case s.at(i) == '\r' && s.at(i+1) == '\n':
		return 2
	case s.at(i) == '\r' || s.at(i) == '\n':
		return 1
	case s.at(i) == 0xC2 && s.at(i+1) == 0x85:
		return 2
	case s.at(i) == 0xE2 && s.at(i+1) == 0x80 && (s.at(i+2) == 0xA8 || s.at(i+2) == 0xA9):
		return 3
	}
	return 0
}

func (s *yamlScanner) isBreak() bool       { return s.breakWidth(0) != 0 }
func (s *yamlScanner) breakzAt(i int) bool { return s.at(i) == 0 || s.breakWidth(i) != 0 }
func (s *yamlScanner) blankzAt(i int) bool { return s.blankAt(i) || s.breakzAt(i) }
func (s *yamlScanner) isAlpha() bool       { return isTagWord(s.at(0)) }
func (s *yamlScanner) oneOf(set string) bool {
	return s.at(0) != 0 && strings.IndexByte(set, s.at(0)) >= 0
}

func isTagWord(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' || c == '_' || c == '-'
}

// take consumes one character and returns it.
func (s *yamlScanner) take() string {
	_, width := utf8.DecodeRuneInString(s.rest())
	text := s.rest()[:width]
	s.mark.index += width
	s.mark.column++
	s.unread--
	return text
}

// takeBreak consumes a line break, if there is one, and returns it normalized.
func (s *yamlScanner) takeBreak() string {
	width := s.breakWidth(0)
	if width == 0 {
		return ""
	}
	text := s.rest()[:width]
	s.unread--
	if text == "\r\n" {
		s.unread--
	}
	s.mark = yamlMark{index: s.mark.index + width, line: s.mark.line + 1}
	if width == 3 {
		return text
	}
	return "\n"
}

func (s *yamlScanner) takeBlanks() {
	for s.cache(1); s.blankAt(0); s.cache(1) {
		s.take()
	}
}

// takeComment consumes a comment, if there is one, up to the line break.
func (s *yamlScanner) takeComment() {
	if s.at(0) == '#' {
		for !s.breakzAt(0) {
			s.take()
			s.cache(1)
		}
	}
}

func (s *yamlScanner) peek() yamlToken {
	if !s.available {
		for s.needMoreTokens() {
			s.fetchToken()
		}
		s.available = true
	}
	return s.tokens[0]
}

func (s *yamlScanner) drop() {
	s.available = false
	s.parsed++
	s.tokens = s.tokens[1:]
}

func (s *yamlScanner) needMoreTokens() bool {
	if len(s.tokens) == 0 {
		return true
	}
	s.expireKeys()
	return slices.ContainsFunc(s.keys[s.firstKey:], func(k simpleKey) bool { return k.possible && k.token == s.parsed })
}

func (s *yamlScanner) push(kind yamlTokenKind, start yamlMark) {
	s.tokens = append(s.tokens, yamlToken{kind: kind, start: start, end: s.mark})
}

// indicator consumes width characters as one token.
func (s *yamlScanner) indicator(kind yamlTokenKind, width int) {
	start := s.mark
	for range width {
		s.take()
	}
	s.push(kind, start)
}

func (s *yamlScanner) fetchToken() {
	s.toNextToken()
	s.expireKeys()
	s.unroll(s.mark.column)
	s.cache(4)
	c := s.at(0)
	document := func(marker string) bool {
		return s.mark.column == 0 && strings.HasPrefix(s.rest(), marker) && s.blankzAt(3)
	}
	flowOrBlank := s.flow != 0 || s.blankzAt(1)
	switch {
	case c == 0:
		if s.mark.column != 0 {
			s.mark.column = 0
			s.mark.line++
		}
		s.unroll(-1)
		s.removeKey()
		s.keyAllowed = false
		s.push(tokStreamEnd, s.mark)
	case s.mark.column == 0 && c == '%':
		s.unroll(-1)
		s.removeKey()
		s.keyAllowed = false
		s.tokens = append(s.tokens, s.directive())
	case document("---"), document("..."):
		s.unroll(-1)
		s.removeKey()
		s.keyAllowed = false
		if c == '-' {
			s.indicator(tokDocumentStart, 3)
		} else {
			s.indicator(tokDocumentEnd, 3)
		}
	case c == '[' || c == '{':
		s.saveKey()
		s.keys = append(s.keys, simpleKey{})
		s.flow++
		s.keyAllowed = true
		if c == '[' {
			s.indicator(tokFlowSequenceStart, 1)
		} else {
			s.indicator(tokFlowMappingStart, 1)
		}
	case c == ']' || c == '}':
		s.removeKey()
		if s.flow != 0 {
			s.flow--
			s.keys = s.keys[:len(s.keys)-1]
			s.firstKey = min(s.firstKey, len(s.keys))
		}
		s.keyAllowed = false
		if c == ']' {
			s.indicator(tokFlowSequenceEnd, 1)
		} else {
			s.indicator(tokFlowMappingEnd, 1)
		}
	case c == ',':
		s.removeKey()
		s.keyAllowed = true
		s.indicator(tokFlowEntry, 1)
	case c == '-' && s.blankzAt(1):
		s.startBlock(tokBlockSequenceStart, "block sequence entries are not allowed in this context")
		s.removeKey()
		s.keyAllowed = true
		s.indicator(tokBlockEntry, 1)
	case c == '?' && flowOrBlank:
		s.startBlock(tokBlockMappingStart, "mapping keys are not allowed in this context")
		s.removeKey()
		s.keyAllowed = s.flow == 0
		s.indicator(tokKey, 1)
	case c == ':' && flowOrBlank:
		s.fetchValue()
	case c == '*' || c == '&':
		s.saveKey()
		s.keyAllowed = false
		s.tokens = append(s.tokens, s.anchor())
	case c == '!':
		s.saveKey()
		s.keyAllowed = false
		s.tokens = append(s.tokens, s.tag())
	case (c == '|' || c == '>') && s.flow == 0:
		s.removeKey()
		s.keyAllowed = true
		s.tokens = append(s.tokens, s.blockScalar(c == '|'))
	case c == '\'' || c == '"':
		s.saveKey()
		s.keyAllowed = false
		s.tokens = append(s.tokens, s.flowScalar(c))
	case !s.blankzAt(0) && !s.oneOf("-?:,[]{}#&*!|>'\"%@`"), c == '-' && !s.blankAt(1), s.flow == 0 && (c == '?' || c == ':') && !s.blankzAt(1):
		s.saveKey()
		s.keyAllowed = false
		s.tokens = append(s.tokens, s.plainScalar())
	default:
		s.fail("while scanning for the next token", s.mark, "found character that cannot start any token")
	}
}

func (s *yamlScanner) toNextToken() {
	for {
		s.cache(1)
		if s.mark.column == 0 && strings.HasPrefix(s.rest(), "\uFEFF") {
			s.take()
		}
		s.cache(1)
		for s.at(0) == ' ' || (s.flow != 0 || !s.keyAllowed) && s.at(0) == '\t' {
			s.take()
			s.cache(1)
		}
		s.takeComment()
		if !s.isBreak() {
			return
		}
		s.cache(2)
		s.takeBreak()
		if s.flow == 0 {
			s.keyAllowed = true
		}
	}
}

// expireKeys drops candidates for "key: value" that span lines or 1024 bytes.
func (s *yamlScanner) expireKeys() {
	for i := s.firstKey; i < len(s.keys); i++ {
		k := &s.keys[i]
		if k.possible && (k.mark.line < s.mark.line || k.mark.index+1024 < s.mark.index) {
			if k.required {
				s.fail("while scanning a simple key", k.mark, "could not find expected ':'")
			}
			k.possible = false
			if i == s.firstKey {
				s.firstKey++
			}
		}
	}
}

func (s *yamlScanner) saveKey() {
	if s.keyAllowed {
		s.removeKey()
		s.keys[len(s.keys)-1] = simpleKey{
			possible: true, required: s.flow == 0 && s.indent == s.mark.column,
			token: s.parsed + len(s.tokens), mark: s.mark,
		}
		s.firstKey = min(s.firstKey, len(s.keys)-1)
	}
}

func (s *yamlScanner) removeKey() {
	k := &s.keys[len(s.keys)-1]
	if k.possible && k.required {
		s.fail("while scanning a simple key", k.mark, "could not find expected ':'")
	}
	k.possible = false
}

// startBlock opens a block collection at an indicator, where one is allowed.
func (s *yamlScanner) startBlock(kind yamlTokenKind, notAllowed string) {
	if s.flow == 0 {
		if !s.keyAllowed {
			s.fail("", yamlMark{}, notAllowed)
		}
		s.roll(s.mark, s.parsed+len(s.tokens), kind)
	}
}

// roll opens a block collection at mark, before token number.
func (s *yamlScanner) roll(mark yamlMark, number int, kind yamlTokenKind) {
	if s.flow == 0 && s.indent < mark.column {
		s.indents = append(s.indents, s.indent)
		s.indent = mark.column
		s.tokens = slices.Insert(s.tokens, number-s.parsed, yamlToken{kind: kind, start: mark, end: mark})
	}
}

func (s *yamlScanner) unroll(column int) {
	for s.flow == 0 && s.indent > column {
		s.push(tokBlockEnd, s.mark)
		s.indent = s.indents[len(s.indents)-1]
		s.indents = s.indents[:len(s.indents)-1]
	}
}

func (s *yamlScanner) fetchValue() {
	if k := &s.keys[len(s.keys)-1]; k.possible {
		s.tokens = slices.Insert(s.tokens, k.token-s.parsed, yamlToken{kind: tokKey, start: k.mark, end: k.mark})
		s.roll(k.mark, k.token, tokBlockMappingStart)
		k.possible = false
		s.keyAllowed = false
	} else {
		s.startBlock(tokBlockMappingStart, "mapping values are not allowed in this context")
		s.keyAllowed = s.flow == 0
	}
	s.indicator(tokValue, 1)
}

func (s *yamlScanner) directive() yamlToken {
	const context = "while scanning a directive"
	t := yamlToken{start: s.mark}
	s.take()
	name := s.words()
	switch {
	case name == "":
		s.fail(context, t.start, "could not find expected directive name")
	case !s.blankzAt(0):
		s.fail(context, t.start, "found unexpected non-alphabetical character")
	case name == "YAML":
		t.kind = tokVersionDirective
		s.takeBlanks()
		t.major = s.versionNumber(t.start)
		if s.at(0) != '.' {
			s.fail("while scanning a %YAML directive", t.start, "did not find expected digit or '.' character")
		}
		s.take()
		t.minor = s.versionNumber(t.start)
	case name == "TAG":
		t.kind = tokTagDirective
		s.takeBlanks()
		t.value = s.tagHandle(true, t.start)
		s.cache(1)
		if !s.blankAt(0) {
			s.fail("while scanning a %TAG directive", t.start, "did not find expected whitespace")
		}
		s.takeBlanks()
		t.suffix = s.tagURI(true, true, "", t.start)
		s.cache(1)
		if !s.blankzAt(0) {
			s.fail("while scanning a %TAG directive", t.start, "did not find expected whitespace or line break")
		}
	default:
		s.fail(context, t.start, "found unknown directive name")
	}
	t.end = s.mark
	s.takeBlanks()
	s.takeComment()
	if !s.breakzAt(0) {
		s.fail(context, t.start, "did not find expected comment or line break")
	}
	s.cache(2)
	s.takeBreak()
	return t
}

// words reads letters, digits, "_" and "-".
func (s *yamlScanner) words() string {
	from := s.mark.index
	for s.cache(1); s.isAlpha(); s.cache(1) {
		s.take()
	}
	return s.data[from:s.mark.index]
}

func (s *yamlScanner) versionNumber(start yamlMark) int {
	const context = "while scanning a %YAML directive"
	value, length := 0, 0
	for s.cache(1); s.at(0) >= '0' && s.at(0) <= '9'; s.cache(1) {
		if length++; length > 9 {
			s.fail(context, start, "found extremely long version number")
		}
		value = value*10 + int(s.at(0)-'0')
		s.take()
	}
	if length == 0 {
		s.fail(context, start, "did not find expected version number")
	}
	return value
}

func (s *yamlScanner) anchor() yamlToken {
	t := yamlToken{kind: tokAnchor, start: s.mark}
	context := "while scanning an anchor"
	if s.at(0) == '*' {
		t.kind, context = tokAlias, "while scanning an alias"
	}
	s.take()
	t.value = s.words()
	t.end = s.mark
	if t.value == "" || !s.blankzAt(0) && !s.oneOf("?:,]}%@`") {
		s.fail(context, t.start, "did not find expected alphabetic or numeric character")
	}
	return t
}

func (s *yamlScanner) tag() yamlToken {
	const context = "while scanning a tag"
	t := yamlToken{kind: tokTag, start: s.mark}
	s.cache(2)
	if s.at(1) == '<' {
		s.take()
		s.take()
		t.suffix = s.tagURI(true, false, "", t.start)
		if s.at(0) != '>' {
			s.fail(context, t.start, "did not find the expected '>'")
		}
		s.take()
	} else if t.value = s.tagHandle(false, t.start); len(t.value) > 1 && strings.HasSuffix(t.value, "!") {
		t.suffix = s.tagURI(false, false, "", t.start)
	} else {
		t.suffix = s.tagURI(false, false, t.value, t.start)
		t.value = "!"
		if t.suffix == "" {
			t.value, t.suffix = "", "!"
		}
	}
	s.cache(1)
	if !s.blankzAt(0) && (s.flow == 0 || s.at(0) != ',') {
		s.fail(context, t.start, "did not find expected whitespace or line break")
	}
	t.end = s.mark
	return t
}

func (s *yamlScanner) tagHandle(directive bool, start yamlMark) string {
	s.cache(1)
	if s.at(0) != '!' {
		context := "while scanning a tag"
		if directive {
			context = "while scanning a tag directive"
		}
		s.fail(context, start, "did not find expected '!'")
	}
	handle := s.take() + s.words()
	if s.at(0) == '!' {
		handle += s.take()
	} else if directive && handle != "!" {
		s.fail("while parsing a tag directive", start, "did not find expected '!'")
	}
	return handle
}

// tagURI reads a URI; head is a handle that turned out to be its beginning. The
// result ends at a NUL, as the C string it is in Rust does.
func (s *yamlScanner) tagURI(full, directive bool, head string, start yamlMark) string {
	context := "while parsing a tag"
	if directive {
		context = "while parsing a %TAG directive"
	}
	var uri strings.Builder
	length := len(head)
	if length > 0 {
		uri.WriteString(head[1:])
	}
	for s.cache(1); s.isAlpha() || s.oneOf(";/?:@&=+$.%!~*'()") || full && s.oneOf(",[]"); s.cache(1) {
		if s.at(0) == '%' {
			s.uriEscape(&uri, context, start)
		} else {
			uri.WriteString(s.take())
		}
		length++
	}
	if length == 0 {
		s.fail(context, start, "did not find expected tag URI")
	}
	text, _, _ := strings.Cut(uri.String(), "\x00")
	return text
}

// uriEscape reads the %XX octets of one UTF-8 sequence.
func (s *yamlScanner) uriEscape(uri *strings.Builder, context string, start yamlMark) {
	for width := 0; ; {
		s.cache(3)
		octet, ok := s.hex(1, 2)
		if s.at(0) != '%' || !ok {
			s.fail(context, start, "did not find URI escaped octet")
		}
		if width == 0 {
			switch {
			case octet&0x80 == 0:
				width = 1
			case octet&0xE0 == 0xC0:
				width = 2
			case octet&0xF0 == 0xE0:
				width = 3
			case octet&0xF8 == 0xF0:
				width = 4
			default:
				s.fail(context, start, "found an incorrect leading UTF-8 octet")
			}
		} else if octet&0xC0 != 0x80 {
			s.fail(context, start, "found an incorrect trailing UTF-8 octet")
		}
		uri.WriteByte(byte(octet))
		for range 3 {
			s.take()
		}
		if width--; width == 0 {
			return
		}
	}
}

// hex reads n hexadecimal digits from offset i on, without consuming them.
func (s *yamlScanner) hex(i, n int) (value uint32, ok bool) {
	for ; n > 0; n-- {
		digit := strings.IndexByte("0123456789abcdef", s.at(i)|0x20)
		if c := s.at(i); digit < 0 || c < '0' {
			return 0, false
		}
		value = value<<4 | uint32(digit)
		i++
	}
	return value, true
}

func (s *yamlScanner) blockScalar(literal bool) yamlToken {
	const context = "while scanning a block scalar"
	t := yamlToken{kind: tokScalar, start: s.mark}
	s.take()
	var chomp byte
	increment := 0
	// The two indicators come in either order.
	for range 2 {
		s.cache(1)
		switch c := s.at(0); {
		case chomp == 0 && (c == '+' || c == '-'):
			chomp = c
			s.take()
		case increment == 0 && c >= '0' && c <= '9':
			if c == '0' {
				s.fail(context, t.start, "found an indentation indicator equal to 0")
			}
			increment = int(c - '0')
			s.take()
		}
	}
	s.takeBlanks()
	s.takeComment()
	if !s.breakzAt(0) {
		s.fail(context, t.start, "did not find expected comment or line break")
	}
	s.cache(2)
	s.takeBreak()

	t.end = s.mark
	indent := 0
	if increment != 0 {
		indent = max(s.indent, 0) + increment
	}
	var text strings.Builder
	leading, trailing := "", s.blockBreaks(&indent, &t)
	leadingBlank := false
	for s.cache(1); s.mark.column == indent && s.at(0) != 0; s.cache(1) {
		if !literal && strings.HasPrefix(leading, "\n") && !leadingBlank && !s.blankAt(0) {
			if trailing == "" {
				text.WriteByte(' ')
			}
		} else {
			text.WriteString(leading)
		}
		text.WriteString(trailing)
		leadingBlank = s.blankAt(0)
		for !s.breakzAt(0) {
			text.WriteString(s.take())
			s.cache(1)
		}
		s.cache(2)
		leading = s.takeBreak()
		trailing = s.blockBreaks(&indent, &t)
	}
	if chomp != '-' {
		text.WriteString(leading)
	}
	if chomp == '+' {
		text.WriteString(trailing)
	}
	t.value = text.String()
	return t
}

// blockBreaks eats indentation and empty lines, detecting the indentation if it
// is still 0, and returns the line breaks.
func (s *yamlScanner) blockBreaks(indent *int, t *yamlToken) string {
	var breaks strings.Builder
	deepest := 0
	t.end = s.mark
	for {
		s.cache(1)
		for (*indent == 0 || s.mark.column < *indent) && s.at(0) == ' ' {
			s.take()
			s.cache(1)
		}
		deepest = max(deepest, s.mark.column)
		if (*indent == 0 || s.mark.column < *indent) && s.at(0) == '\t' {
			s.fail("while scanning a block scalar", t.start, "found a tab character where an indentation space is expected")
		}
		if !s.isBreak() {
			break
		}
		s.cache(2)
		breaks.WriteString(s.takeBreak())
		t.end = s.mark
	}
	if *indent == 0 {
		*indent = max(deepest, s.indent+1, 1)
	}
	return breaks.String()
}

// folding collects the white space between two words of a flow scalar.
type folding struct {
	broken           bool // a line break was seen
	leading          string
	spaces, trailing strings.Builder
}

// add consumes one blank or line break.
func (f *folding) add(s *yamlScanner) {
	switch {
	case s.blankAt(0) && f.broken:
		s.take()
	case s.blankAt(0):
		f.spaces.WriteString(s.take())
	default:
		s.cache(2)
		if !f.broken {
			f.leading, f.broken = s.takeBreak(), true
		} else {
			f.trailing.WriteString(s.takeBreak())
		}
	}
}

// text is the folded white space.
func (f *folding) text() string {
	switch {
	case !f.broken:
		return f.spaces.String()
	case !strings.HasPrefix(f.leading, "\n"):
		return f.leading + f.trailing.String()
	case f.trailing.Len() == 0:
		return " "
	}
	return f.trailing.String()
}

func (s *yamlScanner) atDocumentMarker() bool {
	return s.mark.column == 0 && (strings.HasPrefix(s.rest(), "---") || strings.HasPrefix(s.rest(), "...")) && s.blankzAt(3)
}

func (s *yamlScanner) flowScalar(quote byte) yamlToken {
	const context = "while scanning a quoted scalar"
	t := yamlToken{kind: tokScalar, start: s.mark}
	s.take()
	var text strings.Builder
	for {
		s.cache(4)
		if s.atDocumentMarker() {
			s.fail(context, t.start, "found unexpected document indicator")
		}
		if s.at(0) == 0 {
			s.fail(context, t.start, "found unexpected end of stream")
		}
		s.cache(2)
		var space folding
		for !s.blankzAt(0) {
			if quote == '\'' && s.at(0) == '\'' && s.at(1) == '\'' {
				text.WriteString(s.take())
				s.take()
			} else if s.at(0) == quote {
				break
			} else if quote == '"' && s.at(0) == '\\' {
				if s.breakWidth(1) != 0 {
					s.cache(3)
					s.take()
					s.takeBreak()
					space.broken = true
					break
				}
				s.escape(&text, t.start)
			} else {
				text.WriteString(s.take())
			}
			s.cache(2)
		}
		s.cache(1)
		if s.at(0) == quote {
			break
		}
		for ; s.blankAt(0) || s.isBreak(); s.cache(1) {
			space.add(s)
		}
		text.WriteString(space.text())
	}
	s.take()
	t.end = s.mark
	t.value = text.String()
	return t
}

var yamlEscapes = map[byte]string{
	'0': "\x00", 'a': "\a", 'b': "\b", 't': "\t", '\t': "\t", 'n': "\n", 'v': "\v", 'f': "\f", 'r': "\r", 'e': "\x1b",
	' ': " ", '"': `"`, '/': "/", '\\': `\`, 'N': "\u0085", '_': "\u00a0", 'L': "\u2028", 'P': "\u2029",
}

func (s *yamlScanner) escape(text *strings.Builder, start yamlMark) {
	const context = "while parsing a quoted scalar"
	short, ok := yamlEscapes[s.at(1)]
	digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[s.at(1)]
	if !ok && digits == 0 {
		s.fail(context, start, "found unknown escape character")
	}
	s.take()
	s.take()
	if ok {
		text.WriteString(short)
		return
	}
	s.cache(digits)
	value, ok := s.hex(0, digits)
	if !ok {
		s.fail(context, start, "did not find expected hexadecimal number")
	}
	if value >= 0xD800 && value <= 0xDFFF || value > 0x10FFFF {
		s.fail(context, start, "found invalid Unicode character escape code")
	}
	text.WriteRune(rune(value))
	for range digits {
		s.take()
	}
}

func (s *yamlScanner) plainScalar() yamlToken {
	const context = "while scanning a plain scalar"
	t := yamlToken{kind: tokScalar, start: s.mark, end: s.mark, plain: true}
	indent := s.indent + 1
	var text strings.Builder
	var space folding
	for {
		s.cache(4)
		if s.atDocumentMarker() || s.at(0) == '#' {
			break
		}
		for !s.blankzAt(0) {
			if s.flow != 0 && s.at(0) == ':' && s.at(1) != 0 && strings.IndexByte(",?[]{}", s.at(1)) >= 0 {
				s.fail(context, t.start, "found unexpected ':'")
			}
			if s.at(0) == ':' && s.blankzAt(1) || s.flow != 0 && s.oneOf(",[]{}") {
				break
			}
			text.WriteString(space.text())
			space = folding{}
			text.WriteString(s.take())
			t.end = s.mark
			s.cache(2)
		}
		if !s.blankAt(0) && !s.isBreak() {
			break
		}
		s.cache(1)
		for ; s.blankAt(0) || s.isBreak(); s.cache(1) {
			if space.broken && s.mark.column < indent && s.at(0) == '\t' {
				s.fail(context, t.start, "found a tab character that violates indentation")
			}
			space.add(s)
		}
		if s.flow == 0 && s.mark.column < indent {
			break
		}
	}
	if space.broken {
		s.keyAllowed = true
	}
	t.value = text.String()
	return t
}
