package stub

// Writes answer as aghub-api does for one that worked; a test or a screenshot
// that needs another answer puts SubagentsNet in front.

func init() {
	serve("GET agents/all/sub-agents", "subagents/list", inProject("project/sub-agents"))
	serve("POST agents/{agent}/sub-agents", "subagents/created")
	serve("PUT agents/{agent}/sub-agents/{name}", "subagents/updated")
	serve("DELETE agents/{agent}/sub-agents/{name}", "subagents/deleted")
	serve("POST sub-agents/transfer", "subagents/transfer")
	serve("POST sub-agents/reconcile", "subagents/reconcile")
}

// SubagentsFixture is the recording fixtures/subagents/<name>.json.
func SubagentsFixture(name string) string {
	b, err := fixtures.ReadFile("fixtures/subagents/" + name + ".json")
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}
