package git

import (
	"context"
	"os"
)

// CloneOptions configure a clone. Creds nil falls back to GIT_USERNAME /
// GIT_PASSWORD; Branch "" is the default branch.
type CloneOptions struct {
	URL    string
	Creds  *Credentials
	Branch string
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

func cloneInto(url, dest, branch string) error {
	if entries, err := os.ReadDir(dest); len(entries) > 0 {
		return destinationError(dest, "Git clone failed: Refusing to initialize the non-empty directory as \""+dest+"\"")
	} else if err != nil && !os.IsNotExist(err) {
		return destinationError(dest, "Git clone failed: "+err.Error())
	}
	args := []string{"clone"}
	if branch != "" {
		name, err := checkRefName(branch)
		if err != nil {
			return destinationError(dest, "Git clone failed: Invalid branch name '"+branch+"': "+err.Error())
		}
		args = append(args, "--branch="+name)
	}
	ctx := context.Background()
	r := remoteFor(url)
	if _, err := runPlumbing(ctx, plumbing(ctx, r, append(args, "--", r.url, dest)...)); err != nil {
		return cloneFailed("Fetch failed: " + err.Error())
	}
	return nil
}
