package inference

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func codexAt(t *testing.T, config string) (Codex, Store, string) {
	dir := t.TempDir()
	s, _ := storeAt(dir)
	a := NewCodex(filepath.Join(dir, "config.toml"))
	if config != "" {
		put(t, a.ConfigPath, config)
	}
	return a, s, dir
}

func responsesProvider() Provider {
	return Provider{ID: "inventory-id", LatinName: "openrouter", DisplayName: "OpenRouter", Format: OpenAIResponses,
		APIBaseURL: "https://openrouter.ai/api/v1", Models: []string{"openai/gpt-5.4"}}
}

func inventoryProvider(t *testing.T, s Store) Provider {
	t.Helper()
	return must[Provider](t)(s.Create(Input{LatinName: "openrouter", DisplayName: "OpenRouter", Format: OpenAIResponses,
		APIBaseURL: "https://openrouter.ai/api/v1", APIKey: "sk-test", Models: []string{"openai/gpt-5.4"}}))
}

func providerByID(t *testing.T, providers []AgentBinding, id string) AgentBinding {
	t.Helper()
	i := slices.IndexFunc(providers, func(p AgentBinding) bool { return p.ID == id })
	if i < 0 {
		t.Fatalf("no provider %q in %+v", id, providers)
	}
	return providers[i]
}

func profileByID(t *testing.T, state CodexState, id string) CodexProfile {
	t.Helper()
	i := slices.IndexFunc(state.Profiles, func(p CodexProfile) bool { return p.ID == id })
	if i < 0 {
		t.Fatalf("no profile %q", id)
	}
	return state.Profiles[i]
}

const routerTable = `
[model_providers.openrouter]
name = "OpenRouter"
base_url = "https://openrouter.ai/api/v1"
wire_api = "responses"
`

func TestCodexLoadReadsProvidersAndSelection(t *testing.T) {
	a, _, _ := codexAt(t, "model = \"openai/gpt-5.4\"\nmodel_provider = \"openrouter\"\n"+routerTable+"env_key = \"OPENROUTER_API_KEY\"\n")
	state := must[AgentState](t)(a.LoadProviders())
	p := providerByID(t, state.Providers, "openrouter")
	if len(state.Providers) != 2 || p.Name != "OpenRouter" || *p.Format != OpenAIResponses || *p.APIBaseURL != "https://openrouter.ai/api/v1" ||
		p.Credential != (Credential{Type: EnvVarCredential, Name: "OPENROUTER_API_KEY"}) || p.Source != SourceExternal {
		t.Fatalf("provider = %+v", p)
	}
	if d := state.DefaultModel; *d.ProviderID != "openrouter" || d.ModelID != "openai/gpt-5.4" {
		t.Fatalf("default = %+v", d)
	}
}

func TestCodexDefaultsToOpenAILogin(t *testing.T) {
	a, s, _ := codexAt(t, `model = "gpt-5.4"`)
	state := must[CodexState](t)(a.ProfileState(s))
	p := state.Providers[0]
	if state.ActiveProfileID != CodexDefaultProfileID || len(state.Providers) != 1 || p.ID != "openai" || p.Source != SourceBuiltIn ||
		p.APIBaseURL != nil || p.Credential.Type != AgentStoreCredential || *p.Credential.ID != "openai" {
		t.Fatalf("state = %+v", state)
	}
	if d := state.Profiles[0]; !d.IsDefault || !d.IsActive || d.SelectedProviderID != "openai" || *d.Model != "gpt-5.4" {
		t.Fatalf("profile = %+v", d)
	}
}

func TestCodexReadsOpenAIBaseURLOverride(t *testing.T) {
	a, _, _ := codexAt(t, "model = \"gpt-5.4\"\nopenai_base_url = \"https://proxy.example/v1\"\n")
	p := providerByID(t, must[AgentState](t)(a.LoadProviders()).Providers, "openai")
	if *p.APIBaseURL != "https://proxy.example/v1" {
		t.Fatalf("url = %q", *p.APIBaseURL)
	}
}

func TestCodexCanonicalizesExplicitOpenAI(t *testing.T) {
	a, _, _ := codexAt(t, "model_provider = \"openai\"\nmodel = \"gpt-5.4\"\nbase_url = \"https://legacy-openai.example/v1\"\n")
	state := must[AgentState](t)(a.LoadProviders())
	if d := state.DefaultModel; d.ProviderID != nil || d.ModelID != "gpt-5.4" {
		t.Fatalf("default = %+v", d)
	}
	if p := providerByID(t, state.Providers, "openai"); *p.APIBaseURL != "https://legacy-openai.example/v1" {
		t.Fatalf("url = %q", *p.APIBaseURL)
	}
	noError(t, a.SaveProviders(state))
	wantNoTOML(t, a.ConfigPath, "model_provider")
	wantTOML(t, a.ConfigPath, "gpt-5.4", "model")
	wantTOML(t, a.ConfigPath, "https://legacy-openai.example/v1", "base_url")
}

