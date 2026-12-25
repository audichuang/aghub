package stub

// The writes answer as ones that worked; a test or a screenshot that needs
// another answer puts SubagentsNet in front.

func init() {
	serveProject("GET agents/all/mcps", "project/mcps")
	serveProject("GET agents/all/skills", "project/skills")
	serveProject("GET agents/all/sub-agents", "project/sub-agents")
	serveProject("GET skills/coverage", "project/coverage")
	serve("GET skills/lock/project", "project/lock")
	serveProject("GET skills/sources", "project/sources")
	serveProject("GET skills/{name}/holders", "project/holders")
	serveProject("DELETE skills/by-name", "project/removed")
	serveProject("POST skills/repair", "project/repair")
	serveProject("POST agents/{agent}/mcps", "project/mcp")
	serve("DELETE agents/{agent}/mcps/{name}", "project/ok")
	serve("PUT agents/{agent}/mcps/{name}", "project/mcp")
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
