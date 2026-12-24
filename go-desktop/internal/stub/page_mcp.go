package stub

// The writes are the partial successes a screenshot shows; the page's tests
// script their own.
func init() {
	serve("GET agents/all/mcps", "mcp/list")
	serve("POST mcps/batch", "mcp/batch-partial")
	serve("POST mcps/reconcile", "mcp/reconcile-partial")
}
