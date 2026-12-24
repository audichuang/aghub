package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RefKind classifies a requested ref.
type RefKind struct {
	Pinned bool
	// Name is the branch, or the SHA when Pinned; "" is the default branch.
	Name string
}

// ClassifyRef treats a 40-hex string as a pinned commit, anything else as a
// branch name.
func ClassifyRef(ref string) RefKind { return RefKind{Pinned: isSHA(ref), Name: ref} }

func isSHA(s string) bool {
	return len(s) == 40 && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

func tempDir() (string, error) {
	dir, err := os.MkdirTemp("", ".tmp*")
	if err != nil {
		return "", &Error{Kind: KindTempDirFailed, Msg: err.Error()}
	}
	return dir, nil
}

// checkRefName returns the name `git clone --branch` accepts, or an error for a
// name that is not a valid ref.
func checkRefName(ref string) (string, error) {
	name := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/tags/")
	_, err := run(plumbing(context.Background(), remote{}, "check-ref-format", "--allow-onelevel", name), nil)
	return name, err
}

// FetchRefToTemp makes a bare depth-1 clone of ref ("" = default branch) and
// returns its directory, which the caller removes, and the tip commit. A zero
// timeout means none.
func FetchRefToTemp(url, ref string, creds *Credentials, timeout time.Duration) (dir, oid string, err error) {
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
	args := []string{"clone", "--bare", "--depth", "1", "--single-branch", "--no-tags"}
	if ref != "" {
		name, e := checkRefName(ref)
		if e != nil {
			err = cloneFailed("Invalid ref name '" + ref + "': " + e.Error())
			return
		}
		args = append(args, "--branch="+name)
	}
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	r := remoteFor(url)
	if _, e := runPlumbing(ctx, plumbing(ctx, r, append(args, "--", r.url, dir)...)); e != nil {
		err = cloneFailed("Fetch failed: " + e.Error())
		return
	}
	oid, e := revParse(dir, "HEAD^{commit}")
	if e != nil {
		err = cloneFailed("Resolving fetched HEAD failed: " + e.Error())
	}
	return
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
