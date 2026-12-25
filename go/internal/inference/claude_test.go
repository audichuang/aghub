package inference

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

func claudeAt(t *testing.T) (Claude, Store, string) {
	dir := t.TempDir()
	s, _ := storeAt(dir)
	return Claude{filepath.Join(dir, "settings.json")}, s, dir
}

func anthropicProvider(t *testing.T, s Store, name, url, key string) Provider {
	t.Helper()
	latin := strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
	return must[Provider](t)(s.Create(Input{LatinName: latin, DisplayName: name, Format: Anthropic, APIBaseURL: url, APIKey: key}))
}

func value(s *string) string {
	if s == nil {
		return "<none>"
	}
	return *s
}

func TestClaudeLoadReadsAuthTokenAndNormalizedModels(t *testing.T) {
	a, _, _ := claudeAt(t)
	put(t, a.ConfigPath, `{
		"model": "claude-top",
		"permissions": { "allow": ["Read"] },
		"env": {
			"ANTHROPIC_BASE_URL": "https://api.example.com",
			"ANTHROPIC_AUTH_TOKEN": "sk-test",
			"ANTHROPIC_MODEL": "claude-env",
			"ANTHROPIC_SMALL_FAST_MODEL": "claude-haiku",
			"ANTHROPIC_DEFAULT_SONNET_MODEL": "claude-sonnet",
			"KEEP": "1"
		}
	}`)
	c := must[ClaudeConfig](t)(a.ConfigState())
	got := []string{value(c.APIBaseURL), value(c.APIKey), value(c.APIKeyEnvName), value(c.Model), value(c.HaikuModel), value(c.SonnetModel), value(c.OpusModel)}
	want := "https://api.example.com sk-test ANTHROPIC_AUTH_TOKEN claude-top claude-haiku claude-sonnet claude-top"
	if strings.Join(got, " ") != want {
		t.Fatalf("state = %v", got)
	}
	state := must[AgentState](t)(a.LoadProviders())
	p := state.Providers[0]
	if len(state.Providers) != 1 || state.DefaultModel.ModelID != "claude-top" || p.ID != "primary" || p.Name != "Custom" ||
		p.Source != SourceClosedSlot || *p.Format != Anthropic || *p.APIBaseURL != "https://api.example.com" ||
		p.Credential != (Credential{Type: EnvVarCredential, Name: "ANTHROPIC_AUTH_TOKEN"}) ||
		len(p.Models) != 3 || p.Models[0].ID != "claude-top" || p.Models[1].ID != "claude-haiku" || p.Models[2].ID != "claude-sonnet" {
		t.Fatalf("provider = %+v", p)
	}
}

func TestClaudeSaveKeepsAuthFieldAndAliases(t *testing.T) {
	a, _, _ := claudeAt(t)
	put(t, a.ConfigPath, `{
		"model": "claude-sonnet-4-5",
		"env": {
			"ANTHROPIC_BASE_URL": "https://api.example.com",
			"ANTHROPIC_AUTH_TOKEN": "sk-test",
			"ANTHROPIC_MODEL": "claude-sonnet-4-5",
			"ANTHROPIC_DEFAULT_HAIKU_MODEL": "claude-haiku-4-5",
			"ANTHROPIC_DEFAULT_SONNET_MODEL": "claude-sonnet-4-5",
			"ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-opus-4-5",
			"KEEP": "1"
		}
	}`)
	noError(t, a.SaveProviders(must[AgentState](t)(a.LoadProviders())))
	wantMember(t, a.ConfigPath, "sk-test", "env", "ANTHROPIC_AUTH_TOKEN")
	wantMember(t, a.ConfigPath, nil, "env", "ANTHROPIC_API_KEY")
	wantMember(t, a.ConfigPath, "https://api.example.com", "env", "ANTHROPIC_BASE_URL")
	wantMember(t, a.ConfigPath, "claude-sonnet-4-5", "model")
	wantMember(t, a.ConfigPath, "claude-sonnet-4-5", "env", "ANTHROPIC_MODEL")
	wantMember(t, a.ConfigPath, "claude-haiku-4-5", "env", "ANTHROPIC_DEFAULT_HAIKU_MODEL")
	wantMember(t, a.ConfigPath, "claude-sonnet-4-5", "env", "ANTHROPIC_DEFAULT_SONNET_MODEL")
	wantMember(t, a.ConfigPath, "claude-opus-4-5", "env", "ANTHROPIC_DEFAULT_OPUS_MODEL")
	wantMember(t, a.ConfigPath, "1", "env", "KEEP")
}

