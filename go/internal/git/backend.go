package git

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/model"
)

// RepoSnapshot pins a resolved repository state. CommitOID is the only value a
// lock's refCommit may record.
type RepoSnapshot struct {
	CommitOID, TreeOID string
	CommitTime         string // RFC 3339, "" when unknown
}

// SourceRef is a clone URL plus a branch or tag. A nil Ref is the default branch;
// an empty one is an invalid name, not the default.
type SourceRef struct {
	URL string
	Ref *string
}

// TreeEntry is one non-tree entry of a snapshot.
type TreeEntry struct {
	Path string
	Mode StagedEntryMode
	OID  string
	Size *uint64 // nil for symlink / gitlink
}

// RepoTree is the flat listing of a snapshot.
type RepoTree struct{ Entries []TreeEntry }

// Blob is the content of one blob.
type Blob struct {
	OID   string
	Bytes []byte
}

// RepoFetchBackend is the git-object-only fetch seam.
type RepoFetchBackend interface {
	Resolve(source SourceRef, auth *Credentials) (RepoSnapshot, error)
	ReadTree(snapshot RepoSnapshot) (RepoTree, error)
	ReadBlobs(snapshot RepoSnapshot, oids []string) ([]Blob, error)
	// ReadTreeAndBlobs shares one deadline across both phases.
	ReadTreeAndBlobs(snapshot RepoSnapshot, selectOIDs func(RepoTree) []string) (RepoTree, []Blob, error)
	// Materialize writes the selected folders ("" = whole repo) into dest.
	Materialize(snapshot RepoSnapshot, paths []string, dest string) error
	// Release frees what the backend holds for a snapshot. Call it when a
	// source is finished; each Resolve is balanced by one Release.
	Release(snapshot RepoSnapshot)
	// AdvertiseTip is the tip commit without downloading objects; "" = absent.
	AdvertiseTip(source SourceRef, auth *Credentials) (string, error)
	ListBranches(source SourceRef, auth *Credentials) ([]string, error)
	// DefaultBranch is "" when the remote does not say.
	DefaultBranch(source SourceRef, auth *Credentials) (string, error)
}

// NoRefBackend declines the ref operations; embed it in a backend that does not
// serve them.
type NoRefBackend struct{}

func (NoRefBackend) AdvertiseTip(SourceRef, *Credentials) (string, error) {
	return "", restFallback("tip advertisement not served by this backend")
}

func (NoRefBackend) ListBranches(SourceRef, *Credentials) ([]string, error) {
	return nil, restFallback("branch listing not served by this backend")
}

func (NoRefBackend) DefaultBranch(SourceRef, *Credentials) (string, error) {
	return "", restFallback("default branch not served by this backend")
}

// entryMatchesSelection is shared by every backend so the rule cannot drift.
func entryMatchesSelection(path string, paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool { return pathIsInRoot(path, p) })
}

// blobSource is where one blob's content is: in memory, or in file.
type blobSource struct {
	data []byte
	file string
}

// stageSelected materializes the selected entries, getting content through load.
func stageSelected(tree RepoTree, paths []string, dest string, load func(oids []string) (map[string]blobSource, error)) error {
	var selected []TreeEntry
	var oids []string
	for _, e := range tree.Entries {
		if !entryMatchesSelection(e.Path, paths) {
			continue
		}
		selected = append(selected, e)
		if e.Mode != Gitlink {
			oids = append(oids, e.OID)
		}
	}
	blobs, err := load(oids)
	if err != nil {
		return err
	}
	staged := make([]StagedEntry, 0, len(selected))
	files := map[string]string{}
	for _, e := range selected {
		var blob blobSource
		if e.Mode != Gitlink {
			var ok bool
			if blob, ok = blobs[e.OID]; !ok {
				return restFallback("missing blob bytes for oid " + e.OID)
			}
		}
		if blob.file != "" {
			// A link's target is validated before anything is written.
			if e.Mode == Symlink {
				if blob.data, err = os.ReadFile(blob.file); err != nil {
					return cloneFailed("Staging materialize failed: " + stageErr(StageIO, model.IOMessage(err)).Error())
				}
			} else {
				files[e.Path] = blob.file
			}
		}
		staged = append(staged, StagedEntry{Path: e.Path, Bytes: blob.data, Mode: e.Mode})
	}
	if err := stageEntries(staged, files, paths, dest); err != nil {
		return cloneFailed("Staging materialize failed: " + err.Error())
	}
	return nil
}

