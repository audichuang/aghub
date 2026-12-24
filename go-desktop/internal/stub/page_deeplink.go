package stub

func init() {
	serve("POST skills/install", "deeplink/install")
	serve("POST agents/{agent}/mcps", "deeplink/mcp-created")
}
