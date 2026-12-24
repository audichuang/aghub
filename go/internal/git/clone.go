package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// CloneOptions configure a clone. Creds nil falls back to GIT_USERNAME /
// GIT_PASSWORD; a nil Branch is the default branch.
type CloneOptions struct {
	URL    string
	Creds  *Credentials
	Branch *string
}

// CloneToTemp clones into a new directory that the caller removes.
func CloneToTemp(o CloneOptions) (string, error) {
	url, err := resolveRemoteURL(o.URL, o.Creds, true)
	if err != nil {
		return "", err
	}
	dir, err := tempDir()
	if err != nil {
		return "", err
	}
	if err := cloneInto(url, dir, o.Branch); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// CloneToPath clones into dest.
func CloneToPath(dest string, o CloneOptions) error {
	url, err := resolveRemoteURL(o.URL, o.Creds, true)
	if err != nil {
		return err
	}
	return cloneInto(url, dest, o.Branch)
}

func cloneInto(url, dest string, branch *string) error {
	// What a failure after the clone removes: all of dest only if it is ours.
	cleanup := filepath.Join(dest, ".git")
	if entries, err := os.ReadDir(dest); len(entries) > 0 {
		return destinationError(dest, "Git clone failed: Refusing to initialize the non-empty directory as \""+dest+"\"")
	} else if os.IsNotExist(err) {
		cleanup = dest
	} else if err != nil {
		return destinationError(dest, "Git clone failed: "+err.Error())
	}
	if branch != nil {
		if err := checkRefName(*branch); err != nil {
			return destinationError(dest, "Git clone failed: Invalid branch name '"+*branch+"': "+err.Error())
		}
	}
	ctx := context.Background()
	r := remoteFor(url)
	fetchFailed := func(err error) error { return cloneFailed("Fetch failed: " + err.Error()) }
	args := []string{"clone"}
	detached := ""
	if branch != nil {
		full, err := findRemoteRef(ctx, r, *branch, false)
		if err != nil {
			return fetchFailed(err)
		}
		if name, ok := strings.CutPrefix(full, "refs/heads/"); ok {
			args = append(args, "--branch="+name)
		} else {
			detached = full
			args = append(args, "--no-checkout")
		}
	}
	if _, err := runPlumbing(ctx, worktreePlumbing(ctx, r, append(args, "--", r.url, dest)...)); err != nil {
		return fetchFailed(err)
	}
	if detached == "" {
		return nil
	}
	gitDir := filepath.Join(dest, ".git")
	_, err := runPlumbing(ctx, plumbing(ctx, r, "--git-dir="+gitDir, "fetch", "--no-tags", "--", r.url, detached))
	var oid string
	if err == nil {
		oid, err = fetchedCommit(gitDir)
	}
	if err != nil {
		os.RemoveAll(cleanup)
		return fetchFailed(err)
	}
	if _, err := run(worktreePlumbing(ctx, remote{}, "-C", dest, "checkout", "--quiet", "--detach", oid), nil); err != nil {
		os.RemoveAll(cleanup)
		return cloneFailed("Checkout failed: " + err.Error())
	}
	return nil
}
