package stub

// The writes answer as ones that worked; a test or a screenshot that needs
// another answer puts SubagentsNet in front.

func init() {
	serve("GET skills/lock/project", "project/lock")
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
