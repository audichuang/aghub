package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every expectation here was printed by aghub-cli 2.44.3 (gix 0.90): "source
// diff --ref=<ref>" against a repository with these refs served by git daemon.
func TestFetchRefMatchesGix(t *testing.T) {
	origin := t.TempDir()
	gitT(t, origin, "init", "-q", "-b", "main")
	commit := func(msg string) string {
		gitT(t, origin, "commit", "-q", "--allow-empty", "-m", msg)
		return gitT(t, origin, "rev-parse", "HEAD")
	}
	ref := func(names ...string) {
		for _, name := range names {
			gitT(t, origin, "update-ref", name, "HEAD")
		}
	}
	tagged := commit("tagged")
	ref("refs/tags/v1", "refs/tags/only-tag", "refs/pull/1/head")
	gitT(t, origin, "tag", "-a", "ann", "-m", "ann")
	tree := gitT(t, origin, "rev-parse", "HEAD^{tree}")
	gitT(t, origin, "tag", "treetag", tree)
	branched := commit("branched")
	ref("refs/heads/v1", "refs/foo", "refs/remotes/foo", "refs/remotes/bar/HEAD")
	tip := commit("tip")
	ref("refs/tags/heads/v1", "refs/heads/"+strings.Repeat("1", 40))

	none := func(name string) string {
		return "The remote didn't have any ref that matched '" + name + "'"
	}
	for name, want := range map[string]string{
		"refs/tags/v1": tagged, "v1": branched, "refs/heads/v1": branched, "tags/v1": tagged,
		"heads/main": tip, "heads/v1": tip, "HEAD": tip, "+main": tip,
		"only-tag": tagged, "tags/only-tag": tagged, "ann": tagged,
		"pull/1/head": tagged, "refs/pull/1/head": tagged,
		"remotes/foo": branched, "bar": branched,
		"foo":  "The remote has 2 refs for 'foo', try to use a specific name: refs/foo, refs/remotes/foo, input=\"foo\"",
		"nope": none("nope"), "refs/heads/nope": none("refs/heads/nope"), "tags/nope": none("tags/nope"), "-x": none("-x"),
		"treetag": "Last encountered object " + tree[:7] + " was tree while trying to peel to commit",
		// The Rust binary panics on this one.
		strings.Repeat("1", 40): none(strings.Repeat("1", 40)),
	} {
		dir, got, err := FetchRefToTemp(fileURL(origin), &name, nil, 0)
		if err != nil {
			got = strings.TrimPrefix(err.Error(), "Git clone failed: Fetch failed: ")
		}
		if got != want || (dir == "") != (err != nil) {
			t.Errorf("fetch %q = %q, want %q", name, got, want)
		}
		os.RemoveAll(dir)

		// A full clone resolves the same way, except that it does see a branch
		// named like an object id.
		if isSHA(name) {
			want = tip
		}
		dest := filepath.Join(t.TempDir(), "clone")
		if err := cloneInto(fileURL(origin), dest, &name); err != nil {
			got = strings.TrimPrefix(err.Error(), "Git clone failed: Fetch failed: ")
			if _, err := os.Stat(dest); err == nil {
				t.Errorf("clone %q left %s", name, dest)
			}
		} else {
			got = gitT(t, dest, "rev-parse", "HEAD")
			if status := gitT(t, dest, "status", "--porcelain"); status != "" {
				t.Errorf("clone %q: %s", name, status)
			}
		}
		if got != want {
			t.Errorf("clone %q = %q, want %q", name, got, want)
		}
	}
}

func TestCheckRefName(t *testing.T) {
	const (
		dot  = "Reference name cannot start with a dot"
		lock = "Reference name cannot end with '.lock'"
		bad  = "Reference name contains invalid byte: "
	)
	for name, want := range map[string]string{
		"": "Reference name cannot be empty", "a..b": "Reference name cannot contain repeated dots",
		"/a": "Reference name cannot start with a slash", "a/": "Reference name cannot end with a slash",
		"a//b": "Reference name cannot contain repeated slashes", "a*": "Reference name cannot contain '*'",
		"a@{b": "Reference name cannot contain '@{'", "a.": "Reference name cannot end with a dot",
		"a.lock": lock, "a.lock/b": lock, ".a": dot, "a/.b": dot, ".lock": dot,
		"a b": bad + `" "`, `a\b`: bad + `"\\"`, "a\tb": bad + `"\t"`, "a\x01b": bad + `"\x01"`,
		"a:b": bad + `":"`, "a~b": bad + `"~"`, "^main": bad + `"^"`, "a\x7fb": bad + `"\x7f"`,
		"@":    `Reference name is reserved and cannot be used: "@"`,
		"main": "", "feature/x": "", "-x": "", "a@b": "", "HEAD": "",
	} {
		got := ""
		if err := checkRefName(name); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	_, _, err := FetchRefToTemp("https://127.0.0.1:1/r", new(""), nil, 0)
	if err == nil || err.Error() != "Git clone failed: Invalid ref name '': Reference name cannot be empty" {
		t.Error(err)
	}
}