func TestCodexProfileOverrides(t *testing.T) {
	a, s, _ := codexAt(t, "profile = \"work\"\nmodel = \"gpt-5.4\"\nmodel_provider = \"openai\"\n\n[profiles.work]\nmodel = \"openai/gpt-5.4\"\nmodel_provider = \"openrouter\"\n"+routerTable)
	state := must[CodexState](t)(a.ProfileState(s))
	work := profileByID(t, state, "work")
	if state.ActiveProfileID != "work" || !work.IsActive || work.SelectedProviderID != "openrouter" || *work.Model != "openai/gpt-5.4" {
		t.Fatalf("work = %+v", work)
	}
	if d := profileByID(t, state, "default"); d.SelectedProviderID != "openai" || *d.Model != "gpt-5.4" {
		t.Fatalf("default = %+v", d)
	}
}

func TestCodexSetActiveProfileKeepsComments(t *testing.T) {
	a, s, _ := codexAt(t, "# user note\nmodel = \"gpt-5.4\"\n\n[profiles.work]\nmodel_provider = \"openrouter\"\n")
	state := must[CodexState](t)(a.SetActiveProfile(s, "work"))
	want := "# user note\nmodel = \"gpt-5.4\"\nprofile = \"work\"\n\n[profiles.work]\nmodel_provider = \"openrouter\"\n"
	if state.ActiveProfileID != "work" || text(t, a.ConfigPath) != want {
		t.Fatalf("config = %q", text(t, a.ConfigPath))
	}
	state = must[CodexState](t)(a.SetActiveProfile(s, CodexDefaultProfileID))
	if state.ActiveProfileID != CodexDefaultProfileID {
		t.Fatalf("active = %q", state.ActiveProfileID)
	}
	wantNoTOML(t, a.ConfigPath, "profile")
}

func TestCodexSelectOpenAIWithoutKey(t *testing.T) {
	a, s, _ := codexAt(t, "model_provider = \"openrouter\"\n\n[profiles.work]\nmodel_provider = \"openrouter\"\n"+routerTable)
	state := must[CodexState](t)(a.SetProfileProvider(s, "work", "openai"))
	if got := profileByID(t, state, "work").SelectedProviderID; got != "openai" {
		t.Fatalf("selected = %q", got)
	}
	wantTOML(t, a.ConfigPath, "openai", "profiles", "work", "model_provider")
	state = must[CodexState](t)(a.SetProfileProvider(s, CodexDefaultProfileID, "openai"))
	if got := profileByID(t, state, "default").SelectedProviderID; got != "openai" {
		t.Fatalf("selected = %q", got)
	}
	wantNoTOML(t, a.ConfigPath, "model_provider")
}

func TestCodexSetActiveProviderTargetsActiveProfile(t *testing.T) {
	a, s, _ := codexAt(t, "profile = \"work\"\nmodel_provider = \"openai\"\n\n[profiles.work]\nmodel_provider = \"openai\"\n"+routerTable)
	state := must[CodexState](t)(a.SetActiveProvider(s, "openrouter"))
	if state.ActiveProfileID != "work" || profileByID(t, state, "work").SelectedProviderID != "openrouter" {
		t.Fatalf("state = %+v", state)
	}
	wantTOML(t, a.ConfigPath, "openrouter", "profiles", "work", "model_provider")
	wantTOML(t, a.ConfigPath, "openai", "model_provider")
}

func TestCodexSelectingBindingUsesItsFirstModel(t *testing.T) {
	for profile, config := range map[string]string{
		"work":    "profile = \"work\"\n\n[profiles.work]\nmodel = \"gpt-5\"\nmodel_provider = \"openai\"\n",
		"default": "model = \"gpt-5\"\nmodel_provider = \"openai\"\n",
	} {
		a, s, _ := codexAt(t, config)
		must[AgentBinding](t)(a.AddInventoryProvider(s, inventoryProvider(t, s), "sk-test"))
		state := must[CodexState](t)(a.SetProfileProvider(s, profile, "openrouter"))
		got := profileByID(t, state, profile)
		if got.SelectedProviderID != "openrouter" || *got.Model != "openai/gpt-5.4" {
			t.Fatalf("%s = %+v", profile, got)
		}
		keys := []string{}
		if profile == "work" {
			keys = []string{"profiles", "work"}
			wantNoTOML(t, a.ConfigPath, "model")
		}
		wantTOML(t, a.ConfigPath, "openrouter", append(keys, "model_provider")...)
		wantTOML(t, a.ConfigPath, "openai/gpt-5.4", append(keys, "model")...)
	}
}

