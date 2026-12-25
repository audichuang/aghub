package update

import (
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
)

// From reports that e is fetched from the source a git.Blocked names.
func (e Entry) From(source string) bool {
	r, err := git.ResolveRemoteSource(e.Source.Source)
	return err == nil && strings.EqualFold(git.RedactURLUserinfo(strings.TrimSuffix(r.CloneURL, ".git")), source)
}
