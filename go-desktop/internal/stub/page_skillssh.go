package stub

// The locks and the agents are the built-in recordings.
func init() {
	serve("GET skills-market/search", "skillssh/search")
	serve("POST skills/install", "skillssh/install")
}
