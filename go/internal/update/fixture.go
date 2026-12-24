package update

import (
	"os"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/skill"
)

// fixtureSnapshot is the hook's commit: it follows the served content, so an
// edit to the folder is an upstream move.
func fixtureSnapshot(root string) git.RepoSnapshot {
	oid, err := skill.FolderHash(root)
	if err != nil {
		oid = "test-fetch-root"
	}
	return git.RepoSnapshot{CommitOID: oid, TreeOID: "test-fetch-tree"}
}

// fixtureFetch serves root itself, so the tree is borrowed: Remove leaves it.
func fixtureFetch(root, source string) (*Fetched, error) {
	fixtureLog("fetch")
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, networkError("AGHUB_TEST_SOURCE_FETCH_ROOT is not a directory (fetching '" +
			git.RedactSourceCredentials(source) + "')")
	}
	return &Fetched{Root: root, Snapshot: fixtureSnapshot(root), borrowed: true}, nil
}
