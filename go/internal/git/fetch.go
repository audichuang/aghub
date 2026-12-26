package git

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/model"
)

// RefKind classifies a requested ref.
type RefKind struct {
	Pinned bool
	// Name is the branch, or the SHA when Pinned; nil is the default branch.
	Name *string
}

// ClassifyRef treats a 40-hex string as a pinned commit, anything else as a
// branch name.
func ClassifyRef(ref *string) RefKind {
	return RefKind{Pinned: ref != nil && isSHA(*ref), Name: ref}
}

func isSHA(s string) bool {
	return len(s) == 40 && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

func tempDir() (string, error) {
	dir, err := TempDir()
	if err != nil {
		return "", &Error{Kind: KindTempDirFailed, Msg: err.Error()}
	}
	return dir, nil
}

// TempDir makes a scratch directory. Its error reads as the Rust tempfile
// crate's does, which names the directory it tried to create.
func TempDir() (string, error) {
	for {
		dir := filepath.Join(os.TempDir(), ".tmp"+rand.Text()[:6])
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("%s at path %q", model.IOMessage(err), dir)
		}
	}
}

// noRoom is a line for the error of a git that failed while the temp directory's
// disk is full, else "". Git may name only the setting or file it could not
// write, and has removed its own files by now, hence more than one block.
func noRoom() string {
	f, err := os.CreateTemp("", ".tmp")
	if err == nil {
		defer os.Remove(f.Name())
		_, err = f.Write(make([]byte, 1<<20))
		if err == nil {
			err = f.Sync() // some file systems only notice here
		}
		f.Close()
	}
	if err == nil {
		return ""
	}
	return "\n" + model.IOMessage(err)
}

// FetchRefToTemp makes a bare depth-1 clone of ref (nil = default branch) and
// returns its directory, which the caller removes, and the tip commit. A zero
// timeout means none.
func FetchRefToTemp(url string, ref *string, creds *Credentials, timeout time.Duration) (dir, oid string, err error) {
	return fetchRefToTemp(context.Background(), url, ref, creds, timeout, false)
}

// byCommit: ref is a commit, which the server may have under no ref.
func fetchRefToTemp(ctx context.Context, url string, ref *string, creds *Credentials, timeout time.Duration, byCommit bool) (dir, oid string, err error) {
	if dir, err = tempDir(); err != nil {
		return "", "", err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
			dir = ""
		}
	}()
	if creds != nil {
		if url, err = InjectCredentials(url, *creds); err != nil {
			return
		}
	}
	if ref != nil {
		if e := checkRefName(*ref); e != nil {
			err = cloneFailed("Invalid ref name '" + *ref + "': " + e.Error())
			return
		}
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	fetch := func() error { return fetchBare(ctx, remoteFor(url), ref, dir) }
	if byCommit {
		fetch = func() error { return fetchDetached(ctx, remoteFor(url), *ref, dir, plumbing) }
	}
	if e := fetch(); e != nil {
		err = cloneFailed("Fetch failed: " + e.Error() + noRoom())
		return
	}
	oid, e := revParse(dir, "HEAD^{commit}")
	if e != nil {
		err = cloneFailed("Resolving fetched HEAD failed: " + e.Error())
	}
	return
}

func fetchBare(ctx context.Context, r remote, ref *string, dir string) error {
	args := []string{"clone", "--bare", "--depth", "1", "--single-branch", "--no-tags"}
	if ref != nil {
		full, err := findRemoteRef(ctx, r, *ref, true)
		if err != nil {
			return err
		}
		branch, ok := strings.CutPrefix(full, "refs/heads/")
		if !ok {
			return fetchDetached(ctx, r, full, dir, plumbing)
		}
		args = append(args, "--branch="+branch)
	}
	_, err := runPlumbing(ctx, plumbing(ctx, r, append(args, "--", r.url, dir)...))
	return err
}

// fetchDetached is the bare fetch of a ref that is not a branch: HEAD ends up on
// the commit itself. command is plumbing or systemRemote.
func fetchDetached(ctx context.Context, r remote, full, dir string, command func(context.Context, remote, ...string) *exec.Cmd) error {
	if _, err := run(plumbing(ctx, remote{}, "init", "--quiet", "--bare", dir), nil); err != nil {
		return err
	}
	if _, err := runPlumbing(ctx, command(ctx, r, "--git-dir="+dir, "fetch", "--depth=1", "--no-tags", "--", r.url, full)); err != nil {
		return err
	}
	oid, err := fetchedCommit(dir)
	if err != nil {
		return err
	}
	_, err = run(plumbing(ctx, remote{}, "--git-dir="+dir, "update-ref", "--no-deref", "HEAD", oid), nil)
	return err
}

func revParse(gitDir, rev string) (string, error) {
	out, err := run(plumbing(context.Background(), remote{}, "--git-dir="+gitDir, "rev-parse", "--verify", rev), nil)
	return strings.TrimSpace(string(out)), err
}

// gitDirOf finds the git directory of the repository at path, without looking in
// parent directories.
func gitDirOf(path string) (string, bool) {
	dotGit := filepath.Join(path, ".git")
	if info, err := os.Stat(dotGit); err == nil {
		if info.IsDir() {
			return dotGit, true
		}
		data, err := os.ReadFile(dotGit)
		target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if err != nil || !ok {
			return "", false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(path, target)
		}
		return target, true
	}
	if info, err := os.Stat(filepath.Join(path, "objects")); err != nil || !info.IsDir() {
		return "", false
	}
	return path, true
}

// DefaultBranchAt reads the HEAD symref of a git directory.
func DefaultBranchAt(gitDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", cloneFailed("Reading HEAD failed: " + err.Error())
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref:")
	if !ok {
		return "", cloneFailed("Remote HEAD is detached; cannot resolve default branch")
	}
	return strings.TrimPrefix(strings.TrimSpace(target), "refs/heads/"), nil
}

// CurrentBranchAtPath is the checked-out branch of the repository at path; false
// when path is not a repository or HEAD is detached.
func CurrentBranchAtPath(path string) (string, bool) {
	gitDir, ok := gitDirOf(path)
	if !ok {
		return "", false
	}
	branch, err := DefaultBranchAt(gitDir)
	return branch, err == nil && branch != ""
}