func TestCodexSwitchingToOpenAIClearsModel(t *testing.T) {
	a, s, _ := codexAt(t, "model = \"openai/gpt-5.4\"\nmodel_provider = \"openrouter\"\n"+routerTable)
	state := must[CodexState](t)(a.SetProfileProvider(s, CodexDefaultProfileID, "openai"))
	if d := profileByID(t, state, "default"); d.SelectedProviderID != "openai" || d.Model != nil {
		t.Fatalf("default = %+v", d)
	}
	wantNoTOML(t, a.ConfigPath, "model_provider")
	wantNoTOML(t, a.ConfigPath, "model")
}

func TestCodexActiveInventoryKeyIsInline(t *testing.T) {
	a, s, _ := codexAt(t, `model_provider = "openai"`)
	must[AgentBinding](t)(a.AddInventoryProvider(s, inventoryProvider(t, s), "sk-test"))
	must[CodexState](t)(a.SetActiveProvider(s, "openrouter"))
	wantTOML(t, a.ConfigPath, "sk-test", "model_providers", "openrouter", "experimental_bearer_token")
	wantNoTOML(t, a.ConfigPath, "model_providers", "openrouter", "env_key")
}

func TestCodexClearActiveProvider(t *testing.T) {
	a, s, _ := codexAt(t, "model_provider = \"openrouter\"\n"+routerTable)
	state := must[CodexState](t)(a.ClearActiveProvider(s))
	if got := profileByID(t, state, "default").SelectedProviderID; got != "openai" {
		t.Fatalf("selected = %q", got)
	}
	wantNoTOML(t, a.ConfigPath, "model_provider")
}

func TestCodexAddProvider(t *testing.T) {
	a, _, _ := codexAt(t, "")
	b := must[AgentBinding](t)(a.AddProvider("openrouter", responsesProvider(), "sk-test"))
	if b.Name != "OpenRouter" || *b.Format != OpenAIResponses {
		t.Fatalf("binding = %+v", b)
	}
	for key, want := range map[string]string{"name": "OpenRouter", "base_url": "https://openrouter.ai/api/v1",
		"wire_api": "responses", "experimental_bearer_token": "sk-test"} {
		wantTOML(t, a.ConfigPath, want, "model_providers", "openrouter", key)
	}
}

func TestCodexAddProviderAppendsV1(t *testing.T) {
	a, _, _ := codexAt(t, "")
	p := responsesProvider()
	p.APIBaseURL = "https://api.example.com"
	b := must[AgentBinding](t)(a.AddProvider("openrouter", p, "sk-test"))
	if *b.APIBaseURL != "https://api.example.com/v1" {
		t.Fatalf("url = %q", *b.APIBaseURL)
	}
	wantTOML(t, a.ConfigPath, "https://api.example.com/v1", "model_providers", "openrouter", "base_url")
}

