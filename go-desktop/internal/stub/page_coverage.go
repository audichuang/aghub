package stub

// The coverage page: more agents than the built-in recording, one of them with
// no MCP support, and names long and not ASCII.
func init() {
	override("GET agents", "coverage/agents")
	override("GET agents/availability", "coverage/availability")
	override("GET agents/all/skills", "coverage/skills")
	override("GET agents/all/mcps", "coverage/mcps")
	override("POST skills/reconcile", "coverage/reconcile")
	override("POST mcps/reconcile", "coverage/reconcile")
}
