package git

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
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

func discoverRemoteRefs(ctx context.Context, url string, creds *Credentials) ([]Ref, error) {
	full, err := resolveRemoteURL(url, creds, false)
	if err != nil {
		return nil, err
	}
	return advertisedRefs(ctx, remoteFor(full))
}

// LsRemoteTimeout: nothing else bounds a remote that never answers.
var LsRemoteTimeout = 30 * time.Second

func lsRemote(ctx context.Context, r remote, env ...string) ([]Ref, error) {
	if _, bounded := ctx.Deadline(); !bounded {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, LsRemoteTimeout)
		defer cancel()
	}
	cmd := plumbing(ctx, r, "ls-remote", "--symref", "--", r.url)
	// Keeps a surrounding project's .git/config out of the lookup.
	cmd.Dir = os.TempDir()
	cmd.Env = append(cmd.Env, env...)
	out, err := runPlumbing(ctx, cmd)
	return parseRefAdvertisement(string(out)), err
}

func advertisedRefs(ctx context.Context, r remote) ([]Ref, error) {
	// First, as nothing here works without one and the error says so.
	dir, err := tempDir()
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	refs, err := lsRemote(ctx, r)
	if err != nil {
		return nil, cloneFailed(err.Error())
	}
	if slices.ContainsFunc(refs, func(r Ref) bool { return r.Name == "HEAD" }) {
		return refs, nil
	}
	// An unborn HEAD (an empty repository) still names its branch, as it did
	// for gix, but ls-remote does not print it; only the packet trace has it.
	// Pkt-lines carry no credentials.
	trace := filepath.Join(dir, "packets")
	if _, err := lsRemote(ctx, r, "GIT_TRACE_PACKET="+trace); err != nil {
		return nil, cloneFailed(err.Error())
	}
	packets, err := os.ReadFile(trace)
	if errors.Is(err, fs.ErrNotExist) {
		return refs, nil
	} else if err != nil {
		return nil, &Error{Kind: KindIO, Msg: err.Error()}
	}
	if _, after, ok := strings.Cut(string(packets), "< unborn HEAD symref-target:"); ok {
		target, _, _ := strings.Cut(after, "\n")
		refs = append(refs, Ref{Name: "HEAD", Target: strings.TrimSpace(target)})
	}
	return refs, nil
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
	refs, err := discoverRemoteRefs(context.Background(), url, creds)
	if err != nil {
		return nil, err
	}
	return branchesFromRemoteRefs(refs), nil
}

// SelectRefOID picks the commit for wanted: a branch, else a tag; nil follows
// HEAD.
func SelectRefOID(refs []Ref, wanted *string) (string, bool) {
	find := func(match func(Ref) bool) (string, bool) {
		if i := slices.IndexFunc(refs, match); i >= 0 {
			return refs[i].Object, true
		}
		return "", false
	}
	if wanted == nil {
		return find(func(r Ref) bool { return r.Name == "HEAD" && r.Object != "" })
	}
	for _, full := range []string{"refs/heads/" + *wanted, "refs/tags/" + *wanted} {
		if oid, ok := find(func(r Ref) bool { return lossy(r.Name) == full && r.Target == "" && r.Object != "" }); ok {
			return oid, true
		}
	}
	return "", false
}

// ResolveRefOID resolves a tip from a ref advertisement; "" when not advertised.
func ResolveRefOID(url string, creds *Credentials, wanted *string) (string, error) {
	refs, err := discoverRemoteRefs(context.Background(), url, creds)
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
				return lossy(name)
			}
		}
	}
	return ""
}

// ResolveDefaultBranch is the remote default branch name, or "".
func ResolveDefaultBranch(url string, creds *Credentials) (string, error) {
	refs, err := discoverRemoteRefs(context.Background(), url, creds)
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
			branches = append(branches, lossy(name))
		}
	}
	slices.Sort(branches)
	return slices.Compact(branches)
}
