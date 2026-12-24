package jsonc

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type kind int

const (
	kRoot kind = iota
	kObject
	kArray
	kProp
	// literals
	kString
	kWord
	kNumber
	kBool
	kNull
	// punctuation and trivia
	kPunct
	kSpace
	kNewline
	kComment
	kEOF
)

type token struct {
	kind       kind
	start, end int
}

type parser struct {
	text  string
	pos   int // scanner position
	tok   token
	depth int
}

// errAt words an error as jsonc-parser does.
func (p *parser) errAt(start int, msg string) error {
	line, column := 1, 1
	for i, c := range p.text[:start] {
		if c == '\n' || (c == '\r' && (i+1 >= len(p.text) || p.text[i+1] != '\n')) {
			line, column = line+1, 1
		} else {
			column++
		}
	}
	return fmt.Errorf("%s on line %d column %d", msg, line, column)
}

func (p *parser) fail(msg string) error { return p.errAt(p.tok.start, msg) }

func (p *parser) skipSpace() {
	for p.pos < len(p.text) {
		c, size := utf8.DecodeRuneInString(p.text[p.pos:])
		if c < 0x80 && !strings.ContainsRune(" \t\n\r\v\f", c) || c >= 0x80 && !unicode.IsSpace(c) {
			return
		}
		p.pos += size
	}
}

// word consumes w unless an identifier character follows it.
func (p *parser) word(w string) bool {
	if !strings.HasPrefix(p.text[p.pos:], w) {
		return false
	}
	if rest := p.text[p.pos+len(w):]; rest != "" {
		c, _ := utf8.DecodeRuneInString(rest)
		if c == '$' || unicode.IsLetter(c) || unicode.IsDigit(c) {
			return false
		}
	}
	p.pos += len(w)
	return true
}

func (p *parser) digits() int {
	n := 0
	for p.pos < len(p.text) && p.text[p.pos] >= '0' && p.text[p.pos] <= '9' {
		p.pos, n = p.pos+1, n+1
	}
	return n
}

func (p *parser) at(c byte) bool { return p.pos < len(p.text) && p.text[p.pos] == c }

// raw reads the next token, comments included.
func (p *parser) raw() (token, error) {
	p.skipSpace()
	start := p.pos
	p.tok = token{kEOF, start, start}
	if p.pos == len(p.text) {
		return p.tok, nil
	}
	done := func(k kind) (token, error) {
		p.tok = token{k, start, p.pos}
		return p.tok, nil
	}
	switch c := p.text[p.pos]; {
	case strings.IndexByte("{}[],:", c) >= 0:
		p.pos++
		return done(kPunct)
	case c == '\'':
		return p.tok, p.fail("Single-quoted strings are not allowed")
	case c == '"':
		if _, err := p.str(); err != nil {
			return p.tok, err
		}
		return done(kString)
	case strings.HasPrefix(p.text[p.pos:], "//"):
		if i := strings.IndexAny(p.text[p.pos:], "\r\n"); i >= 0 {
			p.pos += i
		} else {
			p.pos = len(p.text)
		}
		return done(kComment)
	case strings.HasPrefix(p.text[p.pos:], "/*"):
		i := strings.Index(p.text[p.pos+2:], "*/")
		if i < 0 {
			return p.tok, p.fail("Unterminated comment block")
		}
		p.pos += i + 4
		return done(kComment)
	case c == '/':
		return p.tok, p.fail("Unexpected token")
	case c == '-' || c == '+' || c >= '0' && c <= '9' ||
		c == '.' && p.pos+1 < len(p.text) && p.text[p.pos+1] >= '0' && p.text[p.pos+1] <= '9':
		if err := p.number(); err != nil {
			return p.tok, err
		}
		return done(kNumber)
	case p.word("true"), p.word("false"):
		return done(kBool)
	case p.word("null"):
		return done(kNull)
	}
	for p.pos < len(p.text) {
		c, size := utf8.DecodeRuneInString(p.text[p.pos:])
		if unicode.IsSpace(c) || c == ':' {
			break
		}
		if !(c == '-' || c == '_' || c == '$' || unicode.IsLetter(c) || unicode.IsDigit(c)) {
			return p.tok, p.fail("Unexpected token")
		}
		p.pos += size
	}
	if p.pos == start {
		return p.tok, p.fail("Unexpected token")
	}
	return done(kWord)
}

