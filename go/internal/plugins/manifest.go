package plugins

import (
	"fmt"
	"slices"
	"strings"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

// Author accepts a string, an object or an array of either.
type Author struct {
	Name       string
	Email, URL *string
}

// IsEmpty reports that the manifest named nobody.
func (a Author) IsEmpty() bool {
	return strings.TrimSpace(a.Name) == "" && a.Email == nil && a.URL == nil
}

func authorFrom(v any) (a Author) {
	switch v := v.(type) {
	case string:
		a.Name = strings.TrimSpace(v)
	case *jsonc.Object:
		str := func(key string) *string {
			x, _ := v.Get(key)
			if s, ok := x.(string); ok {
				return &s
			}
			return nil
		}
		if name := str("name"); name != nil {
			a.Name = *name
		}
		a.Email, a.URL = str("email"), str("url")
	case []any:
		var names []string
		for _, item := range v {
			one := authorFrom(item)
			if strings.TrimSpace(one.Name) != "" {
				names = append(names, one.Name)
			}
			if a.Email == nil {
				a.Email = one.Email
			}
			if a.URL == nil {
				a.URL = one.URL
			}
		}
		a.Name = strings.Join(names, ", ")
	}
	return a
}

// pathList accepts one path or an array of them, dropping blanks.
func pathList(p *[]string) func(any) error {
	return func(v any) error {
		var raw []any
		switch v := v.(type) {
		case nil:
			return nil
		case string:
			raw = []any{v}
		case []any:
			raw = v
		default:
			text, err := output.Marshal(v)
			if err != nil {
				return err
			}
			return fmt.Errorf("invalid plugin path value: %s", text)
		}
		*p = []string{}
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				*p = append(*p, strings.TrimSpace(s))
			}
		}
		return nil
	}
}

// Manifest is a plugin.json.
type Manifest struct {
	Name                                string
	Version                             *string
	Description                         string
	Author                              Author
	Homepage, Repository, License, Logo *string
	Keywords                            []string
	Skills, Agents, Commands            []string
	UserConfig                          any
}

func parseManifest(data []byte) (*Manifest, error) {
	v, err := parseJSON(data)
	if err != nil {
		return nil, err
	}
	return decodeManifest(v)
}

