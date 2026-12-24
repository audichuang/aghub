package format

import (
	"maps"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/serdeyaml"
)

var hermesVocabulary = vocabulary{tagKey: "transport", sse: "sse", aliases: []string{"http", "streamable-http"}}

func isString(n *serdeyaml.Node) bool { return n.Kind == serdeyaml.Scalar && n.Tag == serdeyaml.Str }

func isNull(n *serdeyaml.Node) bool { return n.Kind == serdeyaml.Scalar && n.Tag == serdeyaml.Null }

func yamlStrings(n *serdeyaml.Node, name, field string) (map[string]string, error) {
	if n.Kind != serdeyaml.Mapping {
		return nil, invalid("Hermes MCP server `%s` field `%s` must be a mapping", name, field)
	}
	m := map[string]string{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if !isString(k) {
			return nil, invalid("Hermes MCP server `%s` field `%s` has a non-string key", name, field)
		}
		if !isString(v) {
			return nil, invalid("Hermes MCP server `%s` field `%s`.`%s` must be a string", name, field, k.Value)
		}
		m[k.Value] = v.Value
	}
	return m, nil
}

func parseHermes(content string) ([]model.McpServer, error) {
	if strings.TrimSpace(content) == "" {
		return nil, nil
	}
	root, err := serdeyaml.Parse(content)
	if err != nil {
		return nil, invalid("invalid Hermes config YAML: %v", err)
	}
	servers := serdeyaml.Get(root, "mcp_servers")
	if servers == nil || isNull(servers) {
		return nil, nil
	}
	if servers.Kind != serdeyaml.Mapping {
		return nil, invalid("`mcp_servers` is not a mapping")
	}
	var out []model.McpServer
	for i := 0; i+1 < len(servers.Content); i += 2 {
		if !isString(servers.Content[i]) {
			return nil, invalid("`mcp_servers` has a non-string server name")
		}
		s, err := hermesEntry(servers.Content[i].Value, servers.Content[i+1])
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func hermesEntry(name string, server *serdeyaml.Node) (model.McpServer, error) {
	none := model.McpServer{}
	if server.Kind != serdeyaml.Mapping {
		return none, invalid("Hermes MCP server `%s` is not a mapping", name)
	}
	field := func(key string) *serdeyaml.Node { return serdeyaml.Get(server, key) }
	has := func(keys ...string) bool {
		return slices.ContainsFunc(keys, func(k string) bool { return field(k) != nil })
	}
	enabled := true
	if v := field("enabled"); v != nil {
		if v.Kind != serdeyaml.Scalar || v.Tag != serdeyaml.Bool {
			return none, invalid("Hermes MCP server `%s` field `enabled` must be a boolean", name)
		}
		enabled = v.Value == "true"
	}
	if has("command", "args", "env") && has("url", "headers") {
		return none, mixed("Hermes", name, "command/args/env", "url/headers")
	}
	str := func(key string) (string, error) {
		v := field(key)
		if !isString(v) {
			return "", invalid("Hermes MCP server `%s` field `%s` must be a string", name, key)
		}
		return v.Value, nil
	}
	strmap := func(key string) (map[string]string, error) {
		v := field(key)
		if v == nil {
			return nil, nil
		}
		return yamlStrings(v, name, key)
	}
	var t model.McpTransport
	switch {
	case has("command"):
		command, err := str("command")
		if err != nil {
			return none, err
		}
		var args []string
		if v := field("args"); v != nil {
			if v.Kind != serdeyaml.Sequence {
				return none, invalid("Hermes MCP server `%s` field `args` must be a sequence", name)
			}
			for _, item := range v.Content {
				if !isString(item) {
					return none, invalid("Hermes MCP server `%s` field `args` must contain only strings", name)
				}
				args = append(args, item.Value)
			}
		}
		env, err := strmap("env")
		if err != nil {
			return none, err
		}
		t = stdio(command, args, env)
	case has("url"):
		url, err := str("url")
		if err != nil {
			return none, err
		}
		headers, err := strmap("headers")
		if err != nil {
			return none, err
		}
		tag := ""
		if v := field("transport"); v != nil {
			// The one field Rust matches without looking through a tag.
			if !isString(v) || v.Custom != "" {
				return none, invalid("Hermes MCP server `%s` field `transport` must be a string", name)
			}
			tag = v.Value
		}
		if t, err = remoteTransport(url, headers, tag, has("transport"), hermesVocabulary, name, "Hermes"); err != nil {
			return none, err
		}
	default:
		return none, missingTransport("Hermes", name)
	}
	return model.McpServer{Name: name, Enabled: enabled, Transport: t}, nil
}

func yamlMap(m map[string]string) *serdeyaml.Node {
	out := serdeyaml.NewMapping()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		serdeyaml.Set(out, k, serdeyaml.String(m[k]))
	}
	return out
}

func serializeHermes(servers []model.McpServer, original string) (string, error) {
	root := serdeyaml.NewMapping()
	if strings.TrimSpace(original) != "" {
		parsed, err := serdeyaml.Parse(original)
		if err != nil {
			return "", invalid("failed to parse existing Hermes config: %v", err)
		}
		if parsed == nil || parsed.Kind != serdeyaml.Mapping {
			return "", invalid("Hermes config root is not a mapping")
		}
		root = parsed
	}
	existing := serdeyaml.Get(root, "mcp_servers")
	if existing == nil || isNull(existing) {
		existing = serdeyaml.NewMapping()
	} else if existing.Kind != serdeyaml.Mapping {
		return "", invalid("existing `mcp_servers` is not a mapping")
	}
	out := serdeyaml.NewMapping()
	for _, s := range servers {
		entry := serdeyaml.NewMapping()
		if v := serdeyaml.Get(existing, s.Name); v != nil && !isNull(v) {
			if v.Kind != serdeyaml.Mapping {
				return "", invalid("existing entry for `%s` is not a mapping", s.Name)
			}
			entry.Content = slices.Clone(v.Content)
		}
		t := s.Transport
		if err := hermesVocabulary.refuseUnwritable(t, "MCP server '"+s.Name+"'"); err != nil {
			return "", err
		}
		for _, key := range []string{"command", "args", "env", "url", "headers", "transport"} {
			serdeyaml.Remove(entry, key)
		}
		set := func(key string, v *serdeyaml.Node) { serdeyaml.Set(entry, key, v) }
		if t.Type == model.Stdio {
			set("command", serdeyaml.String(t.Command))
			args := &serdeyaml.Node{Kind: serdeyaml.Sequence}
			for _, a := range t.Args {
				args.Content = append(args.Content, serdeyaml.String(a))
			}
			set("args", args)
			if t.Env != nil {
				set("env", yamlMap(t.Env))
			}
		} else {
			set("url", serdeyaml.String(t.URL))
			if t.Type == model.SSE {
				set("transport", serdeyaml.String("sse"))
			}
			if t.Headers != nil {
				set("headers", yamlMap(t.Headers))
			}
		}
		set("enabled", serdeyaml.Boolean(s.Enabled))
		serdeyaml.Set(out, s.Name, entry)
	}
	serdeyaml.Set(root, "mcp_servers", out)
	text, err := serdeyaml.Marshal(root)
	if err != nil {
		return "", invalid("failed to serialize Hermes config: %v", err)
	}
	return text, nil
}
