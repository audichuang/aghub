package settings

import "strings"

// The same reader, driven by a description of the serde type wanted, so that
// other files the Rust build reads into derived structs (the skill locks) get
// its wording too.

// Kind is what a Shape wants.
type Kind int

// The kinds: String, u32, bool, Vec<String>, BTreeMap<String, Elem>, and a
// derived struct with a flattened catch-all.
const (
	String Kind = iota
	U32
	Bool
	Strings
	Map
	Struct
	anyValue
)

// Shape is a serde type.
type Shape struct {
	Kind     Kind
	Optional bool    // Option<T>: null or absent is None
	Elem     *Shape  // Map
	Name     string  // Struct
	Fields   []Field // Struct, in declaration order
}

// Field is one named member of a struct.
type Field struct {
	Name string
	Shape
}

// Check is what serde_json says about reading data into shape, nil if it can.
func Check(data []byte, shape Shape) error {
	r := &reader{data: data}
	if err := r.value(shape, 0); err != nil {
		return err
	}
	if _, more := r.peek(); more {
		return r.failNext("trailing characters")
	}
	return nil
}

func (r *reader) value(s Shape, depth int) error {
	c, ok := r.peek()
	if !ok {
		return r.failNext("EOF while parsing a value")
	}
	if s.Optional && c == 'n' {
		r.pos++
		return r.ident("ull")
	}
	// serde_json's recursion limit.
	if c == '[' || c == '{' {
		if depth++; depth >= 128 {
			return r.failNext("recursion limit exceeded")
		}
	}
	number := c == '-' || c >= '0' && c <= '9'
	switch s.Kind {
	case String:
		if c != '"' {
			return r.invalidType("a string")
		}
		r.pos++
		_, err := r.str(true)
		return err
	case Bool:
		if c != 't' && c != 'f' {
			return r.invalidType("a boolean")
		}
		r.pos++
		return r.ident(map[byte]string{'t': "rue", 'f': "alse"}[c])
	case U32:
		if !number {
			return r.invalidType("u32")
		}
		start := r.pos
		got, err := r.number()
		if err != nil {
			return err
		}
		if !strings.HasPrefix(got, "integer ") {
			return r.fail("invalid type: " + got + ", expected u32")
		}
		if n := string(r.data[start:r.pos]); n[0] == '-' || len(n) > 10 || len(n) == 10 && n > "4294967295" {
			return r.fail("invalid value: " + got + ", expected u32")
		}
		return nil
	case Strings:
		if c != '[' {
			return r.invalidType("a sequence")
		}
		return r.elements(func() error { return r.value(Shape{Kind: String}, depth) })
	case Map:
		if c != '{' {
			return r.invalidType("a map")
		}
		return r.members(func(string) error { return r.colonValue(*s.Elem, depth) })
	case Struct:
		if c != '{' {
			return r.invalidType("struct " + s.Name)
		}
		return r.structure(s, depth)
	}
	switch {
	case c == '{':
		return r.members(func(string) error { return r.colonValue(s, depth) })
	case c == '[':
		return r.elements(func() error { return r.value(s, depth) })
	case c == '"':
		r.pos++
		_, err := r.str(true)
		return err
	case number:
		_, err := r.number()
		return err
	case c == 'n':
		r.pos++
		return r.ident("ull")
	case c == 't' || c == 'f':
		return r.value(Shape{Kind: Bool}, depth)
	}
	return r.failNext("expected value")
}

func (r *reader) structure(s Shape, depth int) error {
	seen := map[string]bool{}
	err := r.members(func(key string) error {
		for _, f := range s.Fields {
			if f.Name != key {
				continue
			}
			if seen[key] {
				// serde_json still tries to close the object before it
				// takes the position.
				if c, _ := r.peek(); c == '}' {
					r.pos++
				}
				return r.fail("duplicate field `" + key + "`")
			}
			seen[key] = true
			return r.colonValue(f.Shape, depth)
		}
		return r.colonValue(Shape{Kind: anyValue}, depth)
	})
	if err != nil {
		return err
	}
	for _, f := range s.Fields {
		if !f.Optional && !seen[f.Name] {
			return r.fail("missing field `" + f.Name + "`")
		}
	}
	return nil
}

func (r *reader) colonValue(s Shape, depth int) error {
	switch c, ok := r.peek(); {
	case !ok:
		return r.failNext("EOF while parsing an object")
	case c != ':':
		return r.failNext("expected `:`")
	}
	r.pos++
	return r.value(s, depth)
}

// members reads an object from its "{", calling member after each key.
func (r *reader) members(member func(key string) error) error {
	r.pos++
	for first := true; ; first = false {
		c, ok := r.peek()
		switch {
		case !ok:
			return r.failNext("EOF while parsing an object")
		case c == '}':
			r.pos++
			return nil
		case !first && c != ',':
			return r.failNext("expected `,` or `}`")
		case !first:
			r.pos++
			switch c, ok = r.peek(); {
			case !ok:
				return r.failNext("EOF while parsing a value")
			case c == '}':
				return r.failNext("trailing comma")
			}
		}
		if c != '"' {
			return r.failNext("key must be a string")
		}
		r.pos++
		key, err := r.str(true)
		if err != nil {
			return err
		}
		if err := member(key); err != nil {
			return err
		}
	}
}

// elements reads a list from its "[".
func (r *reader) elements(element func() error) error {
	r.pos++
	for first := true; ; first = false {
		done, err := r.element(first)
		if err != nil {
			return err
		}
		if done {
			r.pos++
			return nil
		}
		if err := element(); err != nil {
			return err
		}
	}
}
