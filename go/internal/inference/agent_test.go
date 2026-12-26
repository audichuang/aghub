package inference

import "testing"

func agentProvider() Provider {
	p := responsesProvider()
	p.Models = []string{"openai/gpt-5.4", "anthropic/claude-sonnet-4-5"}
	return p
}

func TestCapabilities(t *testing.T) {
	closed := ClosedSingleCapabilities(ModelOnlyDefaults, EnvVarSupport)
	openCode := RegistryCapabilities(QualifiedModelDefaults, EnvVarInlineOrAgentStoreSupport, OverridableBuiltIns)
	codex := RegistryCapabilities(ProviderAndModelDefaults, EnvVarInlineOrAgentStoreSupport, ImmutableBuiltIns)
	for _, c := range []struct {
		caps Capabilities
		flag Capability
		want bool
	}{
		{closed, CapDefaultModel, true}, {closed, CapCustomProviders, false}, {closed, CapMultipleProviders, false},
		{openCode, CapCustomProviders, true}, {openCode, CapMultipleProviders, true}, {openCode, CapProviderQualifiedModel, true},
		{openCode, CapInlineAPIKeyCredentials, true}, {openCode, CapDefaultProvider, false},
		{codex, CapDefaultProvider, true}, {codex, CapCustomProviders, true}, {codex, CapOverrideBuiltInProviders, false},
	} {
		if got := c.caps.Supports(c.flag); got != c.want {
			t.Errorf("%s: %v, want %v", c.flag, got, c.want)
		}
	}
}

func TestBindingFromInventory(t *testing.T) {
	b := must[AgentBinding](t)(BindingFromInventory("openrouter", agentProvider(), Credential{Type: EnvVarCredential, Name: "OPENROUTER_API_KEY"}, SourceCustom))
	if b.ID != "openrouter" || b.Name != "OpenRouter" || *b.SourceProviderID != "inventory-id" || len(b.Models) != 2 {
		t.Fatalf("binding = %+v", b)
	}
	if _, err := BindingFromInventory(" ", agentProvider(), Credential{Type: NoCredential}, SourceCustom); err != errEmptyAgentProviderID {
		t.Fatalf("err = %v", err)
	}
}

func TestStateValidation(t *testing.T) {
	closed := ClosedSingleCapabilities(ModelOnlyDefaults, EnvVarSupport)
	codex := RegistryCapabilities(ProviderAndModelDefaults, EnvVarSupport, ImmutableBuiltIns)
	openCode := RegistryCapabilities(QualifiedModelDefaults, EnvVarInlineOrAgentStoreSupport, OverridableBuiltIns)
	inline := must[AgentBinding](t)(BindingFromInventory("primary", agentProvider(), Credential{Type: InlineCredential}, SourceCustom))
	slot := must[AgentBinding](t)(BindingFromInventory("primary", agentProvider(), Credential{Type: EnvVarCredential, Name: "ANTHROPIC_API_KEY"}, SourceClosedSlot))
	second := slot
	second.ID = "secondary"
	for _, c := range []struct {
		agent string
		caps  Capabilities
		state AgentState
		want  string
	}{
		{"codex", codex, AgentState{SmallModel: Model("gpt-5.4-mini")}, "codex does not support small model"},
		{"claude", closed, AgentState{Providers: []AgentBinding{inline}}, "claude does not support custom providers"},
		{"opencode", openCode, AgentState{DefaultModel: &ModelSelection{ProviderID: ptr("anthropic"), ModelID: "claude-sonnet-4-5", QualifiedModelID: ptr("anthropic/claude-sonnet-4-5")}}, ""},
		{"claude", closed, AgentState{Providers: []AgentBinding{slot, second}}, "claude does not support multiple providers"},
	} {
		got := ""
		if err := c.state.Validate(c.agent, c.caps); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.agent, got, c.want)
		}
	}
}
