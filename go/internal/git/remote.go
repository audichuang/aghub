package git

import (
	"context"
	"os"
	"slices"
	"strings"
)

// Ref is one advertised ref. Object is the peeled commit ("" for an unborn
// ref), Tag the annotated tag object, Target the symref target.
type Ref struct {
	Name, Object, Tag, Target string
}

func resolveRemoteURL(url string, creds *Credentials, useEnv bool) (string, error) {
	if creds == nil && useEnv {
		creds = ReadCredentials()
	}
	if creds != nil {
		return InjectCredentials(url, *creds)
	}
	u, err := parseWebURL(url)
	if err != nil {
		return "", &Error{Kind: KindURLParse, Msg: err.Error()}
	}
	if u.scheme != "https" {
		return "", notHTTPS(url)
	}
	return url, nil
}

func discoverRemoteRefs(url string, creds *Credentials) ([]Ref, error) {
	full, err := resolveRemoteURL(url, creds, false)
	if err != nil {
		return nil, err
	}
	r := remoteFor(full)
	ctx := context.Background()
	cmd := plumbing(ctx, r, "ls-remote", "--symref", "--", r.url)
	// Keeps a surrounding project's .git/config out of the lookup.
	cmd.Dir = os.TempDir()
	out, err := runPlumbing(ctx, cmd)
	if err != nil {
		return nil, cloneFailed(err.Error())
	}
	return parseRefAdvertisement(string(out)), nil
}

func parseRefAdvertisement(stdout string) []Ref {
	var refs []Ref
	index := map[string]int{}
	targets := map[string]string{}
	for _, line := range strings.Split(stdout, "\n") {
		value, name, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "\t")
		if !ok {
			continue
		}
		if target, symref := strings.CutPrefix(value, "ref: "); symref {
			targets[name] = target
			continue
		}
		if base, peeled := strings.CutSuffix(name, "^{}"); peeled {
			if i, ok := index[base]; ok {
				refs[i].Tag, refs[i].Object = refs[i].Object, value
			}
			continue
		}
		index[name] = len(refs)
		refs = append(refs, Ref{Name: name, Object: value, Target: targets[name]})
	}
	return refs
}

// ListRemoteBranches returns the sorted branch names of an HTTPS remote.
func ListRemoteBranches(url string, creds *Credentials) ([]string, error) {
	refs, err := discoverRemoteRefs(url, creds)
	if err != nil {
		return nil, err
	}
	return branchesFromRemoteRefs(refs), nil
}

// SelectRefOID picks the commit for wanted: a branch, else a tag; "" follows
// HEAD.
func SelectRefOID(refs []Ref, wanted string) (string, bool) {
	find := func(match func(Ref) bool) (string, bool) {
		if i := slices.IndexFunc(refs, match); i >= 0 {
			return refs[i].Object, true
		}
		return "", false
	}
	if wanted == "" {
		return find(func(r Ref) bool { return r.Name == "HEAD" && r.Object != "" })
	}
	for _, full := range []string{"refs/heads/" + wanted, "refs/tags/" + wanted} {
		if oid, ok := find(func(r Ref) bool { return r.Name == full && r.Target == "" && r.Object != "" }); ok {
			return oid, true
		}
	}
	return "", false
}

// ResolveRefOID resolves a tip from a ref advertisement; "" when not advertised.
func ResolveRefOID(url string, creds *Credentials, wanted string) (string, error) {
	refs, err := discoverRemoteRefs(url, creds)
	if err != nil {
		return "", err
	}
	oid, _ := SelectRefOID(refs, wanted)
	return oid, nil
}

// DefaultBranchFromRefs names the HEAD symref target, or "".
func DefaultBranchFromRefs(refs []Ref) string {
	for _, r := range refs {
		if r.Name == "HEAD" && r.Object != "" {
			if name, ok := strings.CutPrefix(r.Target, "refs/heads/"); ok {
				return name
			}
		}
	}
	return ""
}

// ResolveDefaultBranch is the remote default branch name, or "".
func ResolveDefaultBranch(url string, creds *Credentials) (string, error) {
	refs, err := discoverRemoteRefs(url, creds)
	if err != nil {
		return "", err
	}
	return DefaultBranchFromRefs(refs), nil
}

func branchesFromRemoteRefs(refs []Ref) []string {
	var branches []string
	for _, r := range refs {
		full := r.Name
		if r.Target != "" {
			full = r.Target
		}
		if name, ok := strings.CutPrefix(full, "refs/heads/"); ok {
			branches = append(branches, name)
		}
	}
	slices.Sort(branches)
	return slices.Compact(branches)
}
