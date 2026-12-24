package stub

func init() {
	// The built-in recordings leave out OpenCode, which has a panel here.
	override("GET agents", "inference/agents")
	override("GET agents/availability", "inference/availability")

	serve("GET inference/providers", "inference/providers")
	serve("GET inference/presets", "inference/presets")
	serve("GET inference/providers/{name}/password", "inference/password")
	serve("POST inference/providers", "inference/provider")
	serve("PUT inference/providers/{name}", "inference/provider")
	serve("DELETE inference/providers/{name}", "inference/done")

	serve("GET inference/agents/opencode/providers", "inference/opencode")
	serve("GET inference/agents/codex/state", "inference/codex-state")
	serve("GET inference/agents/claude/state", "inference/claude-state")
	serve("POST inference/agents/{agent}/providers", "inference/agent-provider")
	serve("PUT inference/agents/opencode/providers/{id}", "inference/agent-provider")
	serve("PUT inference/agents/claude/providers/{id}", "inference/claude-state")
	serve("PUT inference/agents/codex/profiles/{profile}/provider", "inference/codex-state")
	serve("POST inference/agents/{agent}/providers/{id}/sync", "inference/agent-provider")
	serve("DELETE inference/agents/{agent}/providers/{id}", "inference/done")
	serve("DELETE inference/agents/{agent}/state", "inference/done")
}
