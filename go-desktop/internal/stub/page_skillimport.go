package stub

func init() {
	for pattern, name := range map[string]string{
		"GET skills/git/credential-status": "credential-status",
		"GET credentials/source-bindings":  "bindings",
		"GET skills/sources/diff":          "diff",
		"PUT credentials/source-bindings":  "binding",
		"POST agents/{agent}/skills":       "created",
		"POST skills/git/install":          "install",
		"POST skills/prune-lock":           "prune",
		"POST skills/accept-rename":        "rename",
	} {
		serve(pattern, "skillimport/"+name)
	}
	for pattern, name := range map[string]string{
		"GET agents":                           "agents",
		"GET agents/availability":              "availability",
		"GET agents/all/skills":                "skills",
		"GET skills/coverage":                  "coverage",
		"GET credentials":                      "credentials",
		"POST credentials":                     "credential",
		"POST agents/{agent}/skills/import":    "created",
		"POST skills/git/scan":                 "scan",
		"POST skills/git/sync":                 "sync",
		"POST skills/apply-update":             "apply",
		"POST skills/apply-updates":            "apply-updates",
		"DELETE agents/{agent}/skills/{skill}": "delete",
	} {
		override(pattern, "skillimport/"+name)
	}
}
