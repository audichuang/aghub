package stub

// The routes of the settings page, written from crates/api: routes/agents.rs,
// routes/credentials.rs and routes/integrations.rs. The answers to the writes
// do not change what a later read returns.
func init() {
	for route, fixture := range map[string]string{
		"GET agents":                    "settings/agents",
		"GET agents/availability":       "settings/availability",
		"GET agents/disabled":           "settings/disabled",
		"PUT agents/disabled":           "settings/disabled",
		"GET credentials":               "settings/credentials",
		"POST credentials":              "settings/credential-created",
		"DELETE credentials/{id}":       "settings/credential-created",
		"GET integrations/code-editors": "settings/code-editors",
	} {
		serve(route, fixture)
	}
}
