package format

import (
	"maps"
	"slices"
	"strconv"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

// UnmanagedSourceFields reports whether a server's entry in original carries
// native fields that model.McpServer cannot copy. Transfer and update refuse on
// it.
func UnmanagedSourceFields(d *agents.Dialect, server model.McpServer, original string) (bool, error) {
	_, original = cutMark(d, original)
	only := []model.McpServer{server}
	clean, err := Serialize(d, only, "")
	if err != nil {
		return false, err
	}
	canonical, err := sourceDocument(d, clean)
	if err != nil {
		return false, err
	}
	path, ok := serverPath(canonical, server.Name)
	if !ok {
		return false, invalid("cannot locate native MCP server")
	}
	raw, err := sourceDocument(d, original)
	if err != nil {
		return false, err
	}
	rewritten, err := rewrite(d, only, original)
	if err != nil {
		return false, err
	}
	preserved, err := sourceDocument(d, rewritten)
	if err != nil {
		return false, err
	}
	var entries [3]*jsonc.Object
	for i, document := range []any{canonical, raw, preserved} {
		for _, step := range path {
			document = step(document)
		}
		if entries[i], ok = document.(*jsonc.Object); !ok {
			return false, invalid("cannot verify native MCP server fields")
		}
	}
	want, got, kept := entries[0], entries[1], entries[2]
	if !jsonc.Equal(kept, want) {
		return true, nil
	}
	return slices.ContainsFunc(got.Keys(), func(key string) bool {
		value, _ := got.Get(key)
		if known, ok := want.Get(key); ok {
			return hasUnrepresentedShape(value, known)
		}
		// What the Codex writer leaves out for an enabled server.
		if d.Format == agents.CodexTOML && key == "enabled" && value == true {
			return false
		}
		// A key the canonical entry does not spell carries nothing new when it
		// is empty, or was renamed on rewrite (Windsurf's "url" -> "serverUrl").
		switch x := value.(type) {
		case nil:
			return false
		case []any:
			return len(x) > 0
		case *jsonc.Object:
			return x.Len() > 0
		}
		_, stays := kept.Get(key)
		return stays || !slices.ContainsFunc(want.Keys(), func(k string) bool {
			v, _ := want.Get(k)
			return jsonc.Equal(v, value)
		})
	}), nil
}

func hasUnrepresentedShape(raw, canonical any) bool {
	switch x := raw.(type) {
	case *jsonc.Object:
		known, ok := canonical.(*jsonc.Object)
		return !ok || slices.ContainsFunc(x.Keys(), func(key string) bool {
			value, _ := x.Get(key)
			other, ok := known.Get(key)
			return !ok || hasUnrepresentedShape(value, other)
		})
	case []any:
		known, ok := canonical.([]any)
		if !ok || len(x) > len(known) {
			return true
		}
		for i, value := range x {
			if hasUnrepresentedShape(value, known[i]) {
				return true
			}
		}
	}
	return false
}

// serverPath finds the entry of the named server: a key holding an object, or
// an array element with that "name".
func serverPath(value any, name string) ([]func(any) any, bool) {
	key := func(k string) func(any) any {
		return func(v any) any {
			o, _ := v.(*jsonc.Object)
			if o == nil {
				return nil
			}
			child, _ := o.Get(k)
			return child
		}
	}
	named := func(v any) int {
		list, _ := v.([]any)
		return slices.IndexFunc(list, func(item any) bool {
			o, ok := item.(*jsonc.Object)
			if !ok {
				return false
			}
			n, _ := o.Get("name")
			return n == name
		})
	}
	element := func(index func(any) int) func(any) any {
		return func(v any) any {
			list, _ := v.([]any)
			if i := index(v); i >= 0 && i < len(list) {
				return list[i]
			}
			return nil
		}
	}
	switch x := value.(type) {
	case *jsonc.Object:
		for _, k := range x.Keys() {
			child, _ := x.Get(k)
			if path, ok := serverPath(child, name); ok {
				return append([]func(any) any{key(k)}, path...), true
			}
		}
		if _, ok := key(name)(x).(*jsonc.Object); ok {
			return []func(any) any{key(name)}, true
		}
	case []any:
		if named(x) >= 0 {
			return []func(any) any{element(named)}, true
		}
		for i, child := range x {
			if path, ok := serverPath(child, name); ok {
				return append([]func(any) any{element(func(any) int { return i })}, path...), true
			}
		}
	}
	return nil, false
}

// sourceDocument reads a config of the dialect as plain JSON values.
func sourceDocument(d *agents.Dialect, content string) (any, error) {
	switch d.Format {
	case agents.CodexTOML, agents.GrokTOML, agents.MistralTOML:
		table, err := DecodeTOML(content)
		if err != nil {
			return nil, invalid("%v", err)
		}
		return tomlAsJSON(table), nil
	case agents.HermesYAML:
		node, err := serdeyaml.Parse(content)
		if err != nil {
			return nil, invalid("%v", err)
		}
		return yamlAsJSON(node)
	}
	document, err := jsonc.Parse(content)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if document == nil {
		return nil, invalid("empty MCP document")
	}
	return document, nil
}

func tomlAsJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		o := jsonc.NewObject()
		for _, k := range slices.Sorted(maps.Keys(x)) {
			o.Set(k, tomlAsJSON(x[k]))
		}
		return o
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = tomlAsJSON(e)
		}
		return out
	case int64:
		return jsonc.Number(strconv.FormatInt(x, 10))
	case float64:
		return jsonc.Number(jsonc.FormatFloat(x))
	case tomlDatetime:
		return jsonc.NewObject("$__toml_private_datetime", string(x))
	}
	return v
}

func yamlAsJSON(n *serdeyaml.Node) (any, error) {
	switch {
	case n == nil:
		return nil, nil
	case n.Custom != "":
		return nil, invalid("unsupported YAML tag %s", n.Custom)
	case n.Kind == serdeyaml.Mapping:
		o := jsonc.NewObject()
		for i := 0; i+1 < len(n.Content); i += 2 {
			value, err := yamlAsJSON(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			o.Set(n.Content[i].Value, value)
		}
		return o, nil
	case n.Kind == serdeyaml.Sequence:
		out := make([]any, len(n.Content))
		for i, e := range n.Content {
			value, err := yamlAsJSON(e)
			if err != nil {
				return nil, err
			}
			out[i] = value
		}
		return out, nil
	case n.Tag == serdeyaml.Int || n.Tag == serdeyaml.Float:
		return jsonc.Number(n.Value), nil
	case n.Tag == serdeyaml.Bool:
		return n.Value == "true", nil
	case n.Tag == serdeyaml.Null:
		return nil, nil
	}
	return n.Value, nil
}