// GitShallow fetches a depth-1 bare clone with git, falling back to the system
// credential helpers for non-GitHub HTTPS hosts. It takes the place of the Rust
// GixShallow. Close removes the clones.
type GitShallow struct {
	timeout time.Duration
	// Deadline, when set, ends every remote git process still running at it,
	// with the processes it started.
	Deadline time.Time
	// ByCommit makes Resolve take a full commit id as Ref, which it otherwise
	// looks for among the names as the Rust build does.
	ByCommit bool

	mu    sync.Mutex
	repos map[string]*shallowRepo // by commit oid
	trees map[string]RepoTree     // by tree oid
}

type shallowRepo struct {
	dir, gitDir string
	refs        int // unreleased Resolves, guarded by GitShallow.mu
}

// NewGitShallow takes the network timeout, zero for none.
func NewGitShallow(timeout time.Duration) *GitShallow {
	return &GitShallow{timeout: timeout, repos: map[string]*shallowRepo{}, trees: map[string]RepoTree{}}
}

// Release removes the clone once every Resolve that returned it has been
// released.
func (g *GitShallow) Release(snapshot RepoSnapshot) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, ok := g.repos[snapshot.CommitOID]
	if !ok {
		return
	}
	if r.refs--; r.refs <= 0 {
		os.RemoveAll(r.dir)
		delete(g.repos, snapshot.CommitOID)
		delete(g.trees, snapshot.TreeOID)
	}
}

// Close removes every fetched repository.
func (g *GitShallow) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range g.repos {
		os.RemoveAll(r.dir)
	}
	clear(g.repos)
	clear(g.trees)
	return nil
}

// bounded is the context of the remote commands to url.
func (g *GitShallow) bounded(url string) (context.Context, context.CancelFunc) {
	if g.Deadline.IsZero() {
		return watch(context.Background(), url)
	}
	ctx, cancel := context.WithDeadline(context.Background(), g.Deadline)
	ctx, stop := watch(ctx, url)
	return ctx, func() { stop(); cancel() }
}

func (g *GitShallow) fetchTip(source SourceRef, auth *Credentials) (shallowRepo, string, error) {
	ctx, cancel := g.bounded(source.URL)
	defer cancel()
	dir, oid, err := fetchRefToTemp(ctx, source.URL, source.Ref, auth, g.timeout, g.ByCommit)
	if err == nil {
		return shallowRepo{dir: dir, gitDir: dir}, oid, nil
	}
	if !shouldTrySystemGit(source.URL) {
		return shallowRepo{}, "", err
	}
	repo := shallowRepo{}
	var serr error
	if g.ByCommit {
		if repo.dir, serr = tempDir(); serr == nil {
			repo.gitDir = repo.dir
			serr = fetchDetached(ctx, remoteFor(source.URL), *source.Ref, repo.dir, systemRemote)
		}
	} else {
		repo.dir, serr = cloneToTempSystemGit(ctx, source.URL, source.Ref)
		repo.gitDir = filepath.Join(repo.dir, ".git")
	}
	if serr != nil {
		if repo.dir != "" {
			os.RemoveAll(repo.dir)
		}
		return shallowRepo{}, "", err
	}
	oid, serr = revParse(repo.gitDir, "HEAD^{commit}")
	if serr != nil {
		os.RemoveAll(repo.dir)
		return shallowRepo{}, "", cloneFailed("Resolving system-git HEAD failed: " + serr.Error())
	}
	return repo, oid, nil
}

func shouldTrySystemGit(url string) bool {
	u, err := parseWebURL(url)
	return err == nil && u.scheme == "https" && u.host != "" &&
		!IsGithubComHost(u.host) && SystemGitAvailable()
}

