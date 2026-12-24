package stub

// What the installed skills page's dialogs read and write, from the DTOs in
// crates/api.

func init() {
	serve("GET skills/{name}/holders", "skills/holders")
	serve("DELETE skills/by-name", "skills/delete-by-name")
	serve("DELETE skills/by-path", "skills/delete-by-path")
	serve("POST skills/reconcile", "skills/batch")
	serve("POST skills/transfer", "skills/batch")
}
