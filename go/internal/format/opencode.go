package format

import (
	"strconv"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

var opencodeVocabulary = vocabulary{tagKey: "type", stdio: "local", http: "remote"}

type opencodeEntry struct {
	serverType, url *string
	command         []string // nil = absent
	enabled         bool
	env, headers    map[string]string
	timeout         *uint64
	extra           *jsonc.Object
}

type opencodeConfig struct {
	schema *string
	names  []string
	mcp    map[string]opencodeEntry
	extra  *jsonc.Object
}

var (
	optionalString = &jsonc.Type{Kind: jsonc.String, Optional: true}
	optionalMap    = &jsonc.Type{Kind: jsonc.Map, Optional: true, Elem: &jsonc.Type{Kind: jsonc.String}}
	opencodeType   = &jsonc.Type{Kind: jsonc.Struct, Name: "OpenCodeConfig", Optional: true, Flatten: true, Fields: []jsonc.Field{
		{Name: "$schema", Type: optionalString},
		{Name: "mcp", Type: &jsonc.Type{Kind: jsonc.Map, Elem: &jsonc.Type{Kind: jsonc.Struct, Name: "OpenCodeMcpEntry", Flatten: true, Fields: []jsonc.Field{
			{Name: "type", Type: optionalString},
			{Name: "command", Type: &jsonc.Type{Kind: jsonc.List, Optional: true, Elem: &jsonc.Type{Kind: jsonc.String}}},
			{Name: "url", Type: optionalString},
			{Name: "enabled", Type: &jsonc.Type{Kind: jsonc.Bool}},
			{Name: "environment", Alias: "env", Type: optionalMap},
			{Name: "headers", Type: optionalMap},
			{Name: "timeout", Type: &jsonc.Type{Kind: jsonc.U64, Optional: true}},
		}}}},
	}}
)

func decodeOpenCode(content string) (opencodeConfig, error) {
	c := opencodeConfig{mcp: map[string]opencodeEntry{}, extra: jsonc.NewObject()}
	parsed, err := jsonc.ParseTyped(content, opencodeType)
	if err != nil {
		return c, invalid("JSONC parse error: %v", err)
	}
	if parsed == nil {
		return c, nil
	}
	// From here on every known field is nil or of its declared type.
	optString := func(v any) *string {
		if x, ok := v.(string); ok {
			return &x
		}
		return nil
	}
	stringMap := func(v any) map[string]string {
		o, ok := v.(*jsonc.Object)
		if !ok {
			return nil
		}
		m := map[string]string{}
		for _, k := range o.Keys() {
			item, _ := o.Get(k)
			m[k] = item.(string)
		}
		return m
	}
	root := parsed.(*jsonc.Object)
	for _, key := range root.Keys() {
		v, _ := root.Get(key)
		switch key {
		case "$schema":
			c.schema = optString(v)
		case "mcp":
			servers := v.(*jsonc.Object)
			c.names = servers.Keys()
			for _, name := range c.names {
				value, _ := servers.Get(name)
				entry := value.(*jsonc.Object)
				e := opencodeEntry{enabled: true, extra: jsonc.NewObject()}
				for _, field := range entry.Keys() {
					f, _ := entry.Get(field)
					switch field {
					case "type":
						e.serverType = optString(f)
					case "url":
						e.url = optString(f)
					case "command":
						if list, ok := f.([]any); ok {
							e.command = make([]string, len(list))
							for i, item := range list {
								e.command[i] = item.(string)
							}
						}
					case "enabled":
						e.enabled = f.(bool)
					case "env", "environment":
						e.env = stringMap(f)
					case "headers":
						e.headers = stringMap(f)
					case "timeout":
						if n, ok := f.(jsonc.Number); ok {
							u, _ := strconv.ParseUint(string(n), 10, 64)
							e.timeout = &u
						}
					default:
						e.extra.Set(field, f)
					}
				}
				c.mcp[name] = e
			}
		default:
			c.extra.Set(key, v)
		}
	}
	return c, nil
}

func parseOpenCode(content string) ([]model.McpServer, error) {
	c, err := decodeOpenCode(content)
	if err != nil {
		return nil, err
	}
	var out []model.McpServer
	for _, name := range c.names {
		e := c.mcp[name]
		if e.command != nil && e.url != nil {
			return nil, mixed("OpenCode", name, "command", "url")
		}
		if e.command == nil && e.url == nil {
			return nil, missingTransport("OpenCode", name)
		}
		isRemote := e.url != nil
		if e.serverType != nil {
			switch *e.serverType {
			case "remote":
				isRemote = true
			case "local":
				isRemote = false
			default:
				return nil, invalid("OpenCode MCP server `%s` has unknown `type` `%s`", name, *e.serverType)
			}
		}
		var t model.McpTransport
		if isRemote {
			if e.url == nil {
				return nil, invalid("OpenCode MCP server `%s` is tagged `remote` but has no `url`", name)
			}
			t = remote(model.StreamableHTTP, *e.url, e.headers)
		} else {
			if len(e.command) == 0 {
				return nil, invalid("OpenCode MCP server `%s` has no `command`", name)
			}
			t = stdio(e.command[0], e.command[1:], e.env)
		}
		t.Timeout = e.timeout
		out = append(out, model.McpServer{Name: name, Enabled: e.enabled, Transport: t})
	}
	return out, nil
}

func serializeOpenCode(servers []model.McpServer, original string) (string, error) {
	c, err := decodeOpenCode(original)
	if err != nil {
		return "", err
	}
	mcp := jsonc.NewObject()
	for _, s := range servers {
		if err := opencodeVocabulary.refuseUnwritable(s.Transport, "MCP server '"+s.Name+"'"); err != nil {
			return "", err
		}
		t := s.Transport
		entry := jsonc.NewObject()
		if t.Type == model.Stdio {
			entry.Set("type", "local")
			entry.Set("command", stringArray(append([]string{t.Command}, t.Args...)))
			entry.Set("enabled", s.Enabled)
			if t.Env != nil {
				entry.Set("environment", stringObject(t.Env))
			}
		} else {
			entry.Set("type", "remote")
			entry.Set("url", t.URL)
			entry.Set("enabled", s.Enabled)
			if t.Headers != nil {
				entry.Set("headers", stringObject(t.Headers))
			}
		}
		if t.Timeout != nil {
			entry.Set("timeout", jsonc.Number(strconv.FormatUint(*t.Timeout, 10)))
		}
		if old, ok := c.mcp[s.Name]; ok {
			for _, k := range old.extra.Keys() {
				v, _ := old.extra.Get(k)
				entry.Set(k, v)
			}
		}
		mcp.Set(s.Name, entry)
	}
	root := jsonc.NewObject()
	if c.schema != nil {
		root.Set("$schema", *c.schema)
	}
	root.Set("mcp", mcp)
	for _, k := range c.extra.Keys() {
		v, _ := c.extra.Get(k)
		root.Set(k, v)
	}
	return patchJSON(original, root, "")
}
