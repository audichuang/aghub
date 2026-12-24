package stub

func init() {
	for pattern, name := range map[string]string{
		"GET agents":                           "agents",
		"GET agents/availability":              "availability",
		"GET agents/all/skills":                "skills",
		"GET skills/coverage":                  "coverage",
		"GET skills/git/credential-status":     "credential-status",
		"GET credentials":                      "credentials",
		"GET credentials/source-bindings":      "bindings",
		"GET skills/sources/diff":              "diff",
		"POST credentials":                     "credential",
		"PUT credentials/source-bindings":      "binding",
		"POST agents/{agent}/skills":           "created",
		"POST agents/{agent}/skills/import":    "created",
		"POST skills/git/scan":                 "scan",
		"POST skills/git/install":              "install",
		"POST skills/git/sync":                 "sync",
		"POST skills/prune-lock":               "prune",
		"POST skills/apply-update":             "apply",
		"POST skills/accept-rename":            "rename",
		"POST skills/apply-updates":            "apply-updates",
		"DELETE agents/{agent}/skills/{skill}": "delete",
	} {
		serve(pattern, "skillimport/"+name)
	}
}
