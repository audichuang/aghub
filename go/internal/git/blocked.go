package git

// Blocked is a fetch that no route got through: what each one said, and where a
// browser gets the ZIP instead (Go only).
type Blocked struct {
	Source string `json:"source"`
	// Ref is the branch, tag or commit wanted, "" for the default branch.
	Ref string `json:"ref,omitempty"`
	// Marketplace is the plugin marketplace the ZIP is for, "" when claude has
	// none yet or this is a skill source.
	Marketplace string         `json:"marketplace,omitempty"`
	Download    string         `json:"download,omitempty"` // "" for a host with no known ZIP address
	Routes      []BlockedRoute `json:"routes"`
}

// BlockedRoute is one way tried, named as doctor --network names them.
type BlockedRoute struct {
	Route  string `json:"route"` // github-api, git-https, zip-download
	Reason string `json:"reason"`
}

// MaxArchiveBytes bounds a repository ZIP, downloaded or handed to the server.
func MaxArchiveBytes() int64 { return maxArchiveBytes }
