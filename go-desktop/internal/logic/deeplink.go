package logic

// lib/deep-link.ts.

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/audichuang/aghub/go-desktop/internal/api"
)

// DeepLinkIntent is what an aghub://import link asks for: Kind is
// skill-market-install or mcp-config-install.
type DeepLinkIntent struct {
	Kind        string            `json:"kind"`
	RawURL      string            `json:"rawUrl"`
	Source      string            `json:"source,omitzero"`
	Name        string            `json:"name"`
	Title       string            `json:"title,omitzero"`
	Author      string            `json:"author,omitzero"`
	Description string            `json:"description,omitzero"`
	Transport   *api.TransportDto `json:"transport,omitzero"`
	Timeout     *float64          `json:"timeout,omitzero"`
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
	transport, ok := transportOf(parsed["transport"])
	if !ok {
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

// stringMap accepts what is absent and an object of strings.
func stringMap(v any) (*map[string]string, bool) {
	switch m := v.(type) {
	case nil:
		return nil, true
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

func transportOf(v any) (*api.TransportDto, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	t := &api.TransportDto{}
	t.Type, _ = m["type"].(string)
	if n, ok := m["timeout"].(float64); ok {
		seconds := int64(n)
		t.Timeout = &seconds
	}
	switch t.Type {
	case "stdio":
		t.Command, ok = m["command"].(string)
		if !ok {
			return nil, false
		}
		if args, present := m["args"]; present {
			list, ok := args.([]any)
			if !ok {
				return nil, false
			}
			t.Args = []string{}
			for _, a := range list {
				s, ok := a.(string)
				if !ok {
					return nil, false
				}
				t.Args = append(t.Args, s)
			}
		}
		t.Env, ok = stringMap(m["env"])
		return t, ok
	case "sse", "streamable_http":
		t.URL, ok = m["url"].(string)
		if !ok {
			return nil, false
		}
		t.Headers, ok = stringMap(m["headers"])
		return t, ok
	}
	return nil, false
}

// TransportSummary is a transport in one line.
func TransportSummary(t api.TransportDto) string {
	if t.Type != "stdio" {
		return t.URL
	}
	return strings.Join(append([]string{t.Command}, t.Args...), " ")
}
