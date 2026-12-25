package stub

// The locks and the agents are the built-in recordings.
func init() {
	serve("GET skills-market/search", "skillssh/search")
	// The page asks for "github/<owner>/<repo>", a link for "<owner>/<repo>".
	serve("POST skills/install", "skillssh/install", about{`"source":"anthropics/`, "deeplink/install"})
}
