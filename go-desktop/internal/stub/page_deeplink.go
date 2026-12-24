package stub

func init() {
	override("POST skills/install", "deeplink/install")
	serve("POST agents/{agent}/mcps", "deeplink/mcp-created")
}
