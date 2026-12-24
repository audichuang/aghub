package stub

// The Claude Code plugins page, written from crates/api/src/dto/plugin.rs.
func init() {
	for pattern, name := range map[string]string{
		"GET plugins":                             "list",
		"GET plugins/detail":                      "detail",
		"GET plugins-market":                      "market",
		"GET plugins/marketplaces":                "marketplaces",
		"POST plugins/enable":                     "enabled",
		"POST plugins/disable":                    "disabled",
		"POST plugins/install":                    "install",
		"POST plugins/uninstall":                  "uninstall",
		"POST plugins/update":                     "update",
		"POST plugins/open-folder":                "nothing",
		"POST plugins/open-skill-in-editor":       "nothing",
		"POST plugins/marketplaces":               "marketplace-add",
		"DELETE plugins/marketplaces/{name}":      "marketplace-mutation",
		"POST plugins/marketplaces/{name}/update": "marketplace-mutation",
	} {
		serve(pattern, "plugins/"+name)
	}
	override("GET integrations/code-editors", "plugins/editors")
}
