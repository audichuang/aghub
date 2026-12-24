package stub

// The routes of the settings page, written from crates/api: routes/agents.rs,
// routes/credentials.rs and routes/integrations.rs. The answers to the writes
// do not change what a later read returns.
func init() {
	override("GET agents", "settings/agents")
	override("GET agents/availability", "settings/availability")
	override("GET agents/disabled", "settings/disabled")
	serve("PUT agents/disabled", "settings/disabled")
	override("GET credentials", "settings/credentials")
	override("POST credentials", "settings/credential-created")
	serve("DELETE credentials/{id}", "settings/credential-created")
	override("GET integrations/code-editors", "settings/code-editors")
}
