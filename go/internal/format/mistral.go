package format

import (
	"math"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
)

var (
	mistralVocabulary = vocabulary{tagKey: "transport", stdio: "stdio", http: "streamable-http", aliases: []string{"http"}}
	mistralStdioKeys  = []string{"command", "args", "env", "cwd"}
	mistralRemoteKeys = []string{"url", "auth", "headers", "api_key_env", "api_key_header", "api_key_format"}
)

func mistralSeconds(v any) (uint64, bool) {
	switch x := v.(type) {
	case int64:
		return uint64(x), x >= 0
	case float64:
		if x >= 0 && x < 1<<53 && x == math.Trunc(x) {
			return uint64(x), true
		}
	}
	return 0, false
}

func mistralString(t map[string]any, field, server string) (string, error) {
	s, ok := t[field].(string)
	if !ok {
		return "", invalid("Mistral Vibe MCP server `%s` field `%s` must be a string", server, field)
	}
	return s, nil
}

func parseMistral(content string) ([]model.McpServer, error) {
	if strings.TrimSpace(content) == "" {
		return nil, nil
	}
	root, err := DecodeTOML(content)
	if err != nil {
		return nil, invalid("invalid Mistral Vibe config TOML: %v", err)
	}
	value, ok := root["mcp_servers"]
	if !ok {
		return nil, nil
	}
	servers, ok := value.([]any)
	if !ok {
		return nil, invalid("Mistral Vibe `mcp_servers` must be an array of tables")
	}
	var out []model.McpServer
	var names []string
	for i, item := range servers {
		server, ok := item.(map[string]any)
		if !ok {
			return nil, invalid("Mistral Vibe `mcp_servers` entry %d must be a table", i)
		}
		name, ok := server["name"].(string)
		if !ok {
			return nil, invalid("Mistral Vibe MCP server `#%d` field `name` must be a string", i)
		}
		if slices.Contains(names, name) {
			return nil, invalid("duplicate Mistral Vibe MCP server name `%s`", name)
		}
		names = append(names, name)
		s, err := mistralEntry(name, server)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func mistralEntry(name string, server map[string]any) (model.McpServer, error) {
	none := model.McpServer{}
	disabled := false
	if v, ok := server["disabled"]; ok {
		if disabled, ok = v.(bool); !ok {
			return none, invalid("Mistral Vibe MCP server `%s` field `disabled` must be a boolean", name)
		}
	}
	if hasAny(server, "command") && hasAny(server, "url") {
		return none, mixed("Mistral Vibe", name, "command", "url")
	}
	tag, err := mistralString(server, "transport", name)
	if err != nil {
		return none, err
	}
	timeout := func() (*uint64, error) {
		v, ok := server["tool_timeout_sec"]
		if !ok {
			return nil, nil
		}
		n, ok := mistralSeconds(v)
		if !ok {
			return nil, invalid("Mistral Vibe MCP server `%s` field `tool_timeout_sec` must be a non-negative number", name)
		}
		return &n, nil
	}
	var t model.McpTransport
	switch {
	case tag == "stdio":
		t, err = mistralStdio(name, server)
	case mistralVocabulary.readsHTTP(tag):
		t, err = mistralRemote(name, server)
	default:
		err = invalid("Mistral Vibe MCP server `%s` has unsupported transport `%s`", name, tag)
	}
	if err != nil {
		return none, err
	}
	if t.Timeout, err = timeout(); err != nil {
		return none, err
	}
	return model.McpServer{Name: name, Enabled: !disabled, Transport: t}, nil
}

func mistralStdio(name string, server map[string]any) (model.McpTransport, error) {
	none := model.McpTransport{}
	empty := invalid("Mistral Vibe MCP server `%s` field `command` cannot be empty", name)
	value, ok := server["command"]
	if !ok {
		return none, invalid("Mistral Vibe MCP server `%s` transport `stdio` requires `command`", name)
	}
	command, ok := value.(string)
	var args []string
	if !ok {
		if _, isArray := value.([]any); !isArray {
			return none, invalid("Mistral Vibe MCP server `%s` field `command` must be a string or array", name)
		}
		list, err := typedList(value, "Mistral Vibe", name, "command")
		if err != nil {
			return none, err
		}
		if len(list) == 0 {
			return none, empty
		}
		command, args = list[0], list[1:]
	}
	if strings.TrimSpace(command) == "" {
		return none, empty
	}
	if v, ok := server["args"]; ok {
		more, err := typedList(v, "Mistral Vibe", name, "args")
		if err != nil {
			return none, err
		}
		args = append(args, more...)
	}
	var env map[string]string
	if v, ok := server["env"]; ok {
		var err error
		if env, err = typedStrings(v, "Mistral Vibe", name, "env"); err != nil {
			return none, err
		}
	}
	return stdio(command, args, env), nil
}

func mistralRemote(name string, server map[string]any) (model.McpTransport, error) {
	none := model.McpTransport{}
	url, err := mistralString(server, "url", name)
	if err != nil {
		return none, err
	}
	if strings.TrimSpace(url) == "" {
		return none, invalid("Mistral Vibe MCP server `%s` field `url` cannot be empty", name)
	}
	value, field, found := server["headers"], "headers", hasAny(server, "headers")
	if v, ok := server["auth"]; ok {
		auth, ok := v.(map[string]any)
		if !ok {
			return none, invalid("Mistral Vibe MCP server `%s` field `auth` must be a table", name)
		}
		if h, ok := auth["headers"]; ok {
			value, field, found = h, "auth.headers", true
		}
	}
	var headers map[string]string
	if found {
		if headers, err = typedStrings(value, "Mistral Vibe", name, field); err != nil {
			return none, err
		}
	}
	return remote(model.StreamableHTTP, url, headers), nil
}

func setMistralHeaders(table map[string]any, name string, headers map[string]string) error {
	put := func(t map[string]any) {
		if headers == nil {
			delete(t, "headers")
		} else {
			t["headers"] = stringTable(headers)
		}
	}
	if v, ok := table["auth"]; ok {
		auth, ok := v.(map[string]any)
		if !ok {
			return invalid("existing Mistral Vibe MCP server `%s` field `auth` is not a table", name)
		}
		if len(headers) > 0 && auth["type"] == "oauth" {
			return invalid("Mistral Vibe MCP server `%s` cannot attach static headers to OAuth auth", name)
		}
		put(auth)
		if _, ok := auth["type"]; !ok && headers != nil {
			auth["type"] = "static"
		}
		return nil
	}
	if hasAny(table, "headers", "api_key_env", "api_key_header", "api_key_format") {
		put(table)
	} else if headers != nil {
		table["auth"] = map[string]any{"type": "static", "headers": stringTable(headers)}
	}
	return nil
}

func serializeMistral(servers []model.McpServer, original string) (string, error) {
	root, err := document(original, "invalid Mistral Vibe config TOML")
	if err != nil {
		return "", err
	}
	existing := map[string]map[string]any{}
	if v, ok := root["mcp_servers"]; ok {
		list, ok := v.([]any)
		if !ok {
			return "", invalid("existing Mistral Vibe `mcp_servers` is not an array")
		}
		for i, item := range list {
			table, ok := item.(map[string]any)
			if !ok {
				return "", invalid("existing Mistral Vibe `mcp_servers` entry %d is not a table", i)
			}
			name, ok := table["name"].(string)
			if !ok {
				return "", invalid("Mistral Vibe MCP server `#%d` field `name` must be a string", i)
			}
			if _, dup := existing[name]; dup {
				return "", invalid("duplicate existing Mistral Vibe MCP server name `%s`", name)
			}
			existing[name] = table
		}
	}
	seen := map[string]bool{}
	out := []any{}
	for _, s := range servers {
		if seen[s.Name] {
			return "", invalid("duplicate Mistral Vibe MCP server name `%s`", s.Name)
		}
		seen[s.Name] = true
		t := s.Transport
		if err := mistralVocabulary.refuseUnwritable(t, "Mistral Vibe MCP server `"+s.Name+"`"); err != nil {
			return "", err
		}
		table := existing[s.Name]
		if table == nil {
			table = map[string]any{}
		}
		old, _ := table["transport"].(string)
		table["name"] = s.Name
		table["disabled"] = !s.Enabled
		if t.Type == model.Stdio {
			remove(table, mistralRemoteKeys)
			table["transport"] = "stdio"
			table["command"] = t.Command
			if len(t.Args) == 0 {
				delete(table, "args")
			} else {
				table["args"] = stringArray(t.Args)
			}
			if t.Env == nil {
				delete(table, "env")
			} else {
				table["env"] = stringTable(t.Env)
			}
		} else {
			remove(table, mistralStdioKeys)
			if old != "http" {
				old = "streamable-http"
			}
			table["transport"] = old
			table["url"] = t.URL
			if err := setMistralHeaders(table, s.Name, t.Headers); err != nil {
				return "", err
			}
		}
		current, ok := mistralSeconds(table["tool_timeout_sec"])
		switch {
		case ok && t.Timeout != nil && current == *t.Timeout:
		case t.Timeout == nil:
			delete(table, "tool_timeout_sec")
		case *t.Timeout == 0:
			return "", invalid("Mistral Vibe requires a positive `tool_timeout_sec`")
		case *t.Timeout > math.MaxInt64:
			return "", invalid("Mistral Vibe MCP timeout exceeds TOML integer range")
		default:
			table["tool_timeout_sec"] = int64(*t.Timeout)
		}
		out = append(out, table)
	}
	root["mcp_servers"] = out
	return EncodeTOML(root, false), nil
}
