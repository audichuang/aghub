package git

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Port of read_tree_sizes_are_correct_for_packed_delta_blobs: a delta's header
// size must still be the resolved length, at every depth of a chain.
func TestTreeSizesOfPackedDeltas(t *testing.T) {
	origin := filepath.Join(t.TempDir(), "origin")
	block := func(format string, v int) string {
		var b strings.Builder
		for i := range 1000 {
			fmt.Fprintf(&b, format, v, i)
		}
		return b.String()
	}
	blocks := make([]string, 8)
	for i := range blocks {
		blocks[i] = block("block %d line %d lorem ipsum dolor sit\n", i)
	}
	// vN differs from v(N-1) by one block, so pack-objects builds a chain.
	for v := range 8 {
		if v > 0 {
			blocks[v-1] = block("MUTATED %d line %d lorem ipsum dolor si\n", v)
		}
		writeT(t, fmt.Sprintf("%s/skills/big/v%d.txt", origin, v), strings.Join(blocks, ""))
	}
	gitT(t, origin, "init", "-q", "-b", "main")
	gitT(t, origin, "add", "-A")
	gitT(t, origin, "commit", "-q", "-m", "init")

	g, snap := resolveT(t, origin)
	repo := must(g.cached(snap))
	idx := must(filepath.Glob(filepath.Join(repo.gitDir, "objects", "pack", "*.idx")))
	if len(idx) != 1 {
		t.Fatal("a fetch must produce a pack", idx)
	}
	// Guard the fixture: without a delta chain this proves nothing.
	var depths []int
	for _, line := range strings.Split(gitT(t, repo.gitDir, "verify-pack", "-v", idx[0]), "\n") {
		if f := strings.Fields(line); len(f) == 7 && f[1] == "blob" {
			depths = append(depths, must(strconv.Atoi(f[5])))
		}
	}
	if len(depths) < 4 || slices.Max(depths) < 2 {
		t.Fatal("no packed blob delta chain", depths)
	}

	tree := must(g.ReadTree(snap))
	if len(tree.Entries) != 8 {
		t.Fatal(tree.Entries)
	}
	for _, e := range tree.Entries {
		blobs := must(g.ReadBlobs(snap, []string{e.OID}))
		if e.Size == nil || *e.Size != uint64(len(blobs[0].Bytes)) {
			t.Error(e.Path, "declared size differs from the content")
		}
	}
}

// The prefixes reach users, so they match the Rust backend's.
func TestMissingObjectErrors(t *testing.T) {
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	gone := strings.Repeat("1", 40)
	gitDir := filepath.Join(dir, ".git")
	mktree := func(line string) string {
		writeT(t, dir+"/in", line)
		return gitShell(t, dir, "in", "mktree", "--missing")
	}
	for line, want := range map[string]string{
		"040000 tree " + gone + "\tsub\n": "Git clone failed: Looking up sub-tree for 'sub' failed: ",
		"100644 blob " + gone + "\tf\n":   "Git clone failed: Reading blob header for 'f' failed: ",
	} {
		if _, err := walkTree(gitDir, mktree(line)); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Error(want, err)
		}
	}
	if _, err := walkTree(gitDir, gone); err == nil || !strings.HasPrefix(err.Error(), "Git clone failed: Looking up root tree failed: ") {
		t.Error(err)
	}

	g := NewGitShallow(0)
	g.repos["c"] = &shallowRepo{gitDir: gitDir}
	for oid, want := range map[string]string{
		gone: "Git clone failed: Looking up blob " + gone + " failed: ",
		"zz": "Git clone failed: Invalid blob oid 'zz': ",
	} {
		if _, err := g.ReadBlobs(RepoSnapshot{CommitOID: "c"}, []string{oid}); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Error(want, err)
		}
	}
}

// gix listed an empty repository's unborn branch; ls-remote alone does not.
func TestEmptyRemoteStillNamesItsBranch(t *testing.T) {
	bare := filepath.Join(t.TempDir(), "empty.git")
	gitT(t, t.TempDir(), "init", "-q", "--bare", "-b", "trunk", bare)
	refs := must(advertisedRefs(context.Background(), remote{url: fileURL(bare)}))
	if got := branchesFromRemoteRefs(refs); !slices.Equal(got, []string{"trunk"}) {
		t.Error(got, refs)
	}
	if oid, ok := SelectRefOID(refs, nil); ok {
		t.Error("an unborn HEAD has no tip", oid)
	}
	if got := DefaultBranchFromRefs(refs); got != "" {
		t.Error("an unborn HEAD records no ref", got)
	}
}
