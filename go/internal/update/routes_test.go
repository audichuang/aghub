package update

import (
	"errors"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/git"
)

// A guessed address must not be shown as a download, nor its 404 as a missing
// repository.
func TestEveryRouteFailedNamesOnlyKnownDownloads(t *testing.T) {
	blocked, missing := errors.New("fatal: blocked"), &git.ArchiveError{Msg: "HTTP 404: no such repository or ref"}
	for url, want := range map[string]string{
		"https://github.com/o/r":    "Download https://github.com/o/r/archive/HEAD.zip in a browser",
		"https://codeberg.org/o/r":  "Download https://codeberg.org/o/r/archive/HEAD.zip in a browser",
		"https://bitbucket.org/o/r": "aghub does not know where this host offers ZIP downloads",
	} {
		text := (&Repository{}).everyRouteFailed(git.SourceRef{URL: url}, nil, blocked, missing).Error()
		if !strings.Contains(text, want) || !strings.Contains(text, "source sync "+url+" --archive") {
			t.Errorf("%s: %s", url, text)
		}
		if strings.Contains(url, "bitbucket") && (strings.Contains(text, "archive/HEAD.zip") || strings.Contains(text, "no such repository")) {
			t.Errorf("a guess shown as fact: %s", text)
		}
	}
}