func decodeManifest(v any) (*Manifest, error) {
	m := &Manifest{}
	opt := func(name string, set func(any) error) field { return field{name: name, optional: true, set: set} }
	err := decodeStruct(v, "PluginManifest", []field{
		{name: "name", set: intoString(&m.Name)},
		opt("version", intoOption(&m.Version)),
		opt("description", intoString(&m.Description)),
		opt("author", func(v any) error { m.Author = authorFrom(v); return nil }),
		opt("homepage", intoOption(&m.Homepage)),
		opt("repository", intoOption(&m.Repository)),
		opt("license", intoOption(&m.License)),
		opt("keywords", optionally(intoStrings(&m.Keywords))),
		opt("logo", intoOption(&m.Logo)),
		opt("skills", pathList(&m.Skills)),
		opt("agents", pathList(&m.Agents)),
		opt("commands", pathList(&m.Commands)),
		opt("user_config", func(v any) error { m.UserConfig = v; return nil }),
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// findManifest returns the plugin's manifest path, "" when it has none.
func findManifest(dir string) string {
	for _, name := range manifestCandidates {
		if path := paths.Join(dir, name); paths.Exists(path) {
			return path
		}
	}
	return ""
}

// readManifest is nil, nil for a plugin without one.
func readManifest(installPath string) (*Manifest, error) {
	path := findManifest(installPath)
	if path == "" {
		return nil, nil
	}
	data, err := readText(path)
	if err != nil {
		return nil, err
	}
	return parseManifest(data)
}

// HookAction is one command of a hook.
type HookAction struct {
	Type    string
	Command *string
	Timeout *uint32
}

// HookDefinition is the hooks behind one matcher.
type HookDefinition struct {
	Matcher *string
	Hooks   []HookAction
}

// listOf decodes each element of an array.
func listOf[T any](p *[]T, decode func(any, *T) error) func(any) error {
	return func(v any) error {
		list, ok := v.([]any)
		if !ok {
			return invalidType(v, "a sequence")
		}
		out := make([]T, len(list))
		for i, item := range list {
			if err := decode(item, &out[i]); err != nil {
				return err
			}
		}
		*p = out
		return nil
	}
}

// mapOf decodes each member of an object.
func mapOf[T any](p *map[string]T, decode func(any, *T) error) func(any) error {
	return func(v any) error {
		o, ok := v.(*jsonc.Object)
		if !ok {
			return invalidType(v, "a map")
		}
		out := map[string]T{}
		for key, v := range o.All() {
			var item T
			if err := decode(v, &item); err != nil {
				return err
			}
			out[key] = item
		}
		*p = out
		return nil
	}
}

func decodeHookAction(v any, a *HookAction) error {
	return decodeStruct(v, "HookAction", []field{
		{name: "type", set: intoString(&a.Type)},
		{name: "command", optional: true, set: intoOption(&a.Command)},
		{name: "timeout", optional: true, set: optionally(func(v any) error {
			var n uint64
			if err := intoUint(&n, 32)(v); err != nil {
				return err
			}
			timeout := uint32(n)
			a.Timeout = &timeout
			return nil
		})},
	})
}

func decodeHookDefinition(v any, d *HookDefinition) error {
	return decodeStruct(v, "HookDefinition", []field{
		{name: "matcher", optional: true, set: intoOption(&d.Matcher)},
		{name: "hooks", set: listOf(&d.Hooks, decodeHookAction)},
	})
}

func parseHooks(data []byte) (hooks map[string][]HookDefinition, err error) {
	v, err := parseJSON(data)
	if err != nil {
		return nil, err
	}
	err = decodeStruct(v, "HooksManifest", []field{{name: "hooks", set: mapOf(&hooks,
		func(v any, list *[]HookDefinition) error { return listOf(list, decodeHookDefinition)(v) })}})
	if err != nil {
		return nil, err
	}
	return hooks, nil
}

// McpServer is one server a plugin ships.
type McpServer struct {
	Type         string
	Command, URL *string
	Args         []string
	Env, Headers map[string]string
	Note         *string
}

func decodeMcpServer(v any, s *McpServer) error {
	s.Type = "stdio"
	opt := func(name string, set func(any) error) field { return field{name: name, optional: true, set: set} }
	return decodeStruct(v, "McpServerConfig", []field{
		opt("type", intoString(&s.Type)),
		opt("command", intoOption(&s.Command)),
		opt("args", optionally(intoStrings(&s.Args))),
		opt("url", intoOption(&s.URL)),
		opt("env", optionally(intoStringMap(&s.Env))),
		opt("headers", optionally(intoStringMap(&s.Headers))),
		opt("note", intoOption(&s.Note)),
	})
}

// parseMcpJSON reads a .mcp.json, wrapped in "mcpServers" or flat. nil means
// there is nothing usable in it.
func parseMcpJSON(data []byte, log output.Log) map[string]McpServer {
	v, err := parseJSON(data)
	if err != nil {
		log.Debugf("Failed to parse MCP JSON: %s", err)
		return nil
	}
	var servers map[string]McpServer
	if decodeStruct(v, "McpConfig", []field{{name: "mcpServers", set: mapOf(&servers, decodeMcpServer)}}) == nil {
		return servers
	}
	o, ok := v.(*jsonc.Object)
	if !ok {
		return nil
	}
	servers = map[string]McpServer{}
	for name, v := range o.All() {
		if _, isObject := v.(*jsonc.Object); !isObject || strings.HasPrefix(name, "_") || name == "version" {
			continue
		}
		var s McpServer
		if decodeMcpServer(v, &s) == nil {
			servers[name] = s
		}
	}
	if len(servers) == 0 {
		return nil
	}
	return servers
}

// mcpFromManifest reads inline servers from the plugin manifest.
func mcpFromManifest(installPath string) (map[string]McpServer, error) {
	for _, name := range manifestCandidates {
		path := paths.Join(installPath, name)
		if !paths.Exists(path) {
			continue
		}
		data, err := readText(path)
		if err != nil {
			return nil, err
		}
		v, err := parseJSON(data)
		if err != nil {
			return nil, err
		}
		o, _ := v.(*jsonc.Object)
		i := slices.IndexFunc([]string{"mcpServers", "mcp_servers"}, func(k string) bool {
			_, ok := o.Get(k)
			return ok
		})
		if i < 0 {
			continue
		}
		member, _ := o.Get([]string{"mcpServers", "mcp_servers"}[i])
		var servers map[string]McpServer
		if mapOf(&servers, decodeMcpServer)(member) == nil {
			return servers, nil
		}
	}
	return nil, nil
}
