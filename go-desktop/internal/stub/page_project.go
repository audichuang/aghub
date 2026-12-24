package stub

// The writes answer as ones that worked; a test or a screenshot that needs
// another answer puts SubagentsNet in front.

func init() {
	override("GET agents/all/mcps", "project/mcps")
	override("GET agents/all/skills", "project/skills")
	override("GET agents/all/sub-agents", "project/sub-agents")
	override("GET skills/lock/project", "project/lock")
	override("GET skills/{name}/holders", "project/holders")
	override("POST skills/repair", "project/repair")
	serve("DELETE agents/{agent}/mcps/{name}", "project/ok")
	serve("PUT agents/{agent}/mcps/{name}", "project/mcp")
	override("POST agents/{agent}/mcps", "project/mcp")
	override("DELETE skills/by-name", "project/removed")
	override("POST mcps/batch", "project/batch")
	override("POST mcps/reconcile", "project/operation")
	serve("POST mcps/transfer", "project/operation")
}

// ProjectSharedFixture is the recording fixtures/<name>.json, which every page
// gets.
func ProjectSharedFixture(name string) string {
	b, err := fixtures.ReadFile("fixtures/" + name + ".json")
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}

// ProjectFixture is the recording fixtures/project/<name>.json.
func ProjectFixture(name string) string {
	b, err := fixtures.ReadFile("fixtures/project/" + name + ".json")
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}
