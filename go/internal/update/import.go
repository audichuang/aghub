package update

import (
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
)

// FromArchive serves every fetch from one ZIP the user downloaded. Nothing goes
// over the network, not even a credential helper is asked.
func (d Deps) FromArchive(file string) Deps {
	d.Token = func(string) string { return "" }
	d.Unavailable = nil
	d.NewRepository = func() *Repository { return &Repository{Git: git.NewFileArchive(file), Log: d.Log} }
	return d
}

// CommitInstalled reports whether a skill of source in scope records commit.
func CommitInstalled(source, commit string, scope model.WriteScope) bool {
	for _, e := range lockEntries(scope) {
		if e.RefCommit != nil && *e.RefCommit == commit && sourceMatches(source, e.Source, &e.SourceURL, e.SourceType) {
			return true
		}
	}
	return false
}
