package inference

import (
	"path/filepath"
	"testing"
)

// An agent config may hold the address as typed while the inventory holds its
// normalised form; the Rust build then left the key behind.
func TestCascadeRemovesTypedAddress(t *testing.T) {
	for _, c := range []struct {
		name, stored, typed string
		format              Format
		key                 string
		removed             bool
	}{
		{"typed origin", "https://x.example/v1", "https://x.example", OpenAIResponses, "secret", true},
		{"typed case, port and slash", "https://x.example/v1", " https://X.EXAMPLE:443/ ", OpenAICompletions, "secret", true},
		{"anthropic trailing slash", "https://x.example", "https://x.example/", Anthropic, "secret", true},
		{"stored slash, typed bare", "https://x.example/", "https://x.example", Anthropic, "secret", true},
		{"another path", "https://x.example/v1", "https://x.example/v2", OpenAIResponses, "secret", false},
		// Anthropic appends /v1 itself, so these are two addresses.
		{"anthropic /v1", "https://x.example/v1", "https://x.example", Anthropic, "secret", false},
		{"another key", "https://x.example/v1", "https://x.example", OpenAIResponses, "other", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := storeAt(dir)
			p := must[Provider](t)(s.Create(Input{LatinName: "acme", DisplayName: "acme", Format: c.format,
				APIBaseURL: c.stored, APIKey: "secret"}))
			must[Binding](t)(s.CreateBinding(claudeID, p.ID, nil))
			claude := Claude{filepath.Join(dir, "claude.json")}
			put(t, claude.ConfigPath, `{"env":{"ANTHROPIC_BASE_URL":"`+c.typed+`","ANTHROPIC_AUTH_TOKEN":"`+c.key+`"}}`)
			openCode := OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "auth.json")}
			put(t, openCode.ConfigPath, `{"provider":{"typed":{"options":{"baseURL":"`+c.typed+`","apiKey":"`+c.key+`"}}}}`)

			noError(t, DeleteProviderReferences(s, p, claude, NewCodex(filepath.Join(dir, "config.toml")), openCode))
			if removed := member(t, claude.ConfigPath, "env") == nil; removed != c.removed {
				t.Errorf("claude removed = %v: %s", removed, text(t, claude.ConfigPath))
			}
			if removed := member(t, openCode.ConfigPath, "provider", "typed") == nil; removed != c.removed {
				t.Errorf("opencode removed = %v: %s", removed, text(t, openCode.ConfigPath))
			}
		})
	}
}

// settings.json as another provider wrote it stays, though the leaving one has
// the same address once normalised and the same key.
func TestCascadeLeavesTheExactOwner(t *testing.T) {
	dir := t.TempDir()
	s, _ := storeAt(dir)
	add := func(name, url string) Provider {
		p := must[Provider](t)(s.Create(Input{LatinName: name, DisplayName: name, Format: OpenAIResponses,
			APIBaseURL: url, APIKey: "secret"}))
		must[Binding](t)(s.CreateBinding(claudeID, p.ID, nil))
		return p
	}
	leaving := add("leaving", "https://x.example/v1")
	add("owner", "https://x.example")
	claude := Claude{filepath.Join(dir, "claude.json")}
	settings := `{"env":{"ANTHROPIC_BASE_URL":"https://x.example","ANTHROPIC_AUTH_TOKEN":"secret"}}`
	put(t, claude.ConfigPath, settings)
	noError(t, DeleteProviderReferences(s, leaving, claude, NewCodex(filepath.Join(dir, "config.toml")),
		OpenCode{filepath.Join(dir, "opencode.json"), filepath.Join(dir, "auth.json")}))
	if got := text(t, claude.ConfigPath); got != settings {
		t.Errorf("settings = %s", got)
	}
}
