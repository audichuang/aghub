// Package format parses and serializes every MCP config dialect.
//
// Where the Rust parsers iterate a HashMap (OpenCode servers, every env and
// header map) its order is random; here it is file order or sorted.
package format

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

// Parse reads the MCP servers of a config document.
func Parse(d *agents.Dialect, content string) ([]model.McpServer, error) {
	_, content = cutMark(d, content)
	switch d.Format {
	case agents.JSONMap:
		return parseJSONMap(d, content)
	case agents.OpenCodeJSON:
		return parseOpenCode(content)
	case agents.OpenClawJSON:
		return parseOpenClaw(content)
	case agents.CodexTOML:
		return parseCodex(content)
	case agents.GrokTOML:
		return parseGrok(content)
	case agents.MistralTOML:
		return parseMistral(content)
	case agents.HermesYAML:
		return parseHermes(content)
	}
	return nil, fmt.Errorf("unknown MCP format %q", d.Format)
}

// cutMark is jsonc.CutMark for the JSON dialects. The others read a byte order
// mark themselves.
func cutMark(d *agents.Dialect, content string) (mark, rest string) {
	switch d.Format {
	case agents.JSONMap, agents.OpenCodeJSON, agents.OpenClawJSON:
		return jsonc.CutMark(content)
	}
	return "", content
}

// Serialize renders servers into the current document ("" when there is no
// file). Only the entries that change are written anew; what the Rust writer
// drops of the rest (comments, blank lines, key order, spelling) stays.
func Serialize(d *agents.Dialect, servers []model.McpServer, original string) (string, error) {
	mark, original := cutMark(d, original)
	rewritten, err := rewrite(d, servers, original)
	if err != nil {
		return "", err
	}
	return mark + keepRest(d, servers, original, rewritten), nil
}

// rewrite is the Rust writer of the dialect.
func rewrite(d *agents.Dialect, servers []model.McpServer, original string) (string, error) {
	switch d.Format {
	case agents.JSONMap:
		return serializeJSONMap(d, servers, original)
	case agents.OpenCodeJSON:
		return serializeOpenCode(servers, original)
	case agents.OpenClawJSON:
		return serializeOpenClaw(servers, original)
	case agents.CodexTOML:
		return serializeCodex(servers, original)
	case agents.GrokTOML:
		return serializeGrok(servers, original)
	case agents.MistralTOML:
		return serializeMistral(servers, original)
	case agents.HermesYAML:
		return serializeHermes(servers, original)
	}
	return "", fmt.Errorf("unknown MCP format %q", d.Format)
}

func invalid(format string, args ...any) error {
	return model.InvalidConfig(fmt.Sprintf(format, args...))
}

// vocabulary is how a dialect spells the transport kinds.
type vocabulary struct {
	tagKey, stdio, sse, http string
	aliases                  []string
}

func (v vocabulary) readsHTTP(tag string) bool {
	return v.http != "" && tag == v.http || slices.Contains(v.aliases, tag)
}

func (v vocabulary) refuseUnwritable(t model.McpTransport, subject string) error {
	if t.Type == model.SSE && v.sse == "" {
		return invalid("%s uses SSE, which this agent's config format cannot express; use streamable HTTP instead", subject)
	}
	return nil
}

func stdio(command string, args []string, env map[string]string) model.McpTransport {
	return model.McpTransport{Type: model.Stdio, Command: command, Args: args, Env: env}
}

func remote(kind model.TransportType, url string, headers map[string]string) model.McpTransport {
	return model.McpTransport{Type: kind, URL: url, Headers: headers}
}

// remoteTransport resolves the tag of a url entry; hasTag is false when absent.
func remoteTransport(url string, headers map[string]string, tag string, hasTag bool, v vocabulary, name, dialect string) (model.McpTransport, error) {
	switch {
	case hasTag && v.sse != "" && tag == v.sse:
		return remote(model.SSE, url, headers), nil
	case !hasTag || slices.Contains(v.aliases, tag):
		return remote(model.StreamableHTTP, url, headers), nil
	}
	return model.McpTransport{}, invalid("%s MCP server `%s` has unknown `%s` `%s`", dialect, name, v.tagKey, tag)
}

func mixed(dialect, name, stdioKeys, remoteKeys string) error {
	return invalid("%s MCP server `%s` mixes stdio keys (%s) with remote keys (%s)", dialect, name, stdioKeys, remoteKeys)
}

func missingTransport(dialect, name string) error {
	return invalid("%s MCP server `%s` has neither `command` nor `url`", dialect, name)
}

// scalar is the string form of a string, number or boolean.
func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case jsonc.Number:
		return string(x), true
	case bool:
		return strconv.FormatBool(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return jsonc.FormatFloat(x), true
	}
	return "", false
}

// stringObject is a string map as a JSON object, keys sorted.
func stringObject(m map[string]string) *jsonc.Object {
	o := jsonc.NewObject()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		o.Set(k, m[k])
	}
	return o
}

func stringArray(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func parseJSON(content, prefix string) (any, error) {
	v, err := jsonc.Parse(content)
	if err != nil {
		return nil, invalid("%sJSONC parse error: %v", prefix, err)
	}
	return v, nil
}

func patchJSON(original string, root *jsonc.Object, prefix string) (string, error) {
	out, err := jsonc.Patch(original, root)
	if err != nil {
		return "", invalid("%s%v", prefix, err)
	}
	return out, nil
}
