package stub

// What the installed skills page's dialogs read and write, from the DTOs in
// crates/api.

func init() {
	serve("GET skills/{name}/holders", "skills/holders", inProject("project/holders"))
	serve("DELETE skills/by-name", "skills/delete-by-name", inProject("project/removed"))
	serve("DELETE skills/by-path", "skills/delete-by-path")
	serve("POST skills/reconcile", "skills/batch")
	serve("POST skills/transfer", "skills/batch")
	serve("POST skills/apply-update", "skills/apply-update")
	serve("POST skills/apply-updates", "skills/apply-updates-partial", about{"acme/agent-skills", "skillimport/apply-updates"})
	serve("POST skills/git/scan", "skills/git-scan", about{"acme/agent-skills", "skillimport/scan"})
	serve("POST skills/git/install", "skills/git-install", about{`"session-1"`, "skillimport/install"})
	serve("POST skills/git/sync", "skills/git-sync")
	serve("POST credentials", "skills/credential-created")
	serve("POST agents/{agent}/skills/import", "skills/imported")
	serve("DELETE agents/{agent}/skills/{name}", "skills/delete-by-path")
}

// SkillsFixture is the recording fixtures/skills/<name>.json, for a test or a
// screenshot that answers a route with it.
func SkillsFixture(name string) string {
	b, err := fixtures.ReadFile("fixtures/skills/" + name + ".json")
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}
