package stub

// The coverage page: more agents than the built-in recording, one of them with
// no MCP support, and names long and not ASCII.
func init() {
	serve("GET agents", "coverage/agents")
	serve("GET agents/availability", "coverage/availability")
	serve("GET agents/all/skills", "coverage/skills")
	serve("GET agents/all/mcps", "coverage/mcps")
	serve("POST skills/reconcile", "coverage/reconcile")
	serve("POST mcps/reconcile", "coverage/reconcile")
}
