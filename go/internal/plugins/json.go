package plugins

// Typed views of Claude Code's JSON. They fail on the first bad value, and every
// message is shown to users in warnings and error chains.

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
)

func parseJSON(data []byte) (any, error) { return jsonc.Decode(data, nil) }

func parseJSONArray(data []byte) ([]any, error) {
	v, err := jsonc.Decode(data, &jsonc.Type{Kind: jsonc.List})
	list, _ := v.([]any)
	return list, err
}

func invalidType(v any, want string) error {
	return fmt.Errorf("invalid type: %s, expected %s", jsonc.Describe(v), want)
}

func missingField(name string) error { return fmt.Errorf("missing field `%s`", name) }

// field is one member of a derived struct.
type field struct {
	name     string
	optional bool // may be absent
	set      func(any) error
}

func intoString(p *string) func(any) error {
	return func(v any) error {
		s, ok := v.(string)
		if !ok {
			return invalidType(v, "a string")
		}
		*p = s
		return nil
	}
}

// intoOption is an Option<String>: null leaves it nil.
func intoOption(p **string) func(any) error {
	return func(v any) error {
		if v == nil {
			return nil
		}
		var s string
		if err := intoString(&s)(v); err != nil {
			return err
		}
		*p = &s
		return nil
	}
}

func intoBool(p *bool) func(any) error {
	return func(v any) error {
		b, ok := v.(bool)
		if !ok {
			return invalidType(v, "a boolean")
		}
		*p = b
		return nil
	}
}

// intoUint reads an unsigned integer of the given width.
func intoUint(p *uint64, bits int) func(any) error {
	return func(v any) error {
		want := fmt.Sprintf("u%d", bits)
		n, ok := v.(jsonc.Number)
		if !ok || !strings.HasPrefix(jsonc.Describe(v), "integer") {
			return invalidType(v, want)
		}
		u, err := strconv.ParseUint(string(n), 10, bits)
		if err != nil {
			return fmt.Errorf("invalid value: %s, expected %s", jsonc.Describe(v), want)
		}
		*p = u
		return nil
	}
}

func intoStrings(p *[]string) func(any) error {
	return func(v any) error {
		list, ok := v.([]any)
		if !ok {
			return invalidType(v, "a sequence")
		}
		out := make([]string, len(list))
		for i, item := range list {
			if err := intoString(&out[i])(item); err != nil {
				return err
			}
		}
		*p = out
		return nil
	}
}

func intoStringMap(p *map[string]string) func(any) error {
	return func(v any) error {
		o, ok := v.(*jsonc.Object)
		if !ok {
			return invalidType(v, "a map")
		}
		out := map[string]string{}
		for key, v := range o.All() {
			var s string
			if err := intoString(&s)(v); err != nil {
				return err
			}
			out[key] = s
		}
		*p = out
		return nil
	}
}

// optionally skips null, as Option<T> does.
func optionally(set func(any) error) func(any) error {
	return func(v any) error {
		if v == nil {
			return nil
		}
		return set(v)
	}
}

// decodeFields reads the known members of an object in document order and then
// reports the first missing one in declaration order.
func decodeFields(o *jsonc.Object, fields []field) error {
	for key, v := range o.All() {
		for _, f := range fields {
			if f.name == key {
				if err := f.set(v); err != nil {
					return err
				}
			}
		}
	}
	for _, f := range fields {
		if _, ok := o.Get(f.name); !ok && !f.optional {
			return missingField(f.name)
		}
	}
	return nil
}

// decodeStruct is serde's derived Deserialize, which takes an object or the
// members in order as an array.
func decodeStruct(v any, name string, fields []field) error {
	switch v := v.(type) {
	case *jsonc.Object:
		return decodeFields(v, fields)
	case []any:
		for i, f := range fields {
			if i < len(v) {
				if err := f.set(v[i]); err != nil {
					return err
				}
			} else if !f.optional {
				return fmt.Errorf("invalid length %d, expected struct %s with %d elements", len(v), name, len(fields))
			}
		}
		if len(v) > len(fields) {
			return fmt.Errorf("invalid length %d, expected fewer elements in array", len(v))
		}
		return nil
	}
	return invalidType(v, "struct "+name)
}
