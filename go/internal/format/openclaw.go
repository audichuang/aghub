package format

import (
	"strconv"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

var openclawVocabulary = vocabulary{tagKey: "transport", stdio: "stdio", sse: "sse", http: "streamable-http"}

var openclawTransportKeys = []string{"transport", "type", "command", "args", "env", "url", "headers", "timeout"}

func openclawRoot(content string) (*jsonc.Object, error) {
	v, err := parseJSON(content, "invalid OpenClaw JSON: ")
	if err != nil {
		return nil, err
	}
	if v == nil {
		return jsonc.NewObject(), nil
	}
	o, ok := v.(*jsonc.Object)
	if !ok {
		return nil, invalid("OpenClaw config root must be an object")
	}
	return o, nil
}

// child is the object member key of parent; a missing one is nil.
func child(parent *jsonc.Object, key, path string) (*jsonc.Object, error) {
	v, ok := parent.Get(key)
	if !ok {
		return nil, nil
	}
	o, ok := v.(*jsonc.Object)
	if !ok {
		return nil, invalid("OpenClaw config field `%s` must be an object", path)
	}
	return o, nil
}

func parseOpenClaw(content string) ([]model.McpServer, error) {
	root, err := openclawRoot(content)
	if err != nil {
		return nil, err
	}
	mcp, err := child(root, "mcp", "mcp")
	if err != nil || mcp == nil {
		return nil, err
	}
	servers, err := child(mcp, "servers", "mcp.servers")
	if err != nil || servers == nil {
		return nil, err
	}
	var out []model.McpServer
	for _, name := range servers.Keys() {
		value, _ := servers.Get(name)
		server, ok := value.(*jsonc.Object)
		if !ok {
			return nil, invalid("OpenClaw MCP server `%s` must be an object", name)
		}
		s, err := openclawEntry(name, server)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func openclawEntry(name string, server *jsonc.Object) (model.McpServer, error) {
	none := model.McpServer{}
	field := func(key, problem string) error {
		return invalid("OpenClaw MCP server `%s` field `%s` %s", name, key, problem)
	}
	has := func(key string) bool { _, ok := server.Get(key); return ok }
	required := func(key string) (string, error) {
		v, _ := server.Get(key)
		s, ok := v.(string)
		if !ok {
			return "", field(key, "must be a string")
		}
		return s, nil
	}
	stringMap := func(key string) (map[string]string, error) {
		v, ok := server.Get(key)
		if !ok {
			return nil, nil
		}
		o, ok := v.(*jsonc.Object)
		if !ok {
			return nil, field(key, "must be an object")
		}
		m := map[string]string{}
		for _, k := range o.Keys() {
			item, _ := o.Get(k)
			text, ok := item.(string)
			if !ok {
				return nil, invalid("OpenClaw MCP server `%s` field `%s`.`%s` must be a string", name, key, k)
			}
			m[k] = text
		}
		return m, nil
	}

	enabled := true
	if v, ok := server.Get("enabled"); ok {
		if enabled, ok = v.(bool); !ok {
			return none, field("enabled", "must be a boolean")
		}
	}
	tag, tagged := "", false
	if v, ok := server.Get("transport"); ok {
		if tag, tagged = v.(string); !tagged {
			return none, field("transport", "must be a string")
		}
	} else if v, ok := server.Get("type"); ok {
		if tag, tagged = v.(string); tag == "http" {
			tag = "streamable-http"
		}
	}
	if has("command") && has("url") {
		return none, mixed("OpenClaw", name, "command", "url")
	}
	var timeout *uint64
	if v, ok := server.Get("timeout"); ok {
		n, _ := v.(jsonc.Number)
		u, err := strconv.ParseUint(string(n), 10, 64)
		if err != nil {
			return none, field("timeout", "must be a non-negative integer")
		}
		timeout = &u
	}

	kind := model.TransportType("")
	switch {
	case tagged && tag == "stdio" || !tagged && has("command"):
		kind = model.Stdio
	case tagged && tag == "sse":
		kind = model.SSE
	case tagged && tag == "streamable-http" || !tagged && has("url"):
		kind = model.StreamableHTTP
	case tagged:
		return none, invalid("OpenClaw MCP server `%s` has unsupported transport `%s`", name, tag)
	default:
		return none, invalid("OpenClaw MCP server `%s` requires `command` or `url`", name)
	}

	var t model.McpTransport
	if kind == model.Stdio {
		command, err := required("command")
		if err != nil {
			return none, err
		}
		var args []string
		if v, ok := server.Get("args"); ok {
			list, ok := v.([]any)
			if !ok {
				return none, field("args", "must be an array")
			}
			for _, item := range list {
				s, ok := item.(string)
				if !ok {
					return none, field("args", "must contain only strings")
				}
				args = append(args, s)
			}
		}
		env, err := stringMap("env")
		if err != nil {
			return none, err
		}
		t = stdio(command, args, env)
	} else {
		url, err := required("url")
		if err != nil {
			return none, err
		}
		headers, err := stringMap("headers")
		if err != nil {
			return none, err
		}
		t = remote(kind, url, headers)
	}
	t.Timeout = timeout
	return model.McpServer{Name: name, Enabled: enabled, Transport: t}, nil
}

func serializeOpenClaw(servers []model.McpServer, original string) (string, error) {
	root, err := openclawRoot(original)
	if err != nil {
		return "", err
	}
	if _, ok := root.Get("mcp"); !ok {
		root.Set("mcp", jsonc.NewObject())
	}
	mcp, err := child(root, "mcp", "mcp")
	if err != nil {
		return "", err
	}
	existing, err := child(mcp, "servers", "mcp.servers")
	if err != nil {
		return "", err
	}
	if existing == nil {
		existing = jsonc.NewObject()
	}
	out := jsonc.NewObject()
	for _, s := range servers {
		entry := jsonc.NewObject()
		if v, ok := existing.Get(s.Name); ok {
			old, ok := v.(*jsonc.Object)
			if !ok {
				return "", invalid("OpenClaw MCP server `%s` must be an object", s.Name)
			}
			entry = old.Clone()
		}
		if err := openclawVocabulary.refuseUnwritable(s.Transport, "OpenClaw MCP server `"+s.Name+"`"); err != nil {
			return "", err
		}
		for _, key := range openclawTransportKeys {
			entry.Delete(key)
		}
		t := s.Transport
		if t.Type == model.Stdio {
			entry.Set("transport", "stdio")
			entry.Set("command", t.Command)
			if len(t.Args) > 0 {
				entry.Set("args", stringArray(t.Args))
			}
			if t.Env != nil {
				entry.Set("env", stringObject(t.Env))
			}
		} else {
			if t.Type == model.SSE {
				entry.Set("transport", "sse")
			} else {
				entry.Set("transport", "streamable-http")
			}
			entry.Set("url", t.URL)
			if t.Headers != nil {
				entry.Set("headers", stringObject(t.Headers))
			}
		}
		if t.Timeout != nil {
			entry.Set("timeout", jsonc.Number(strconv.FormatUint(*t.Timeout, 10)))
		}
		entry.Set("enabled", s.Enabled)
		out.Set(s.Name, entry)
	}
	mcp.Set("servers", out)
	return patchJSON(original, root, "failed to write OpenClaw JSON: ")
}
