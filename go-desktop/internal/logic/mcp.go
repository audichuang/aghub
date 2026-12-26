package logic

// lib/mcp-utils.ts and the merge keys of lib/utils.ts.

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// ParseArgs splits a command line into arguments, honouring quotes.
func ParseArgs(input string) []string {
	args := []string{}
	var current strings.Builder
	var quote rune
	started := false
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case quote == '"' && c == '\\' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\'):
			i++
			current.WriteRune(runes[i])
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				current.WriteRune(c)
			}
		case c == '"' || c == '\'':
			quote, started = c, true
		case isSpace(c):
			if started {
				args = append(args, current.String())
				current.Reset()
				started = false
			}
		default:
			current.WriteRune(c)
			started = true
		}
	}
	if started {
		args = append(args, current.String())
	}
	return args
}

// FormatArgs is the inverse of ParseArgs.
func FormatArgs(args []string) string {
	return strings.Join(mapped(args, func(arg string) string {
		switch {
		case arg != "" && !strings.ContainsFunc(arg, func(r rune) bool { return isSpace(r) || r == '"' || r == '\'' }):
			return arg
		case strings.Contains(arg, "'"):
			return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(arg) + `"`
		}
		return "'" + arg + "'"
	}), " ")
}

// TransportForm is the server dialog as typed; Env and Headers are the editors'
// rows.
type TransportForm struct {
	Command string    `json:"command,omitzero"`
	Args    string    `json:"args,omitzero"`
	Env     []KeyPair `json:"envVars,omitzero"`
	URL     string    `json:"url,omitzero"`
	Headers []KeyPair `json:"httpHeaders,omitzero"`
	Timeout string    `json:"timeout,omitzero"`
}

// parseInt is Number.parseInt(s, 10), nil for NaN.
func parseInt(s string) *int64 {
	s = strings.TrimLeftFunc(s, isSpace)
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || end == 0 && (s[0] == '+' || s[0] == '-')) {
		end++
	}
	n, err := strconv.ParseInt(s[:end], 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func pairsMap(pairs []KeyPair) *map[string]string {
	if len(pairs) == 0 {
		return nil
	}
	m := KeyPairsToMap(pairs)
	return &m
}

// TransportFromForm builds a transport of kind stdio, sse or streamable_http.
func TransportFromForm(kind string, f TransportForm) api.TransportDto {
	t := api.TransportDto{Type: kind, Timeout: parseInt(f.Timeout)}
	if kind == "stdio" {
		t.Command, t.Args, t.Env = trim(f.Command), ParseArgs(f.Args), pairsMap(f.Env)
		return t
	}
	t.URL, t.Headers = trim(f.URL), pairsMap(f.Headers)
	return t
}

// Capitalize upper-cases the first letter and lower-cases the rest; it is also
// the name of an agent the server does not describe.
func Capitalize(s string) string {
	for _, r := range s {
		first := string(r)
		rest := s[len(first):]
		// JavaScript maps in full (ß to SS), and charAt(0) of a letter beyond
		// the BMP is half of it, which has no upper case.
		if r <= 0xFFFF {
			first = cases.Upper(language.Und).String(first)
		}
		return first + cases.Lower(language.Und).String(rest)
	}
	return ""
}

// McpImportConfig is one entry of an mcpServers JSON, as other tools write it.
type McpImportConfig struct {
	Command   string             `json:"command,omitzero"`
	Args      []string           `json:"args,omitzero"`
	Env       *map[string]string `json:"env,omitzero"`
	URL       string             `json:"url,omitzero"`
	Type      *string            `json:"type,omitzero"`
	Transport jsontext.Value     `json:"transport,omitzero"` // a string or {type}
	Headers   *map[string]string `json:"headers,omitzero"`
	Timeout   *float64           `json:"timeout,omitzero"`
}

// ImportedTransportType is stdio, sse, streamable_http, or "" for neither a
// command nor a URL.
func ImportedTransportType(c McpImportConfig) string {
	switch {
	case c.Command != "":
		return "stdio"
	case c.URL == "":
		return ""
	}
	var tag string
	if c.Type != nil {
		tag = *c.Type
	} else if json.Unmarshal(c.Transport, &tag) != nil {
		var object struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(c.Transport, &object)
		tag = object.Type
	}
	if slices.Contains([]string{"streamable_http", "http", "streamable-http", "streamableHttp"}, tag) {
		return "streamable_http"
	}
	return "sse"
}

// ImportConfigFromTransport is the reverse, for the export view.
func ImportConfigFromTransport(t api.TransportDto) McpImportConfig {
	var c McpImportConfig
	if t.Timeout != nil {
		seconds := float64(*t.Timeout)
		c.Timeout = &seconds
	}
	if t.Type == "stdio" {
		c.Command, c.Env = t.Command, t.Env
		if len(t.Args) > 0 {
			c.Args = t.Args
		}
		return c
	}
	c.URL, c.Headers = t.URL, t.Headers
	if t.Type == "streamable_http" {
		c.Type = &t.Type
	}
	return c
}

// McpImportJSON is the text "copy as JSON" puts on the clipboard.
func McpImportJSON(name string, t api.TransportDto) (string, error) {
	b, err := json.Marshal(map[string]map[string]McpImportConfig{"mcpServers": {name: ImportConfigFromTransport(t)}},
		jsontext.WithIndent("  "), json.Deterministic(true))
	return string(b), err
}

// The merge keys are stable-hash's output: store.json keeps the starred servers
// under them, so they must not change by a byte.

func hashString(s string) string {
	b, _ := jsontext.AppendQuote(nil, strings.ToValidUTF8(s, "\uFFFD"))
	return string(b)
}

// hashObject takes member, hash pairs in any order; stable-hash writes them in
// reverse order of their names.
func hashObject(members map[string]string) string {
	keys := slices.SortedFunc(maps.Keys(members), func(a, b string) int { return compareUnits(b, a) })
	out := "#"
	for _, k := range keys {
		out += k + ":" + members[k] + ","
	}
	return out
}

func hashStrings(m *map[string]string) string {
	members := map[string]string{}
	if m != nil {
		for k, v := range *m {
			members[k] = hashString(v)
		}
	}
	return hashObject(members)
}

// McpMergeKey is the same for two servers that differ only in name and timeout,
// or in the order of their arguments.
func McpMergeKey(t api.TransportDto) string {
	if t.Type == "stdio" {
		args := "@"
		for _, a := range slices.SortedFunc(slices.Values(t.Args), compareUnits) {
			args += hashString(a) + ","
		}
		return hashObject(map[string]string{"type": hashString("stdio"), "command": hashString(t.Command), "args": args, "env": hashStrings(t.Env)})
	}
	return hashObject(map[string]string{"type": hashString(t.Type), "url": hashString(t.URL), "headers": hashStrings(t.Headers)})
}

// SubAgentMergeKey merges the sub-agents that say the same.
func SubAgentMergeKey(a api.SubAgentResponse) string {
	orNull := func(s *string) string {
		if s == nil {
			return "null"
		}
		return hashString(*s)
	}
	return hashObject(map[string]string{"name": hashString(a.Name), "description": orNull(a.Description), "instruction": orNull(a.Instruction)})
}