func (g *GitShallow) Resolve(source SourceRef, auth *Credentials) (RepoSnapshot, error) {
	repo, commit, err := g.fetchTip(source, auth)
	if err != nil {
		return RepoSnapshot{}, err
	}
	tree, err := revParse(repo.gitDir, commit+"^{tree}")
	if err != nil {
		os.RemoveAll(repo.dir)
		return RepoSnapshot{}, cloneFailed("Peeling tip to tree failed: " + err.Error())
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// Never replace: the first clone may still be in use.
	if _, ok := g.repos[commit]; ok {
		os.RemoveAll(repo.dir)
	} else {
		g.repos[commit] = &repo
	}
	g.repos[commit].refs++
	return RepoSnapshot{CommitOID: commit, TreeOID: tree}, nil
}

func (g *GitShallow) cached(snapshot RepoSnapshot) (shallowRepo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	repo, ok := g.repos[snapshot.CommitOID]
	if !ok {
		return shallowRepo{}, cloneFailed("snapshot commit " + snapshot.CommitOID + " is not in the GixShallow cache; call resolve first")
	}
	return *repo, nil
}

func (g *GitShallow) ReadTree(snapshot RepoSnapshot) (RepoTree, error) {
	g.mu.Lock()
	tree, ok := g.trees[snapshot.TreeOID]
	g.mu.Unlock()
	if ok {
		return tree, nil
	}
	repo, err := g.cached(snapshot)
	if err != nil {
		return RepoTree{}, err
	}
	if !isSHA(snapshot.TreeOID) {
		return RepoTree{}, cloneFailed("Invalid snapshot tree oid '" + snapshot.TreeOID + "'")
	}
	if tree, err = walkTree(repo.gitDir, snapshot.TreeOID); err != nil {
		return RepoTree{}, err
	}
	g.mu.Lock()
	g.trees[snapshot.TreeOID] = tree
	g.mu.Unlock()
	return tree, nil
}

func stagedMode(mode uint64) StagedEntryMode {
	switch {
	case mode&modeMask == modeLink:
		return Symlink
	case mode&modeMask == modeCommit:
		return Gitlink
	case mode == 0o100755:
		return Executable
	}
	return Regular
}

func walkTree(gitDir, root string) (RepoTree, error) {
	trees, err := readTrees(gitDir, root)
	if _, ok := trees[root]; !ok && err == nil {
		err = objectNotFound(root)
	}
	switch {
	case errors.Is(err, errMalformedTree):
		return RepoTree{}, cloneFailed("Reading tree entry failed: " + err.Error())
	case err != nil:
		return RepoTree{}, cloneFailed("Looking up root tree failed: " + err.Error())
	}
	var entries []TreeEntry
	var walk func(oid, prefix string) error
	walk = func(oid, prefix string) error {
		for _, e := range trees[oid] {
			if !IsSafeTreeEntryName([]byte(e.name)) {
				return cloneFailed("unsafe git tree entry name: " + lossy(e.name))
			}
			path := lossy(e.name)
			if prefix != "" {
				path = prefix + "/" + path
			}
			if e.isTree() {
				if _, ok := trees[e.oid]; !ok {
					return cloneFailed("Looking up sub-tree for '" + path + "' failed: " + objectNotFound(e.oid).Error())
				}
				if err := walk(e.oid, path); err != nil {
					return err
				}
				continue
			}
			entries = append(entries, TreeEntry{Path: path, Mode: stagedMode(e.mode), OID: e.oid})
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return RepoTree{}, err
	}
	// Sizes from object headers only. A gitlink's commit was never fetched.
	var sized []string
	for _, e := range entries {
		if e.Mode == Regular || e.Mode == Executable {
			sized = append(sized, e.OID)
		}
	}
	headers, err := catFile(gitDir, sized, false)
	if err != nil {
		return RepoTree{}, cloneFailed("Reading blob header failed: " + err.Error())
	}
	for i, e := range entries {
		if e.Mode == Regular || e.Mode == Executable {
			header, ok := headers[e.OID]
			if !ok {
				return RepoTree{}, cloneFailed("Reading blob header for '" + e.Path + "' failed: " + objectNotFound(e.OID).Error())
			}
			entries[i].Size = &header.size
		}
	}
	return RepoTree{entries}, nil
}

func (g *GitShallow) ReadBlobs(snapshot RepoSnapshot, oids []string) ([]Blob, error) {
	repo, err := g.cached(snapshot)
	if err != nil {
		return nil, err
	}
	for _, oid := range oids {
		if !isSHA(oid) {
			return nil, cloneFailed("Invalid blob oid '" + oid + "': invalid object id")
		}
	}
	objects, err := catFile(repo.gitDir, oids, true)
	if err != nil {
		return nil, cloneFailed("Looking up blob " + oids[0] + " failed: " + err.Error())
	}
	out := make([]Blob, 0, len(oids))
	for _, oid := range oids {
		o, ok := objects[oid]
		if !ok {
			return nil, cloneFailed("Looking up blob " + oid + " failed: " + objectNotFound(oid).Error())
		}
		out = append(out, Blob{OID: oid, Bytes: o.data})
	}
	return out, nil
}

func (g *GitShallow) ReadTreeAndBlobs(snapshot RepoSnapshot, selectOIDs func(RepoTree) []string) (RepoTree, []Blob, error) {
	tree, err := g.ReadTree(snapshot)
	if err != nil {
		return tree, nil, err
	}
	blobs, err := g.ReadBlobs(snapshot, selectOIDs(tree))
	return tree, blobs, err
}

func (g *GitShallow) Materialize(snapshot RepoSnapshot, paths []string, dest string) error {
	tree, err := g.ReadTree(snapshot)
	if err != nil {
		return err
	}
	// Contents go through files: a whole repository may be selected. Rust needs
	// no temp dir here, so without one they stay in memory.
	spool, err := tempDir()
	if err == nil {
		defer os.RemoveAll(spool)
	}
	return stageSelected(tree, paths, dest, func(oids []string) (map[string]blobSource, error) {
		repo, err := g.cached(snapshot)
		if err != nil {
			return nil, err
		}
		blobs, err := loadBlobs(repo.gitDir, slices.Compact(slices.Sorted(slices.Values(oids))), spool)
		if err != nil {
			return nil, cloneFailed("Looking up entry " + oids[0] + " failed: " + err.Error())
		}
		for _, oid := range oids {
			if _, ok := blobs[oid]; !ok {
				return nil, cloneFailed("Looking up entry " + oid + " failed: " + objectNotFound(oid).Error())
			}
		}
		return blobs, nil
	})
}

// loadBlobs copies the objects to files under spool, or into memory when spool is
// "" or cannot be written, say because its disk is full.
func loadBlobs(gitDir string, oids []string, spool string) (map[string]blobSource, error) {
	blobs := make(map[string]blobSource, len(oids))
	if spool != "" {
		err := catFileEach(gitDir, oids, true, func(oid string, _ object, body io.Reader) error {
			file, err := spoolFile(spool, body)
			if err != nil {
				return errSpool
			}
			blobs[oid] = blobSource{file: file}
			return nil
		})
		if err != errSpool {
			return blobs, err
		}
		os.RemoveAll(spool)
	}
	clear(blobs)
	objects, err := catFile(gitDir, oids, true)
	for oid, o := range objects {
		blobs[oid] = blobSource{data: o.data}
	}
	return blobs, err
}

// AdvertiseTip has no system-git tail: a miss is soft and the fetch that follows
// has one.
func (g *GitShallow) AdvertiseTip(source SourceRef, auth *Credentials) (string, error) {
	refs, err := g.refs(source, auth)
	oid, _ := SelectRefOID(refs, source.Ref)
	return oid, err
}

// ListBranches falls back to system git on the same condition as the fetch.
func (g *GitShallow) ListBranches(source SourceRef, auth *Credentials) ([]string, error) {
	ctx, cancel := g.bounded(source.URL)
	defer cancel()
	refs, err := discoverRemoteRefs(ctx, source.URL, auth)
	branches := branchesFromRemoteRefs(refs)
	if err != nil && shouldTrySystemGit(source.URL) {
		if system, serr := ListRemoteBranchesSystemGit(ctx, source.URL); serr == nil {
			return system, nil
		}
	}
	return branches, err
}

func (g *GitShallow) DefaultBranch(source SourceRef, auth *Credentials) (string, error) {
	refs, err := g.refs(source, auth)
	return DefaultBranchFromRefs(refs), err
}

func (g *GitShallow) refs(source SourceRef, auth *Credentials) ([]Ref, error) {
	ctx, cancel := g.bounded(source.URL)
	defer cancel()
	return discoverRemoteRefs(ctx, source.URL, auth)
}
