package update

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// backend answers Resolve with commit and fails every read with err.
type backend struct {
	git.RepoFetchBackend
	commit string
	err    error
}

func (b backend) Resolve(git.SourceRef, *git.Credentials) (git.RepoSnapshot, error) {
	return git.RepoSnapshot{CommitOID: b.commit}, nil
}

func (b backend) ReadTree(git.RepoSnapshot) (git.RepoTree, error) { return git.RepoTree{}, b.err }

// REST cannot be compared with the oracle, so its hand-over to git is pinned
// here: git must not serve a newer commit than the one that was judged.
func TestDeclinedRestRefusesAMovedSource(t *testing.T) {
	declined := &git.Error{Kind: git.KindRestFallback, Msg: "truncated tree"}
	repo := &Repository{REST: backend{commit: "aaa", err: declined}, Git: backend{commit: "bbb"}}
	pinned, err := repo.Resolve(SourceRef{Source: "o/r"}, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.Fetch(pinned, nil, false)
	want := "source moved while fetching: resolved aaa but the tip is now bbb; retry"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestGitErrorClassification(t *testing.T) {
	for msg, auth := range map[string]bool{
		"Fetch failed: fatal: unable to access 'https://h/oauth/r.git/': Could not resolve host: h":   false,
		"Fetch failed: Cloning into bare repository '/tmp/.tmp401'...\nfatal: remote error: nope":     false,
		"Fetch failed: could not obtain credentials: fatal: could not read Username for 'https://h'":  true,
		"Fetch failed: fatal: Authentication failed for 'https://h/r.git/'":                           true,
		"Fetch failed: fatal: unable to access 'https://h/r/': The requested URL returned error: 403": true,
	} {
		var got *FetchError
		if !errors.As(mapGitError(errors.New(msg)), &got) || got.Auth != auth {
			t.Errorf("%q: %+v, want auth=%t", msg, got, auth)
		} else if !auth && got.Detail != "Fetch failed: Transport handshake failed" {
			t.Errorf("%q: detail %q", msg, got.Detail)
		}
	}
}

// The stderr is what git 2.x printed cloning onto a full volume.
func TestGitFullDiskIsNamed(t *testing.T) {
	for _, err := range []error{
		errors.New("Fetch failed: Cloning into bare repository '/tmp/.tmp1'...\nfatal: write error: No space left on device\nfatal: fetch-pack: invalid index-pack output"),
		errors.New("Fetch failed: fatal: sha1 file '/tmp/.tmp1/objects/pack/tmp_idx_1' write error. Out of diskspace"),
		&git.ArchiveError{Msg: "download failed: write /tmp/aghub-archive1.zip: no space left on device"},
	} {
		var got *FetchError
		if !errors.As(mapGitError(err), &got) || !got.DiskFull || got.Detail != "the disk is full" {
			t.Errorf("%v: %+v", err, got)
		}
		if err := (&Repository{}).everyRouteFailed(git.SourceRef{}, nil, errors.New("fatal: unable to access"), err); !errors.As(err, &got) || !got.DiskFull {
			t.Errorf("%v", err)
		}
	}
}

func TestRenamesInLine(t *testing.T) {
	for line, want := range map[string]string{
		"Rename `a` to `b`.":                   "a>b",
		"we replace `old` with the new `next`": "old>next",
		"Rename `a`; move it to `b`":           "",
		"`rename` the `a` to `b`":              "",
		"Rename `a` to `a`":                    "",
	} {
		var got []string
		for _, r := range renamesInLine(line) {
			got = append(got, r[0]+">"+r[1])
		}
		if !slices.Equal(got, strings.Fields(want)) {
			t.Errorf("%q: %v, want %q", line, got, want)
		}
	}
}

// A heal must not write on an entry that changed after it was judged.
func TestHealSkipsAChangedEntry(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv("XDG_STATE_HOME", root)
	t.Setenv("AGHUB_DATA_DIR", root)
	add := func(name, ref string) {
		t.Helper()
		if err := lock.ModifyGlobal(func(l *lock.GlobalFile) {
			l.Skills[name] = lock.GlobalEntry{Source: "o/r", SourceType: "github", SourceURL: "https://github.com/o/r.git", Ref: &ref}
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("kept", "main")
	add("changed", "main")
	_, identities := Deps{}.GlobalEntries(true, lock.ReadGlobal())
	add("changed", "other")

	err := HealRefCommits([]Result{
		{Name: "kept", Scope: "global", HealOID: "abc"},
		{Name: "changed", Scope: "global", HealOID: "abc"},
	}, identities)
	if err != nil {
		t.Fatal(err)
	}
	after := lock.ReadGlobal().Skills
	if after["kept"].RefCommit == nil || *after["kept"].RefCommit != "abc" || after["changed"].RefCommit != nil {
		t.Fatalf("kept %v, changed %v", after["kept"].RefCommit, after["changed"].RefCommit)
	}
}

// A server that was told to stop, or a check on Ctrl-C, records nothing any more.
func TestNoHealBeginsAfterStop(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_STATE_HOME", "AGHUB_DATA_DIR"} {
		t.Setenv(name, root)
	}
	if err := lock.ModifyGlobal(func(l *lock.GlobalFile) {
		l.Skills["a"] = lock.GlobalEntry{Source: "o/r", SourceType: "github", SourceURL: "https://github.com/o/r.git"}
	}); err != nil {
		t.Fatal(err)
	}
	_, identities := Deps{}.GlobalEntries(true, lock.ReadGlobal())
	defer git.Stop()()
	results := []Result{{Name: "a", Scope: "global", HealOID: "abc"}}
	for _, err := range []error{Heal(results, identities, nil, ""), HealRefCommits(results, identities)} {
		if !errors.Is(err, git.ErrStopped) || lock.ReadGlobal().Skills["a"].RefCommit != nil {
			t.Error(err, lock.ReadGlobal().Skills["a"].RefCommit)
		}
	}
}
