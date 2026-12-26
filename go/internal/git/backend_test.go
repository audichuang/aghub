package git

import (
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const skillBody = "---\nname: music\ndescription: a sub-folder skill fixture\n---\n# body\n"

func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p
}

// buildOrigin is a repo with a sub-folder skill (executable, and with linked an
// in-folder symlink) plus an unrelated file. Mode bits and the link go straight
// into the index, so no filesystem has to express them.
func buildOrigin(t *testing.T, linked bool) string {
	t.Helper()
	origin := filepath.Join(t.TempDir(), "origin")
	writeT(t, origin+"/skills/music/SKILL.md", skillBody)
	writeT(t, origin+"/skills/music/scripts/run.sh", "#!/bin/sh\necho hi\n")
	writeT(t, origin+"/UNRELATED.txt", "noise\n")
	gitT(t, origin, "init", "-q", "-b", "main")
	gitT(t, origin, "add", "-A")
	gitT(t, origin, "update-index", "--chmod=+x", "skills/music/scripts/run.sh")
	if linked {
		writeT(t, origin+"/.git/link-target", "SKILL.md")
		oid := gitShell(t, origin, ".git/link-target", "hash-object", "-w", "--stdin")
		gitT(t, origin, "update-index", "--add", "--cacheinfo", "120000,"+oid+",skills/music/link.md")
	}
	gitT(t, origin, "commit", "-q", "-m", "init")
	// The working tree then matches the commit: link and mode included.
	gitT(t, origin, "reset", "-q", "--hard")
	return origin
}

// snapshot lists every entry under root except .git: kind and payload.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	set := map[string]string{}
	check(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := must(filepath.Rel(root, p))
		switch {
		case d.Name() == ".git":
			return fs.SkipDir
		case d.Type()&fs.ModeSymlink != 0:
			set[rel] = "symlink:" + must(os.Readlink(p))
		case !d.IsDir():
			exec := must(os.Stat(p)).Mode()&0o111 != 0
			set[rel] = "file:exec=" + strconv.FormatBool(exec) + ":" + hex.EncodeToString(must(os.ReadFile(p)))
		}
		return nil
	}))
	return set
}

func checkoutOf(t *testing.T, origin string) string {
	t.Helper()
	ground := filepath.Join(t.TempDir(), "ground")
	gitT(t, origin, "clone", "-q", origin, ground)
	return ground
}

func sameTree(t *testing.T, got, want string) {
	t.Helper()
	g, w := snapshot(t, got), snapshot(t, want)
	if len(w) == 0 || len(g) != len(w) {
		t.Fatalf("%v != %v", g, w)
	}
	for k, v := range w {
		if g[k] != v {
			t.Errorf("%s: %s != %s", k, g[k], v)
		}
	}
}

func resolveT(t *testing.T, origin string) (*GitShallow, RepoSnapshot) {
	t.Helper()
	g := NewGitShallow(0)
	t.Cleanup(func() { g.Close() })
	snap, err := g.Resolve(SourceRef{URL: fileURL(origin), Ref: new("main")}, nil)
	check(t, err)
	return g, snap
}

func TestShallowResolveAndTree(t *testing.T) {
	origin := buildOrigin(t, true)
	g, snap := resolveT(t, origin)
	if snap.CommitOID != gitT(t, origin, "rev-parse", "HEAD") || snap.TreeOID != gitT(t, origin, "rev-parse", "HEAD^{tree}") {
		t.Fatal(snap)
	}

	// Before the first walk an unresolved commit cannot be served.
	probe := RepoSnapshot{CommitOID: strings.Repeat("0", 40), TreeOID: snap.TreeOID}
	if _, err := g.ReadTree(probe); err == nil {
		t.Fatal("nothing walked yet")
	}
	tree := must(g.ReadTree(snap))
	cached := must(g.ReadTree(probe))
	if !slices.Equal(tree.Entries, cached.Entries) {
		t.Fatal("cache must reproduce the walk")
	}

	var paths []string
	for _, e := range tree.Entries {
		paths = append(paths, e.Path)
		blobs := must(g.ReadBlobs(snap, []string{e.OID}))
		switch e.Mode {
		case Symlink:
			if e.Size != nil || string(blobs[0].Bytes) != "SKILL.md" {
				t.Error(e.Path)
			}
		default:
			if e.Size == nil || *e.Size != uint64(len(blobs[0].Bytes)) {
				t.Error("size", e.Path)
			}
		}
		want := map[string]StagedEntryMode{"skills/music/link.md": Symlink, "skills/music/scripts/run.sh": Executable}[e.Path]
		if e.Mode != want {
			t.Error("mode", e.Path, e.Mode)
		}
	}
	// git's own walk order.
	if !slices.Equal(paths, []string{"UNRELATED.txt", "skills/music/SKILL.md", "skills/music/link.md", "skills/music/scripts/run.sh"}) {
		t.Error(paths)
	}
}

func TestShallowMaterializeMatchesClone(t *testing.T) {
	if !canLink {
		g, snap := resolveT(t, buildOrigin(t, true))
		err := g.Materialize(snap, []string{"skills/music"}, filepath.Join(t.TempDir(), "refused"))
		if err == nil || err.Error() != "Git clone failed: Staging materialize failed: "+linkRefused+"skills/music/link.md" {
			t.Error(err)
		}
	}
	origin := buildOrigin(t, canLink)
	ground := checkoutOf(t, origin)
	g, snap := resolveT(t, origin)
	dest := filepath.Join(t.TempDir(), "staged")
	check(t, g.Materialize(snap, []string{"skills/music"}, dest))
	sameTree(t, dest+"/skills/music", ground+"/skills/music")
	if _, err := os.Stat(dest + "/UNRELATED.txt"); err == nil {
		t.Error("only the selected folder is written")
	}

	// The materializer fed straight from the tip tree, whole repo.
	whole := filepath.Join(t.TempDir(), "whole")
	check(t, g.Materialize(snap, []string{""}, whole))
	sameTree(t, whole, ground)
}

func TestFetchIsShallow(t *testing.T) {
	origin := t.TempDir()
	gitT(t, origin, "init", "-q", "-b", "main")
	for _, v := range []string{"one\n", "two\n"} {
		writeT(t, origin+"/a.txt", v)
		gitT(t, origin, "add", "-A")
		gitT(t, origin, "commit", "-q", "-m", v)
	}
	gitT(t, origin, "tag", "-a", "v1", "-m", "v1")
	tip, parent := gitT(t, origin, "rev-parse", "HEAD"), gitT(t, origin, "rev-parse", "HEAD~1")
	for _, ref := range []*string{new("main"), new("v1"), new("refs/heads/main"), nil} {
		dir, oid, err := FetchRefToTemp(fileURL(origin), ref, nil, 0)
		check(t, err)
		defer os.RemoveAll(dir)
		if oid != tip {
			t.Error(ref, oid)
		}
		gitT(t, dir, "cat-file", "-e", tip)
		if _, err := run(plumbing(t.Context(), remote{}, "--git-dir="+dir, "cat-file", "-e", parent), nil); err == nil {
			t.Error("parent must be unreachable under depth 1")
		}
	}
}

func TestShallowUnfetchable(t *testing.T) {
	g := NewGitShallow(0)
	_, err := g.Resolve(SourceRef{URL: "ext::sh -c true"}, nil)
	if err == nil {
		t.Fatal("remote helpers must be refused")
	}
}
