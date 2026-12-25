package stub

// The routes of the settings page, written from crates/api: routes/agents.rs,
// routes/credentials.rs and routes/integrations.rs. The answers to the writes
// do not change what a later read returns.
func init() {
	serve("PUT agents/disabled", "settings/disabled")
	serve("DELETE credentials/{id}", "skills/credential-created")
}