func (p *parser) number() error {
	switch p.text[p.pos] {
	case '+':
		return p.fail("Unary plus on numbers is not allowed")
	case '-':
		p.pos++
	}
	switch {
	case p.at('0'):
		p.pos++
		if p.at('x') || p.at('X') {
			return p.fail("Hexadecimal numbers are not allowed")
		}
	case p.digits() > 0:
	case p.at('.') && p.pos+1 < len(p.text) && p.text[p.pos+1] >= '0' && p.text[p.pos+1] <= '9':
		return p.fail("Leading or trailing decimal points on numbers are not allowed")
	case p.word("Infinity"), p.word("NaN"):
		return p.fail("Infinity and NaN are not allowed")
	default:
		return p.errAt(p.pos, "Expected digit following negative sign")
	}
	if p.at('.') {
		p.pos++
		if p.digits() == 0 {
			return p.fail("Leading or trailing decimal points on numbers are not allowed")
		}
	}
	if p.at('e') || p.at('E') {
		p.pos++
		signed := p.at('-') || p.at('+')
		if signed {
			p.pos++
		}
		if p.digits() == 0 {
			if signed {
				return p.errAt(p.pos, "Expected digit")
			}
			return p.errAt(p.pos, "Expected plus, minus, or digit in number literal")
		}
	}
	return nil
}

// str reads the string literal at p.pos and decodes it.
func (p *parser) str() (string, error) {
	open := p.pos
	var b strings.Builder
	i := open + 1
	for i < len(p.text) {
		c := p.text[i]
		if c == '"' {
			p.pos = i + 1
			return b.String(), nil
		}
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(p.text) {
			break
		}
		esc := i
		fail := func(msg string) (string, error) { return "", p.errAt(esc, msg) }
		i += 2
		switch e := p.text[esc+1]; e {
		case '"', '\\', '/':
			b.WriteByte(e)
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '\'':
			return fail("Invalid escape in double quote string")
		case 'u':
			hex := func() (rune, bool) {
				if i+4 > len(p.text) {
					return 0, false
				}
				v, err := strconv.ParseUint(p.text[i:i+4], 16, 32)
				i += 4
				return rune(v), err == nil
			}
			digits := func() string { return p.text[i-4 : i] }
			r, ok := hex()
			if !ok {
				return fail("Expected four hex digits")
			}
			if utf16.IsSurrogate(r) {
				high := digits()
				invalid := func(digits, why string) (string, error) {
					return fail(fmt.Sprintf("Invalid unicode escape sequence. '%s (%s)' is not a valid UTF8 character", digits, why))
				}
				if r >= 0xdc00 {
					return invalid(high, "unpaired low surrogate")
				}
				if !strings.HasPrefix(p.text[i:], "\\u") {
					return invalid(high, "unpaired high surrogate")
				}
				i += 2
				low, ok := hex()
				if !ok {
					return fail("Expected four hex digits")
				}
				if low < 0xdc00 || low > 0xdfff {
					return invalid(high, "high surrogate not followed by low surrogate")
				}
				r = utf16.DecodeRune(r, low)
			}
			b.WriteRune(r)
		default:
			return fail("Invalid escape")
		}
	}
	return "", p.errAt(open, "Unterminated string literal")
}

// next reads the next token that is not a comment.
func (p *parser) next() (token, error) {
	for {
		t, err := p.raw()
		if err != nil || t.kind != kComment {
			return t, err
		}
	}
}

func (p *parser) is(t token, c byte) bool { return t.kind == kPunct && p.text[t.start] == c }

func (p *parser) decode(t token) string {
	s, _ := (&parser{text: p.text, pos: t.start}).str()
	return s
}

func (p *parser) unexpected(t token) error {
	switch {
	case p.is(t, ']'):
		return p.fail("Unexpected close bracket")
	case p.is(t, '}'):
		return p.fail("Unexpected close brace")
	case p.is(t, ','):
		return p.fail("Unexpected comma")
	case p.is(t, ':'):
		return p.fail("Unexpected colon")
	case t.kind == kWord:
		return p.fail("Unexpected word")
	}
	return p.fail("Unexpected token")
}

