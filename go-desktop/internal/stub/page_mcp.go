package stub

func init() {
	serve("GET agents/all/mcps", "mcp/list", inProject("project/mcps"))
	serve("POST mcps/batch", "mcp/batch")
}

// MCPFixture is the recording fixtures/mcp/<name>.json.
func MCPFixture(name string) string {
	b, err := fixtures.ReadFile("fixtures/mcp/" + name + ".json")
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}