func TestClaudeModelChangeDefaultsAliases(t *testing.T) {
	a, _, _ := claudeAt(t)
	put(t, a.ConfigPath, `{
		"env": {
			"ANTHROPIC_BASE_URL": "https://api.example.com",
			"ANTHROPIC_API_KEY": "sk-old",
			"ANTHROPIC_MODEL": "claude-old",
			"ANTHROPIC_SMALL_FAST_MODEL": "claude-haiku-old"
		}
	}`)
	noError(t, a.SaveConfigState(ClaudeConfig{APIBaseURL: ptr("https://api.example.com"), APIKey: ptr("sk-new"), Model: ptr("claude-new")}))
	wantMember(t, a.ConfigPath, "claude-new", "model")
	wantMember(t, a.ConfigPath, "sk-new", "env", "ANTHROPIC_API_KEY")
	wantMember(t, a.ConfigPath, nil, "env", "ANTHROPIC_AUTH_TOKEN")
	for _, name := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL"} {
		wantMember(t, a.ConfigPath, "claude-new", "env", name)
	}
	wantMember(t, a.ConfigPath, nil, "env", "ANTHROPIC_SMALL_FAST_MODEL")
}

func TestClaudeClearRemovesOnlyProviderKeys(t *testing.T) {
	a, _, _ := claudeAt(t)
	put(t, a.ConfigPath, `{
		"model": "claude-sonnet-4-5",
		"permissions": { "allow": ["Read"] },
		"env": {
			"ANTHROPIC_BASE_URL": "https://api.example.com",
			"ANTHROPIC_API_KEY": "sk-test",
			"ANTHROPIC_MODEL": "claude-sonnet-4-5",
			"ANTHROPIC_AUTH_TOKEN": "legacy",
			"ANTHROPIC_SMALL_FAST_MODEL": "small-fast",
			"ANTHROPIC_DEFAULT_HAIKU_MODEL": "haiku",
			"ANTHROPIC_DEFAULT_SONNET_MODEL": "sonnet",
			"ANTHROPIC_DEFAULT_OPUS_MODEL": "opus",
			"KEEP": "1"
		}
	}`)
	noError(t, a.ClearProviderConfig())
	wantMember(t, a.ConfigPath, "1", "env", "KEEP")
	for _, name := range []string{"BASE_URL", "API_KEY", "MODEL", "AUTH_TOKEN", "SMALL_FAST_MODEL", "DEFAULT_HAIKU_MODEL", "DEFAULT_SONNET_MODEL", "DEFAULT_OPUS_MODEL"} {
		wantMember(t, a.ConfigPath, nil, "env", "ANTHROPIC_"+name)
	}
	wantMember(t, a.ConfigPath, nil, "model")
	if member(t, a.ConfigPath, "permissions") == nil {
		t.Error("permissions lost")
	}
}

// Unlike the Rust build, whose removal moves the last member into the hole.
func TestClaudeRemovalKeepsOrder(t *testing.T) {
	a, _, _ := claudeAt(t)
	put(t, a.ConfigPath, `{"model":"m","a":1,"apiBaseUrl":"u","env":{"x":"1","ANTHROPIC_MODEL":"m","y":"2","z":"3"},"b":2,"c":3}`)
	noError(t, a.ClearProviderConfig())
	want := "{\n  \"a\": 1,\n  \"env\": {\n    \"x\": \"1\",\n    \"y\": \"2\",\n    \"z\": \"3\"\n  },\n  \"b\": 2,\n  \"c\": 3\n}"
	if got := text(t, a.ConfigPath); got != want {
		t.Fatalf("settings = %q, want %q", got, want)
	}
}

func TestClaudeActiveBindingTracksSwitches(t *testing.T) {
	a, s, _ := claudeAt(t)
	first := anthropicProvider(t, s, "Anthropic One", "https://api.one.example", "sk-one")
	second := anthropicProvider(t, s, "Anthropic Two", "https://api.two.example", "sk-two")
	one := must[AgentBinding](t)(a.AddBinding(s, first, "sk-one", true))
	two := must[AgentBinding](t)(a.AddBinding(s, second, "sk-two", false))
	if state := must[AgentState](t)(a.BindingsState(s)); state.DefaultModel != nil {
		t.Fatalf("default model = %+v", state.DefaultModel)
	}
	if got := must[string](t)(a.ActiveBindingID(s)); got != one.ID {
		t.Fatalf("active = %q, want %q", got, one.ID)
	}
	must[AgentState](t)(a.SetActiveBinding(s, two.ID))
	if got := must[string](t)(a.ActiveBindingID(s)); got != two.ID {
		t.Fatalf("active = %q, want %q", got, two.ID)
	}
	wantMember(t, a.ConfigPath, "https://api.two.example", "env", "ANTHROPIC_BASE_URL")
}

