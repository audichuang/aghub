package format

import (
	"maps"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
)

var grokVocabulary = vocabulary{tagKey: "type", sse: "sse", aliases: []string{"http"}}

// typedStrings reads a table of strings; prefix names the server and field.
func typedStrings(v any, dialect, name, field string) (map[string]string, error) {
	table, ok := v.(map[string]any)
	if !ok {
		return nil, invalid("%s MCP server `%s` field `%s` must be a table", dialect, name, field)
	}
	m := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(table)) {
		s, ok := table[k].(string)
		if !ok {
			return nil, invalid("%s MCP server `%s` field `%s`.`%s` must be a string", dialect, name, field, k)
		}
		m[k] = s
	}
	return m, nil
}

func typedList(v any, dialect, name, field string) ([]string, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, invalid("%s MCP server `%s` field `%s` must be an array", dialect, name, field)
	}
	var out []string
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, invalid("%s MCP server `%s` field `%s` must contain only strings", dialect, name, field)
		}
		out = append(out, s)
	}
	return out, nil
}

func hasAny(t map[string]any, keys ...string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { _, ok := t[k]; return ok })
}

func parseGrok(content string) ([]model.McpServer, error) {
	if strings.TrimSpace(content) == "" {
		return nil, nil
	}
	root, err := DecodeTOML(content)
	if err != nil {
		return nil, invalid("invalid Grok config TOML: %v", err)
	}
	value, ok := root["mcp_servers"]
	if !ok {
		return nil, nil
	}
	servers, ok := value.(map[string]any)
	if !ok {
		return nil, invalid("`mcp_servers` is not a table")
	}
	var out []model.McpServer
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		s, err := grokEntry(name, servers[name])
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func grokEntry(name string, value any) (model.McpServer, error) {
	none := model.McpServer{}
	server, ok := value.(map[string]any)
	if !ok {
		return none, invalid("Grok MCP server `%s` is not a table", name)
	}
	enabled := true
	if v, ok := server["enabled"]; ok {
		if enabled, ok = v.(bool); !ok {
			return none, invalid("Grok MCP server `%s` field `enabled` must be a boolean", name)
		}
	}
	if hasAny(server, "command", "args", "env") && hasAny(server, "url", "headers", "type") {
		return none, mixed("Grok", name, "command/args/env", "url/headers/type")
	}
	str := func(key string) (string, error) {
		s, ok := server[key].(string)
		if !ok {
			return "", invalid("Grok MCP server `%s` field `%s` must be a string", name, key)
		}
		return s, nil
	}
	var t model.McpTransport
	var err error
	if hasAny(server, "command") {
		command, err := str("command")
		if err != nil {
			return none, err
		}
		var args []string
		if v, ok := server["args"]; ok {
			if args, err = typedList(v, "Grok", name, "args"); err != nil {
				return none, err
			}
		}
		var env map[string]string
		if v, ok := server["env"]; ok {
			if env, err = typedStrings(v, "Grok", name, "env"); err != nil {
				return none, err
			}
		}
		t = stdio(command, args, env)
	} else if hasAny(server, "url") {
		url, err2 := str("url")
		if err2 != nil {
			return none, err2
		}
		var headers map[string]string
		if v, ok := server["headers"]; ok {
			if headers, err = typedStrings(v, "Grok", name, "headers"); err != nil {
				return none, err
			}
		}
		tag, tagged := "", hasAny(server, "type")
		if tagged {
			if tag, err = str("type"); err != nil {
				return none, err
			}
		}
		if t, err = remoteTransport(url, headers, tag, tagged, grokVocabulary, name, "Grok"); err != nil {
			return none, err
		}
	} else {
		return none, missingTransport("Grok", name)
	}
	return model.McpServer{Name: name, Enabled: enabled, Transport: t}, nil
}

func serializeGrok(servers []model.McpServer, original string) (string, error) {
	root, err := document(original, "invalid Grok config TOML")
	if err != nil {
		return "", err
	}
	existing := map[string]any{}
	if v, ok := root["mcp_servers"]; ok {
		if existing, ok = v.(map[string]any); !ok {
			return "", invalid("existing `mcp_servers` is not a table")
		}
	}
	out := map[string]any{}
	for _, s := range servers {
		entry := map[string]any{}
		if v, ok := existing[s.Name]; ok {
			old, ok := v.(map[string]any)
			if !ok {
				return "", invalid("existing entry for `%s` is not a table", s.Name)
			}
			entry = maps.Clone(old)
		}
		t := s.Transport
		if err := grokVocabulary.refuseUnwritable(t, "MCP server '"+s.Name+"'"); err != nil {
			return "", err
		}
		remove(entry, []string{"command", "args", "env", "url", "headers", "type"})
		switch {
		case t.Type == model.Stdio:
			entry["command"] = t.Command
			entry["args"] = stringArray(t.Args)
			if t.Env != nil {
				entry["env"] = stringTable(t.Env)
			}
		default:
			entry["url"] = t.URL
			if t.Type == model.SSE {
				entry["type"] = "sse"
			}
			if t.Headers != nil {
				entry["headers"] = stringTable(t.Headers)
			}
		}
		entry["enabled"] = s.Enabled
		out[s.Name] = entry
	}
	root["mcp_servers"] = out
	return EncodeTOML(root, false), nil
}
