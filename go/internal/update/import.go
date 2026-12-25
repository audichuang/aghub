package update

import (
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
)

// FromArchive serves every fetch from one ZIP the user downloaded. Nothing goes
// over the network, not even a credential helper is asked. strict is for a caller
// that cannot warn, see git.NewStrictFileArchive.
func (d Deps) FromArchive(file string, strict bool) Deps {
	open := git.NewFileArchive
	if strict {
		open = git.NewStrictFileArchive
	}
	d.imported = true
	d.Token = func(string) string { return "" }
	d.Unavailable = nil
	d.NewRepository = func() *Repository { return &Repository{Git: open(file), Log: d.Log} }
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
