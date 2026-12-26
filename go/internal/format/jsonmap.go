package format

import (
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

func mapVocabulary(d *agents.Dialect) vocabulary {
	return vocabulary{d.TagKey, d.StdioTag, d.SSETag, d.HTTPTag, d.HTTPReadAliases}
}

// nested walks a dot-separated path; ok is false when it is absent.
func nested(root any, path string) (v any, ok bool) {
	v = root
	for key := range strings.SplitSeq(path, ".") {
		o, isObject := v.(*jsonc.Object)
		if !isObject {
			return nil, false
		}
		if v, ok = o.Get(key); !ok {
			return nil, false
		}
	}
	return v, true
}

// serverMap is the object at the dialect's server key, empty when absent.
func serverMap(d *agents.Dialect, root any) (*jsonc.Object, error) {
	v, ok := nested(root, d.ServerKey)
	if !ok {
		return jsonc.NewObject(), nil
	}
	o, ok := v.(*jsonc.Object)
	if !ok {
		return nil, invalid("MCP server key '%s' is not an object", d.ServerKey)
	}
	return o, nil
}

type mapServer struct {
	serverType        *string
	transport         any
	command           *string
	args              []any
	env               *jsonc.Object
	headers           map[string]string
	enabled, disabled *bool
	rest              *jsonc.Object
}

// decodeMapServer reads an entry the way the serde struct does: fields are
// checked in the order the file has them.
func decodeMapServer(value any) (s mapServer, problem string) {
	o, ok := value.(*jsonc.Object)
	if !ok {
		return s, "invalid type: " + jsonc.Describe(value) + ", expected struct MapMcpServer"
	}
	s.rest = jsonc.NewObject()
	want := func(v any, what string) string {
		return "invalid type: " + jsonc.Describe(v) + ", expected " + what
	}
	optString := func(v any, into **string) string {
		if x, ok := v.(string); ok {
			*into = &x
		} else if v != nil {
			return want(v, "a string")
		}
		return ""
	}
	optBool := func(v any, into **bool) string {
		if x, ok := v.(bool); ok {
			*into = &x
		} else if v != nil {
			return want(v, "a boolean")
		}
		return ""
	}
	seenEnv := false
	for _, key := range o.Keys() {
		v, _ := o.Get(key)
		switch key {
		case "type":
			problem = optString(v, &s.serverType)
		case "transport":
			s.transport = v
		case "command":
			problem = optString(v, &s.command)
		case "args":
			x, ok := v.([]any)
			if !ok {
				problem = want(v, "a sequence")
			}
			s.args = x
		case "env", "environment":
			if seenEnv {
				return s, "duplicate field `env`"
			}
			seenEnv = true
			if x, ok := v.(*jsonc.Object); ok {
				s.env = x
			} else if v != nil {
				problem = want(v, "a map")
			}
		case "headers":
			x, ok := v.(*jsonc.Object)
			if !ok {
				if v != nil {
					problem = want(v, "a map")
				}
				break
			}
			s.headers = map[string]string{}
			for _, k := range x.Keys() {
				h, _ := x.Get(k)
				text, ok := h.(string)
				if !ok {
					return s, want(h, "a string")
				}
				s.headers[k] = text
			}
		case "enabled":
			problem = optBool(v, &s.enabled)
		case "disabled":
			problem = optBool(v, &s.disabled)
		default:
			s.rest.Set(key, v)
		}
		if problem != "" {
			return s, problem
		}
	}
	return s, ""
}

var nestedTransportKeys = []string{"type", "command", "args", "env", "url", "headers"}

func parseJSONMap(d *agents.Dialect, content string) ([]model.McpServer, error) {
	root, err := parseJSON(content, "")
	if err != nil {
		return nil, err
	}
	servers, err := serverMap(d, root)
	if err != nil {
		return nil, err
	}
	var out []model.McpServer
	for _, name := range servers.Keys() {
		value, _ := servers.Get(name)
		if entry, ok := value.(*jsonc.Object); ok {
			t, _ := entry.Get("transport")
			if transport, ok := t.(*jsonc.Object); ok {
				for _, key := range transport.Keys() {
					if !slices.Contains(nestedTransportKeys, key) {
						return nil, invalid("MCP server '%s' has unsupported transport field '%s'", name, key)
					}
				}
				entry = entry.Clone()
				for _, key := range nestedTransportKeys {
					if _, ok := entry.Get(key); !ok {
						if v, ok := transport.Get(key); ok {
							entry.Set(key, v)
						}
					}
				}
				value = entry
			}
		}
		server, err := mapEntry(d, name, value)
		if err != nil {
			return nil, err
		}
		out = append(out, server)
	}
	return out, nil
}

func mapEntry(d *agents.Dialect, name string, value any) (model.McpServer, error) {
	var none model.McpServer
	s, problem := decodeMapServer(value)
	if problem != "" {
		return none, invalid("Invalid MCP server '%s': %s", name, problem)
	}

	var url *string
	declaredHTTP := false
	for i, key := range append([]string{d.HTTPURLKey, d.URLKey}, d.LegacyURLKeys...) {
		v, ok := s.rest.Get(key)
		if key == "" || !ok {
			continue
		}
		text, ok := v.(string)
		if !ok {
			return none, invalid("MCP server '%s' field '%s' must be a string", name, key)
		}
		url, declaredHTTP = &text, i == 0
		break
	}
	if s.command != nil && url != nil {
		return none, invalid("MCP server '%s' cannot contain both command and url", name)
	}
	var args []string
	for _, v := range s.args {
		text, ok := scalar(v)
		if !ok {
			return none, invalid("MCP server '%s' field 'args' must contain only scalars", name)
		}
		args = append(args, text)
	}
	var env map[string]string
	if s.env != nil {
		env = map[string]string{}
		for _, key := range s.env.Keys() {
			v, _ := s.env.Get(key)
			text, ok := scalar(v)
			if !ok {
				return none, invalid("MCP server '%s' field 'env'.'%s' must be a scalar", name, key)
			}
			env[key] = text
		}
	}

	var nestedTag *string
	if text, ok := s.transport.(string); ok {
		nestedTag = &text
	} else if o, ok := s.transport.(*jsonc.Object); ok {
		if v, _ := o.Get("type"); v != nil {
			if text, ok := v.(string); ok {
				nestedTag = &text
			}
		}
	}
	var tag *string
	switch d.TagKey {
	case "type":
		tag = s.serverType
	case "transport":
		tag = nestedTag
	}
	if tag == nil {
		tag = s.serverType
	}
	if tag == nil {
		tag = nestedTag
	}
	vocab := mapVocabulary(d)
	if declaredHTTP && tag != nil && *tag != "stdio" && *tag != "sse" && !vocab.readsHTTP(*tag) {
		return none, invalid("MCP server '%s' transport '%s' conflicts with httpUrl", name, *tag)
	}

	var transport model.McpTransport
	needURL := func(kind model.TransportType) error {
		if url == nil {
			return invalid("MCP server '%s' is missing url", name)
		}
		transport = remote(kind, *url, s.headers)
		return nil
	}
	var err error
	switch {
	case declaredHTTP:
		err = needURL(model.StreamableHTTP)
	case tag == nil && s.command != nil:
		transport = stdio(*s.command, args, env)
	case tag == nil && url != nil:
		kind := model.StreamableHTTP
		if d.SSETag != "" && !d.UntypedStreamable && hasSSEPath(*url) {
			kind = model.SSE
		}
		err = needURL(kind)
	case tag == nil:
		err = invalid("MCP server '%s' has neither command nor url", name)
	case *tag == "stdio" || *tag == "local":
		if s.command == nil {
			err = invalid("MCP server '%s' is missing command", name)
			break
		}
		transport = stdio(*s.command, args, env)
	case *tag == "sse":
		err = needURL(model.SSE)
	case vocab.readsHTTP(*tag):
		err = needURL(model.StreamableHTTP)
	case *tag == "ws" || *tag == "websocket":
		err = invalid("MCP server '%s' uses unsupported WebSocket transport", name)
	default:
		// Not the tag: a value read from the file may be a key.
		err = invalid("MCP server '%s' uses unknown transport", name)
	}
	if err != nil {
		return none, err
	}

	// flag is the toggle under key: enabled and disabled are struct fields,
	// any other spelling is read from the unmodeled rest.
	flag := func(key string) (*bool, error) {
		switch key {
		case "enabled":
			return s.enabled, nil
		case "disabled":
			return s.disabled, nil
		}
		v, ok := s.rest.Get(key)
		if !ok {
			return nil, nil
		}
		b, ok := v.(bool)
		if !ok {
			return nil, invalid("MCP server '%s' field '%s' must be a boolean", name, key)
		}
		return &b, nil
	}
	enabled := true
	if d.Toggle != agents.ToggleNone {
		set, err := flag(d.ToggleKey)
		if err != nil {
			return none, err
		}
		switch {
		case set != nil:
			enabled = *set == (d.Toggle == agents.ToggleEnabled)
		case d.Toggle == agents.ToggleEnabled && d.ToggleKey == "enabled":
			enabled = s.disabled == nil || !*s.disabled
		case d.Toggle == agents.ToggleDisabled && d.ToggleKey == "disabled":
			enabled = s.enabled == nil || *s.enabled
		}
	}
	return model.McpServer{Name: name, Enabled: enabled, Transport: transport}, nil
}

func hasSSEPath(url string) bool {
	if i := strings.IndexAny(url, "?#"); i >= 0 {
		url = url[:i]
	}
	return slices.ContainsFunc(strings.Split(url, "/"), func(s string) bool {
		return strings.EqualFold(s, "sse")
	})
}

func serializeJSONMap(d *agents.Dialect, servers []model.McpServer, original string) (string, error) {
	parsed, err := parseJSON(original, "")
	if err != nil {
		return "", err
	}
	if parsed == nil {
		parsed = jsonc.NewObject()
	}
	root, ok := parsed.(*jsonc.Object)
	if !ok {
		return "", invalid("MCP config root is not an object")
	}
	existing, err := serverMap(d, root)
	if err != nil {
		return "", err
	}
	for _, name := range existing.Keys() {
		v, _ := existing.Get(name)
		if _, ok := v.(*jsonc.Object); !ok {
			return "", invalid("MCP server '%s' is not an object", name)
		}
	}

	vocab := mapVocabulary(d)
	out := jsonc.NewObject()
	for _, mcp := range servers {
		if err := vocab.refuseUnwritable(mcp.Transport, "MCP server '"+mcp.Name+"'"); err != nil {
			return "", err
		}
		if !mcp.Enabled && d.Toggle == agents.ToggleNone {
			continue
		}
		entry := jsonc.NewObject()
		if v, ok := existing.Get(mcp.Name); ok {
			entry = v.(*jsonc.Object).Clone()
		}
		_, nativeTag := entry.Get(d.TagKey)
		nativeTag = nativeTag && d.TagKey != ""
		for _, key := range []string{"type", "transport", "command", "args", "env", "environment", "headers"} {
			if nativeTag && (key == "type" || key == "transport") && key != d.TagKey {
				v, _ := entry.Get(key)
				if _, ok := v.(*jsonc.Object); !ok {
					continue
				}
			}
			entry.Delete(key)
		}
		for _, key := range append([]string{d.URLKey, d.HTTPURLKey}, d.LegacyURLKeys...) {
			entry.Delete(key)
		}
		switch d.Toggle {
		case agents.ToggleEnabled:
			if d.ToggleKey == "enabled" {
				entry.Delete("disabled")
			}
			entry.Set(d.ToggleKey, mcp.Enabled)
		case agents.ToggleDisabled:
			if d.ToggleKey == "disabled" {
				entry.Delete("enabled")
			}
			entry.Set(d.ToggleKey, !mcp.Enabled)
		}
		tag := func(spelling string) {
			if spelling != "" {
				entry.Set(d.TagKey, spelling)
			}
		}
		t := mcp.Transport
		if t.Type == model.Stdio {
			tag(d.StdioTag)
			entry.Set("command", t.Command)
			if len(t.Args) > 0 {
				entry.Set("args", stringArray(t.Args))
			}
			if len(t.Env) > 0 {
				entry.Set(d.EnvKey, stringObject(t.Env))
			}
		} else {
			if t.Type == model.SSE {
				tag(d.SSETag)
			} else {
				tag(d.HTTPTag)
			}
			entry.Set(d.URLKey, t.URL)
			if len(t.Headers) > 0 {
				entry.Set("headers", stringObject(t.Headers))
			}
		}
		out.Set(mcp.Name, entry)
	}

	keys := strings.Split(d.ServerKey, ".")
	current := root
	for _, key := range keys[:len(keys)-1] {
		v, ok := current.Get(key)
		if !ok {
			v = jsonc.NewObject()
			current.Set(key, v)
		}
		if current, ok = v.(*jsonc.Object); !ok {
			return "", invalid("MCP server key parent is not an object")
		}
	}
	current.Set(keys[len(keys)-1], out)
	return patchJSON(original, root, "")
}