// value parses the value starting at t, of type typ if not nil; container is
// the offset of the enclosing bracket, where serde reports a value cut off by
// the end of input.
func (p *parser) value(t token, container int, typ *Type) (any, error) {
	typed := func(v any) (any, error) {
		if problem := typ.check(v, describeJSONC); problem != "" {
			return nil, p.errAt(t.start, problem)
		}
		return v, nil
	}
	switch {
	case t.kind == kEOF:
		if typ != nil && typ.Optional {
			return nil, nil
		}
		return nil, p.errAt(container, "unexpected end of input")
	case t.kind == kString:
		return typed(p.decode(t))
	case t.kind == kNumber:
		n, ok := number(p.text[t.start:t.end])
		if !ok {
			return nil, p.fail("Number is out of range")
		}
		return typed(n)
	case t.kind == kBool:
		return typed(p.text[t.start] == 't')
	case t.kind == kNull:
		return typed(nil)
	case p.is(t, '{'), p.is(t, '['):
		if p.depth++; p.depth > 512 {
			return nil, p.fail("Maximum nesting depth exceeded")
		}
		defer func() { p.depth-- }()
		if p.is(t, '{') {
			if _, err := typed(&Object{}); err != nil {
				return nil, err
			}
			return p.object(t.start, typ)
		}
		if _, err := typed([]any{}); err != nil {
			return nil, err
		}
		return p.array(t.start, typ)
	}
	return nil, p.unexpected(t)
}

func (p *parser) object(open int, typ *Type) (any, error) {
	o := NewObject()
	seen := map[string]bool{}
	for first := true; ; first = false {
		end := p.tok.end
		t, err := p.next()
		if err != nil {
			return nil, err
		}
		if !first {
			if p.is(t, ',') {
				if t, err = p.next(); err != nil {
					return nil, err
				}
			} else if t.kind == kString || t.kind == kWord || t.kind == kNumber || t.kind == kBool || t.kind == kNull {
				return nil, p.errAt(end, "Expected comma")
			}
		}
		switch {
		case p.is(t, '}'):
			return o, nil
		case t.kind == kEOF:
			return nil, p.fail("Unterminated object")
		case t.kind == kWord || t.kind == kNumber || t.kind == kBool || t.kind == kNull:
			return nil, p.fail("Expected string for object property")
		case t.kind != kString:
			return nil, p.fail("Unexpected token in object")
		}
		key := p.decode(t)
		if f := typ.field(key); f != nil {
			if seen[f.Name] {
				return nil, p.errAt(open, "duplicate field `"+f.Name+"`")
			}
			seen[f.Name] = true
		}
		if t, err = p.next(); err != nil {
			return nil, err
		}
		if !p.is(t, ':') {
			return nil, p.fail("Expected colon after the string or word in object property")
		}
		if t, err = p.next(); err != nil {
			return nil, err
		}
		v, err := p.value(t, open, typ.elem(key))
		if err != nil {
			return nil, err
		}
		o.Set(key, v)
	}
}

func (p *parser) array(open int, typ *Type) (any, error) {
	out := []any{}
	t, err := p.next()
	for {
		switch {
		case err != nil:
			return nil, err
		case p.is(t, ']'):
			return out, nil
		case t.kind == kEOF:
			return nil, p.fail("Unterminated array")
		}
		v, err2 := p.value(t, open, typ.elem(""))
		if err2 != nil {
			return nil, err2
		}
		out = append(out, v)
		end := p.tok.end
		t, err = p.next()
		switch {
		case err != nil:
		case p.is(t, ','):
			t, err = p.next()
		case t.kind == kString || t.kind == kNumber || t.kind == kBool || t.kind == kNull ||
			p.is(t, '{') || p.is(t, '['):
			return nil, p.errAt(end, "Expected comma")
		}
	}
}

// Parse returns the document's value, nil for an empty document or null.
func Parse(text string) (any, error) { return ParseTyped(text, nil) }

// ParseTyped is Parse for a document that must be of type typ.
func ParseTyped(text string, typ *Type) (any, error) {
	if !utf8.ValidString(text) {
		return nil, errors.New("stream did not contain valid UTF-8")
	}
	p := &parser{text: text}
	t, err := p.next()
	if err != nil || t.kind == kEOF {
		return nil, err
	}
	v, err := p.value(t, t.start, typ)
	if err != nil {
		return nil, err
	}
	if t, err = p.next(); err != nil {
		return nil, err
	}
	if t.kind != kEOF {
		return nil, p.fail("Text cannot contain more than one JSON value")
	}
	return v, nil
}
