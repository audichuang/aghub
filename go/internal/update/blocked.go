package update

import (
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
)

// From reports that e is fetched from the source and ref a git.Blocked names.
func (e Entry) From(source, ref string) bool {
	r, err := git.ResolveRemoteSource(e.Source.Source)
	return err == nil && e.Source.Ref == ref && strings.EqualFold(git.RedactURLUserinfo(strings.TrimSuffix(r.CloneURL, ".git")), source)
}

// Follows reports whether the entry is fetched at ref, "" being the default
// branch.
func (c *Coordinates) Follows(ref string) bool { return strings.TrimPrefix(c.ref, "=") == ref }