func TestClaudeOfficialLogin(t *testing.T) {
	a, s, _ := claudeAt(t)
	put(t, a.ConfigPath, "{}")
	state := must[AgentState](t)(a.BindingsState(s))
	if p := state.Providers[0]; p.ID != OfficialLoginProviderID || p.Source != SourceBuiltIn || *p.Format != Anthropic {
		t.Fatalf("first = %+v", p)
	}
	put(t, a.ConfigPath, `{ "permissions": { "allow": ["Read"] } }`)
	if got := must[string](t)(a.ActiveProviderID(s)); got != OfficialLoginProviderID {
		t.Fatalf("active = %q", got)
	}
}

func TestClaudeSwitchToOfficialLoginClearsEnv(t *testing.T) {
	a, s, _ := claudeAt(t)
	put(t, a.ConfigPath, `{
		"model": "claude-sonnet-4-5",
		"permissions": { "allow": ["Read"] },
		"env": {
			"ANTHROPIC_BASE_URL": "https://api.example.com",
			"ANTHROPIC_AUTH_TOKEN": "sk-test",
			"ANTHROPIC_MODEL": "claude-sonnet-4-5",
			"KEEP": "1"
		}
	}`)
	must[AgentState](t)(a.SetActiveBinding(s, OfficialLoginProviderID))
	for _, name := range []string{"AUTH_TOKEN", "BASE_URL", "MODEL"} {
		wantMember(t, a.ConfigPath, nil, "env", "ANTHROPIC_"+name)
	}
	wantMember(t, a.ConfigPath, "1", "env", "KEEP")
	wantMember(t, a.ConfigPath, nil, "model")
	if got := must[string](t)(a.ActiveProviderID(s)); got != OfficialLoginProviderID {
		t.Fatalf("active = %q", got)
	}
}

func TestClaudeSyncThenOfficialLogin(t *testing.T) {
	a, s, _ := claudeAt(t)
	put(t, a.ConfigPath, "{}")
	p := Provider{ID: "inv-anthropic", LatinName: "my-anthropic", DisplayName: "My Anthropic", Format: Anthropic,
		APIBaseURL: "https://api.anthropic.com", Models: []string{"claude-sonnet-4-5"}}
	noError(t, a.SyncActiveBinding(p, "sk-live-key", ptr("claude-sonnet-4-5")))
	wantMember(t, a.ConfigPath, "sk-live-key", "env", "ANTHROPIC_AUTH_TOKEN")
	wantMember(t, a.ConfigPath, "https://api.anthropic.com", "env", "ANTHROPIC_BASE_URL")
	must[AgentState](t)(a.SetActiveBinding(s, OfficialLoginProviderID))
	if got := must[string](t)(a.ActiveProviderID(s)); got != OfficialLoginProviderID {
		t.Fatalf("active = %q", got)
	}
	wantMember(t, a.ConfigPath, nil, "env")
}

// Active, with no key in the keyring and none in settings.json: Rust moves the
// binding to the provider's new model and then answers that there is no key.
func TestClaudeResyncWithoutAKeyChangesNothing(t *testing.T) {
	a, s, dir := claudeAt(t)
	p := anthropicProvider(t, s, "Acme", "https://a.example", "sk-test")
	row := must[AgentBinding](t)(a.AddBinding(s, p, "sk-test", false))
	old := "old-model"
	must[Binding](t)(s.UpdateBinding(claudeID, row.ID, &old))
	put(t, filepath.Join(dir, "settings.json"), `{"env":{"ANTHROPIC_BASE_URL":"https://a.example","ANTHROPIC_MODEL":"old-model"}}`)
	_, keys := storeAt(dir)
	put(t, keys.Path, `{}`)
	before := text(t, a.ConfigPath)
	_, got, err := a.ResyncBinding(s, row.ID)
	if !errors.Is(err, ErrNoStoredKey) || got.DisplayName != "Acme" {
		t.Fatalf("%v %+v", err, got)
	}
	if after := must[Binding](t)(s.Binding(claudeID, row.ID)); value(after.Model) != old || text(t, a.ConfigPath) != before {
		t.Fatalf("a refused re-sync changed the binding: %+v", after)
	}
}
