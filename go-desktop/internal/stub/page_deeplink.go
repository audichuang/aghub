package stub

func init() {
	serve("POST agents/{agent}/mcps", "deeplink/mcp-created", inProject("project/mcp"))
}
