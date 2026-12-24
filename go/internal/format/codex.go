package format

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
)

var (
	codexStdioKeys  = []string{"command", "args", "env", "env_vars", "cwd", "experimental_environment"}
	codexRemoteKeys = []string{"url", "http_headers", "env_http_headers", "bearer_token_env_var", "auth"}
)

func codexScalar(v any) (string, bool) {
	if f, ok := v.(float64); ok {
		if math.IsInf(f, 0) {
			return strings.TrimPrefix(strconv.FormatFloat(f, 'f', -1, 64), "+"), true
		}
		return strconv.FormatFloat(f, 'f', -1, 64), true
	}
	return scalar(v)
}

func codexMap(entry map[string]any, name, field string) (map[string]string, error) {
	v, ok := entry[field]
	if !ok {
		return nil, nil
	}
	table, ok := v.(map[string]any)
	if !ok {
		return nil, invalid("MCP server '%s' field '%s' must be a table", name, field)
	}
	if len(table) == 0 {
		return nil, nil
	}
	m := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(table)) {
		s, ok := codexScalar(table[k])
		if !ok {
			return nil, invalid("MCP server '%s' field '%s'.'%s' must be a scalar", name, field, k)
		}
		m[k] = s
	}
	return m, nil
}

func parseCodex(content string) ([]model.McpServer, error) {
	doc, err := DecodeTOML(content)
	if err != nil {
		return nil, invalid("Failed to parse TOML: %v", err)
	}
	servers, _ := doc["mcp_servers"].(map[string]any)
	var out []model.McpServer
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		s, err := codexEntry(name, servers[name])
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func codexEntry(name string, value any) (model.McpServer, error) {
	none := model.McpServer{}
	entry, ok := value.(map[string]any)
	if !ok {
		return none, invalid("MCP server '%s' is not a table", name)
	}
	text := func(key string) (*string, error) {
		v, ok := entry[key]
		if !ok {
			return nil, nil
		}
		s, ok := v.(string)
		if !ok {
			return nil, invalid("MCP server '%s' field '%s' must be a string", name, key)
		}
		return &s, nil
	}
	command, err := text("command")
	if err != nil {
		return none, err
	}
	url, err := text("url")
	if err != nil {
		return none, err
	}
	if command != nil && url != nil {
		return none, mixed("Codex", name, "command", "url")
	}
	if command == nil && url == nil {
		return none, invalid("MCP server '%s' has neither command nor url", name)
	}
	var timeout *uint64
	if v, ok := entry["tool_timeout_sec"]; ok {
		n, ok := v.(int64)
		if !ok || n < 0 {
			return none, invalid("MCP server '%s' field 'tool_timeout_sec' must be a non-negative integer", name)
		}
		u := uint64(n)
		timeout = &u
	}
	enabled := true
	if v, ok := entry["enabled"]; ok {
		if enabled, ok = v.(bool); !ok {
			return none, invalid("MCP server '%s' field 'enabled' must be a boolean", name)
		}
	}
	var args []string
	if v, ok := entry["args"]; ok {
		list, ok := v.([]any)
		if !ok {
			return none, invalid("MCP server '%s' field 'args' must be an array", name)
		}
		for _, item := range list {
			s, ok := codexScalar(item)
			if !ok {
				return none, invalid("MCP server '%s' field 'args' must contain only scalars", name)
			}
			args = append(args, s)
		}
	}
	env, err := codexMap(entry, name, "env")
	if err != nil {
		return none, err
	}
	headers, err := codexMap(entry, name, "http_headers")
	if err != nil {
		return none, err
	}
	var t model.McpTransport
	if command != nil {
		t = stdio(*command, args, env)
	} else {
		t = remote(model.StreamableHTTP, *url, headers)
	}
	t.Timeout = timeout
	return model.McpServer{Name: name, Enabled: enabled, Transport: t}, nil
}

// document parses the current file, an empty one being an empty table.
func document(original, context string) (map[string]any, error) {
	if strings.TrimSpace(original) == "" {
		return map[string]any{}, nil
	}
	doc, err := DecodeTOML(original)
	if err != nil {
		return nil, invalid("%s: %v", context, err)
	}
	return doc, nil
}

func stringTable(m map[string]string) map[string]any {
	t := map[string]any{}
	for k, v := range m {
		t[k] = v
	}
	return t
}

func remove(t map[string]any, keys []string) {
	for _, k := range keys {
		delete(t, k)
	}
}

func serializeCodex(servers []model.McpServer, original string) (string, error) {
	doc, err := document(original, "Failed to parse TOML")
	if err != nil {
		return "", err
	}
	current := map[string]any{}
	if v, ok := doc["mcp_servers"]; ok {
		if current, ok = v.(map[string]any); !ok {
			return "", invalid("mcp_servers is not a table")
		}
	}
	doc["mcp_servers"] = current
	managed := map[string]bool{}
	for _, s := range servers {
		managed[s.Name] = true
	}
	maps.DeleteFunc(current, func(name string, _ any) bool { return !managed[name] })

	for _, s := range servers {
		if _, ok := current[s.Name]; !ok {
			current[s.Name] = map[string]any{}
		}
		entry, ok := current[s.Name].(map[string]any)
		if !ok {
			continue
		}
		if s.Enabled {
			delete(entry, "enabled")
		} else {
			entry["enabled"] = false
		}
		t := s.Transport
		if err := (vocabulary{}).refuseUnwritable(t, "MCP server '"+s.Name+"'"); err != nil {
			return "", err
		}
		delete(entry, "type")
		if t.Type == model.Stdio {
			remove(entry, codexRemoteKeys)
			entry["command"] = t.Command
			if len(t.Args) == 0 {
				delete(entry, "args")
			} else {
				entry["args"] = stringArray(t.Args)
			}
			if len(t.Env) == 0 {
				delete(entry, "env")
			} else {
				entry["env"] = stringTable(t.Env)
			}
		} else {
			remove(entry, codexStdioKeys)
			entry["url"] = t.URL
			if len(t.Headers) == 0 {
				delete(entry, "http_headers")
			} else {
				entry["http_headers"] = stringTable(t.Headers)
			}
		}
		if t.Timeout == nil {
			delete(entry, "tool_timeout_sec")
		} else if *t.Timeout > math.MaxInt64 {
			return "", invalid("MCP timeout exceeds TOML integer range")
		} else {
			entry["tool_timeout_sec"] = int64(*t.Timeout)
		}
	}
	if len(current) == 0 {
		delete(doc, "mcp_servers")
	}
	return EncodeTOML(doc, true), nil
}
