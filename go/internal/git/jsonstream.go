package git

import (
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

var errInvalidJSON = errors.New("invalid JSON")

// maxJSONDepth is serde_json's recursion limit: it refuses the 128th nested
// array or object.
const maxJSONDepth = 127

// decodeDocument runs decode over exactly one JSON value, as strict as serde
// about UTF-8, nesting and trailing bytes.
func decodeDocument(r io.Reader, decode func(*json.Decoder) error) error {
	d := json.NewDecoder(&serdeReader{r: r})
	d.UseNumber()
	if err := decode(d); err != nil {
		return errInvalidJSON
	}
	if _, err := d.Token(); err != io.EOF {
		return errInvalidJSON
	}
	return nil
}

// elements consumes the next value. When it opens with open, item is called once
// per element and must consume it; any other value is skipped.
func elements(d *json.Decoder, open json.Delim, item func() error) (bool, error) {
	token, err := d.Token()
	if err != nil {
		return false, err
	}
	if token != open {
		return false, skipRest(d, token)
	}
	for d.More() {
		if err := item(); err != nil {
			return true, err
		}
	}
	_, err = d.Token()
	return true, err
}

// members is elements for an object: member consumes the value of key.
func members(d *json.Decoder, member func(key string) error) (bool, error) {
	return elements(d, '{', func() error {
		token, err := d.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return errInvalidJSON
		}
		return member(key)
	})
}

func skipValue(d *json.Decoder) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	return skipRest(d, token)
}

// skipRest consumes what follows the first token of a value, holding one token
// at a time.
func skipRest(d *json.Decoder, first json.Token) error {
	depth := 0
	for token := first; ; {
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
		var err error
		if token, err = d.Token(); err != nil {
			return err
		}
	}
}

// serdeReader fails on what serde refuses and encoding/json lets through:
// invalid UTF-8, which it would silently replace, and deep nesting, which its
// Token never limits.
type serdeReader struct {
	r                 io.Reader
	tail              []byte // a rune split across reads
	depth             int
	inString, escaped bool
}

func (s *serdeReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	for _, c := range p[:n] {
		switch {
		case s.escaped:
			s.escaped = false
		case s.inString:
			s.escaped, s.inString = c == '\\', c != '"'
		case c == '"':
			s.inString = true
		case c == '{' || c == '[':
			if s.depth++; s.depth > maxJSONDepth {
				return 0, errInvalidJSON
			}
		case c == '}' || c == ']':
			s.depth--
		}
	}
	data := p[:n]
	if len(s.tail) > 0 {
		data = append(s.tail, data...)
	}
	cut := len(data)
	for i := len(data) - 1; i >= max(0, len(data)-utf8.UTFMax); i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				cut = i
			}
			break
		}
	}
	if !utf8.Valid(data[:cut]) || (err == io.EOF && cut < len(data)) {
		return 0, errInvalidJSON
	}
	s.tail = append([]byte(nil), data[cut:]...)
	return n, err
}
