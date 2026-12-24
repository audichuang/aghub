package logic

// lib/deep-link.ts.

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// DeepLinkIntent is what an aghub://import link asks for: Kind is
// skill-market-install or mcp-config-install.
type DeepLinkIntent struct {
	Kind        string `json:"kind"`
	RawURL      string `json:"rawUrl"`
	Source      string `json:"source,omitzero"`
	Name        string `json:"name"`
	Title       string `json:"title,omitzero"`
	Author      string `json:"author,omitzero"`
	Description string `json:"description,omitzero"`
	// Transport is the object of the link, unknown members included.
	Transport map[string]any `json:"transport,omitzero"`
	Timeout   *float64       `json:"timeout,omitzero"`
}

// ParseDeepLink returns the intent, or the translation key of why there is none.
func ParseDeepLink(raw string) (*DeepLinkIntent, string) {
	u, ok := parseURL(raw)
	if !ok {
		return nil, "deepLinkInvalidUrl"
	}
	route := u.host
	if route == "" {
		route = strings.TrimPrefix(u.path, "/")
	}
	if u.scheme != "aghub" || route != "import" {
		return nil, "deepLinkUnsupported"
	}
	switch u.param("type") {
	case "skill":
		intent := &DeepLinkIntent{
			Kind: "skill-market-install", RawURL: raw,
			Source: trim(u.param("source")), Name: trim(u.param("name")),
			Title: trim(u.param("title")), Author: trim(u.param("author")),
			Description: trim(u.param("description")),
		}
		if intent.Source == "" || intent.Name == "" {
			return nil, "deepLinkInvalidSkill"
		}
		return intent, ""
	case "mcp":
		if intent, ok := parseMcpPayload(trim(u.param("payload"))); ok {
			intent.RawURL = raw
			return intent, ""
		}
		return nil, "deepLinkInvalidMcp"
	}
	return nil, "deepLinkUnsupportedType"
}

func decodeBase64URL(s string) ([]byte, bool) {
	s = strings.NewReplacer("-", "+", "_", "/", " ", "", "\t", "", "\n", "", "\f", "", "\r", "").Replace(s)
	b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	return b, err == nil
}

func parseMcpPayload(payload string) (*DeepLinkIntent, bool) {
	raw, ok := decodeBase64URL(payload)
	if payload == "" || !ok {
		return nil, false
	}
	text := strings.TrimPrefix(strings.ToValidUTF8(string(raw), "\uFFFD"), "\uFEFF")
	var parsed map[string]any
	if json.Unmarshal([]byte(text), &parsed) != nil {
		return nil, false
	}
	name, ok := parsed["name"].(string)
	if !ok {
		return nil, false
	}
	transport, ok := parsed["transport"].(map[string]any)
	if _, valid := transportOf(transport); !ok || !valid {
		return nil, false
	}
	intent := &DeepLinkIntent{Kind: "mcp-config-install", Name: name, Transport: transport}
	if v, present := parsed["timeout"]; present {
		n, ok := v.(float64)
		if !ok {
			return nil, false
		}
		intent.Timeout = &n
	}
	return intent, true
}

// stringMap is isStringMap, which lets anything falsy through and takes an
// array of strings for a map; only an object is one to show.
func stringMap(v any) (*map[string]string, bool) {
	switch m := v.(type) {
	case nil:
		return nil, true
	case bool:
		return nil, !m
	case float64:
		return nil, m == 0
	case string:
		return nil, m == ""
	case []any:
		_, ok := stringList(m)
		return nil, ok
	case map[string]any:
		out := map[string]string{}
		for k, entry := range m {
			s, ok := entry.(string)
			if !ok {
				return nil, false
			}
			out[k] = s
		}
		return &out, true
	}
	return nil, false
}

func stringList(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(list))
	for i, entry := range list {
		if out[i], ok = entry.(string); !ok {
			return nil, false
		}
	}
	return out, true
}

// transportOf checks a transport as the TypeScript does and types what the
// dialog shows of it; a member of another shape is only passed on.
func transportOf(m map[string]any) (api.TransportDto, bool) {
	t := api.TransportDto{}
	t.Type, _ = m["type"].(string)
	if n, ok := m["timeout"].(float64); ok && n == math.Trunc(n) {
		seconds := int64(n)
		t.Timeout = &seconds
	}
	var ok bool
	switch t.Type {
	case "stdio":
		if t.Command, ok = m["command"].(string); !ok {
			return t, false
		}
		if args, present := m["args"]; present {
			if t.Args, ok = stringList(args); !ok {
				return t, false
			}
		}
		t.Env, ok = stringMap(m["env"])
		return t, ok
	case "sse", "streamable_http":
		if t.URL, ok = m["url"].(string); !ok {
			return t, false
		}
		t.Headers, ok = stringMap(m["headers"])
		return t, ok
	}
	return t, false
}

// TransportDto is the transport as the dialog reads it.
func (i *DeepLinkIntent) TransportDto() api.TransportDto {
	t, _ := transportOf(i.Transport)
	return t
}

// Request is what the dialog posts for each agent: the link's transport object
// untouched, not the typed reading of it.
func (i *DeepLinkIntent) Request() api.LinkedMcpRequest {
	return api.LinkedMcpRequest{Name: i.Name, Transport: i.Transport, Timeout: i.Timeout}
}

// TransportSummary is a transport in one line.
func TransportSummary(t api.TransportDto) string {
	if t.Type != "stdio" {
		return t.URL
	}
	return strings.Join(append([]string{t.Command}, t.Args...), " ")
}