func TestCodexRejectsChatCompletions(t *testing.T) {
	a, _, _ := codexAt(t, "")
	p := responsesProvider()
	p.Format = OpenAICompletions
	_, err := a.AddProvider("openrouter", p, "sk-test")
	want := "unsupported inference provider format: Codex only supports openai_responses providers, got openai_completions"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

func TestCodexAddInventoryProviderUsesPublicID(t *testing.T) {
	a, s, _ := codexAt(t, "")
	p := inventoryProvider(t, s)
	b := must[AgentBinding](t)(a.AddInventoryProvider(s, p, "sk-test"))
	row := must[Binding](t)(s.Binding("codex", "openrouter"))
	if b.ID != "openrouter" || row.ProviderID != p.ID {
		t.Fatalf("binding = %+v row = %+v", b, row)
	}
	providers := must[CodexState](t)(a.ProfileState(s)).Providers
	got := providerByID(t, providers, "openrouter")
	if len(providers) != 2 || got.Source != SourceCustom || got.Credential.Type != InlineCredential || got.Models[0].ID != "openai/gpt-5.4" {
		t.Fatalf("providers = %+v", providers)
	}
}

func refused(t *testing.T, a Codex, before, message string, err error) {
	t.Helper()
	want := "invalid codex provider config at " + a.ConfigPath + ": " + message
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
	if got := text(t, a.ConfigPath); got != before {
		t.Fatalf("config changed to %q", got)
	}
}

func TestCodexRefusesUnmanagedProviders(t *testing.T) {
	config := "# user note\nmodel = \"gpt-5.4\"\nmodel_provider = \"openrouter\"\n\n[model_providers.openrouter]\n# provider note\n" +
		"name = \"OpenRouter\"\nexperimental_bearer_token = \"sk-old\"\n"
	a, s, dir := codexAt(t, config)
	put(t, filepath.Join(dir, "auth.json"), `{ "OPENAI_API_KEY": "sk-old" }`)
	_, err := a.UpdateProvider(s, "openrouter", ptr("OpenRouter Team"), ptr("sk-new"))
	refused(t, a, config, "codex provider 'openrouter' is defined in config.toml and cannot be updated via aghub", err)
	_, err = a.RemoveProvider(s, "openrouter")
	refused(t, a, config, "Provider 'openrouter' is defined in config.toml, cannot delete via aghub", err)
	if got := text(t, filepath.Join(dir, "auth.json")); !strings.Contains(got, "sk-old") {
		t.Fatalf("auth = %q", got)
	}
}

func TestCodexSaveDropsExternalProviders(t *testing.T) {
	a, _, _ := codexAt(t, "model = \"gpt-5.4\"\nmodel_provider = \"newapi\"\n\n[model_providers.newapi]\nname = \"NewAPI\"\nrequires_openai_auth = true\n")
	noError(t, a.SaveProviders(must[AgentState](t)(a.LoadProviders())))
	wantNoTOML(t, a.ConfigPath, "model_providers", "newapi", "name")
	wantTOML(t, a.ConfigPath, "gpt-5.4", "model")
	wantTOML(t, a.ConfigPath, "newapi", "model_provider")
}

func TestCodexSaveClearsOpenAISelection(t *testing.T) {
	a, _, _ := codexAt(t, "model = \"gpt-5.4\"\nmodel_provider = \"openrouter\"\n"+routerTable+"experimental_bearer_token = \"sk-test\"\n")
	state := must[AgentState](t)(a.LoadProviders())
	state.DefaultModel = Model("gpt-5.4")
	noError(t, a.SaveProviders(state))
	wantNoTOML(t, a.ConfigPath, "model_provider")
	wantTOML(t, a.ConfigPath, "gpt-5.4", "model")
}

func TestCodexAPIKey(t *testing.T) {
	a, s, dir := codexAt(t, routerTable+"experimental_bearer_token = \"sk-inline\"\n\n[model_providers.newapi]\nrequires_openai_auth = true\n")
	put(t, filepath.Join(dir, "auth.json"), `{ "OPENAI_API_KEY": "sk-auth" }`)
	for id, want := range map[string]string{"openrouter": "sk-inline", "newapi": "sk-auth", "openai": ""} {
		key, found, err := a.APIKey(s, id)
		if err != nil || key != want || found != (want != "") {
			t.Errorf("%s: %q %v %v", id, key, found, err)
		}
	}
}

func bound(t *testing.T, config string) (Codex, Store) {
	a, s, _ := codexAt(t, config)
	p := inventoryProvider(t, s)
	must[Binding](t)(s.UpsertBinding(Binding{"openrouter", "codex", p.ID, ptr("openai/gpt-5.4")}))
	return a, s
}

func TestCodexRemoveClearsSelections(t *testing.T) {
	a, s := bound(t, "model = \"openai/gpt-5.4\"\nmodel_provider = \"openrouter\"\n\n[profiles.work]\nmodel = \"openrouter/gpt-5.4\"\n"+
		"model_provider = \"openrouter\"\n\n[profiles.review]\nmodel = \"openrouter/gpt-5.4\"\nmodel_provider = \"openrouter\"\n"+routerTable)
	removed := must[AgentBinding](t)(a.RemoveProvider(s, "openrouter"))
	if removed.ID != "openrouter" {
		t.Fatalf("removed = %+v", removed)
	}
	for _, keys := range [][]string{nil, {"profiles", "work"}, {"profiles", "review"}} {
		wantNoTOML(t, a.ConfigPath, append(slices.Clone(keys), "model_provider")...)
		wantNoTOML(t, a.ConfigPath, append(slices.Clone(keys), "model")...)
	}
	wantNoTOML(t, a.ConfigPath, "model_providers", "openrouter", "name")
}
