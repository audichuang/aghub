package update

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skill"
)

const isWindows = runtime.GOOS == "windows"

const (
	fetchHTTPTimeout = 30 * time.Second
	catalogMaxDepth  = 10
)

// FetchError is why a fetch failed. Detail is empty for an auth failure.
type FetchError struct {
	Auth   bool
	Detail string
	// TooLarge: the folder exceeds the source-hash size limits.
	TooLarge bool
	// Blocked, when no route got through, is what Detail says in parts.
	Blocked *git.Blocked
	// Network, with Blocked: git met the network itself, so asking again at once
	// only takes the same time again.
	Network bool
	// Routes: Detail lists every route tried and how to import by hand.
	Routes bool
	// DiskFull: what was fetched could not be stored here.
	DiskFull bool
}

func (e *FetchError) Error() string {
	if e.Auth {
		return ReasonAuth
	}
	return e.Detail
}

func networkError(detail string) error { return &FetchError{Detail: detail} }

var errDiskFull = &FetchError{Detail: "the disk is full", DiskFull: true}

// diskFull reads the words, because git's own errors are only text.
func diskFull(err error) bool {
	text := strings.ToLower(err.Error())
	return errors.Is(err, syscall.ENOSPC) || strings.Contains(text, "no space left on device") ||
		strings.Contains(text, "not enough space on the disk") || strings.Contains(text, "out of diskspace")
}

// git quotes the URL and temp directory in its errors.
var quotedByGit = regexp.MustCompile(`'[^']*'`)

func mapGitError(err error) error {
	if diskFull(err) {
		return errDiskFull
	}
	var archive *git.ArchiveError
	if errors.As(err, &archive) {
		return networkError(archive.Msg)
	}
	msg := err.Error()
	// Unlike the Rust build, which has git built in.
	if strings.HasPrefix(msg, "Failed to run git: ") || strings.Contains(msg, ": Failed to run git: ") {
		if strings.Contains(msg, "executable file not found") {
			return networkError("git has to be installed to fetch this source: install git and make sure it is on PATH")
		}
	}
	// gix says only this when nothing answers a git:// URL; the address in git's
	// own words must not reach the auth test below (a port can spell 401).
	if head, detail, ok := strings.Cut(msg, "Fetch failed: "); ok &&
		(strings.Contains(detail, "unable to connect to ") || strings.Contains(detail, "unable to look up ")) {
		return networkError(head + "Fetch failed: connection failed")
	}
	// A repository named "oauth" or a temp dir holding "401" is not an auth failure.
	lower := strings.ToLower(quotedByGit.ReplaceAllString(msg, ""))
	for _, marker := range []string{"auth", "401", "403", "credential"} {
		if strings.Contains(lower, marker) {
			return &FetchError{Auth: true}
		}
	}
	// gix words every failure to reach a repository this way; git's stderr
	// would also carry a random temp path.
	if head, detail, ok := strings.Cut(msg, "Fetch failed: "); ok {
		if _, scheme, ok := strings.Cut(detail, "fatal: transport '"); ok {
			scheme, _, _ = strings.Cut(scheme, "'")
			return networkError(head + "Fetch failed: The '" + scheme + "' protocol is currently unsupported")
		}
		// The pack arrived and could not be stored, as on a full disk.
		if strings.Contains(detail, "index-pack") || strings.Contains(detail, "unpack-objects") {
			return networkError(head + "Fetch failed: Failed to consume the pack sent by the remote")
		}
		for _, marker := range []string{"Cloning into ", "unable to access", "remote error:", "Could not read from remote repository"} {
			if strings.Contains(detail, marker) {
				return networkError(head + "Fetch failed: Transport handshake failed")
			}
		}
	}
	return networkError(msg)
}

// Repository fetches one source: GitHub REST for github.com, git for everything
// else and whenever REST declines, and last the web ZIP download when the
// network or the git program is what stopped them. It is the only place that
// falls back. Use one per source and Close it, so that a run over many sources
// holds only what is being judged.
type Repository struct {
	REST    git.RepoFetchBackend // may be nil
	Git     git.RepoFetchBackend
	Archive *git.Archive   // may be nil
	Blobs   *git.BlobStore // may be nil
	Log     output.Log
	// whole makes plan select every catalog skill folder and the changelog,
	// exact just the folders it is given.
	whole, exact bool
	restFallback string
	// Observe, when set, hears how the web's ZIP went: nil when the download
	// stood in for git, else what no route got through to. It may be called
	// from more than one goroutine.
	Observe func(*git.Blocked)
	// Broke, when set, hears the clone URL of each source whose ZIP stood in for
	// git, and git's reason. It may be called from more than one goroutine.
	Broke func(url, reason string)
	// ByHand is for the error that no route got through.
	ByHand ByHand
	failed *sync.Map // see Repositories: route and host -> error
}

func (r *Repository) observe(blocked *git.Blocked) {
	if r.Observe != nil {
		r.Observe(blocked)
	}
}

func (r *Repository) stoodIn(source git.SourceRef, gitErr error) {
	if r.Broke != nil {
		r.Broke(source.URL, git.Reason(gitErr))
	}
}

// RestFallback is why REST first declined here: "rateLimited", "unavailable",
// or "" when it never did. Never the backend's own words.
func (r *Repository) RestFallback() string { return r.restFallback }

func (r *Repository) noteRestFallback(err error) {
	// A bulk handoff is REST choosing git on purpose, not a degraded run.
	reason := restReason(err)
	if r.restFallback != "" || strings.Contains(reason, git.BulkHandoff) {
		return
	}
	r.restFallback = "unavailable"
	for _, marker := range []string{"HTTP 403", "HTTP 429", "blob admission"} {
		if strings.Contains(reason, marker) {
			r.restFallback = "rateLimited"
		}
	}
}

// FetchSkills writes the named skill folders, proving none unchanged.
func (r *Repository) FetchSkills(pinned *Pinned, folders []Folder) (*Fetched, error) {
	r.exact = true
	defer func() { r.exact = false }()
	return r.Fetch(pinned, folders, false)
}

// FetchCatalog writes every skill folder of the tree and its CHANGELOG.md, for
// a caller that installs from what it classified.
func (r *Repository) FetchCatalog(pinned *Pinned) (*Fetched, error) {
	r.whole = true
	defer func() { r.whole = false }()
	return r.Fetch(pinned, nil, false)
}

type branchNamer interface {
	DefaultBranch(git.SourceRef, *git.Credentials) (string, error)
}

// DefaultBranch is the name of the remote's default branch, "" when the remote
// does not say. It downloads no objects.
func (r *Repository) DefaultBranch(sr SourceRef, token string) string {
	if fixtureRoot() != "" {
		return ""
	}
	source, auth, _, err := r.coordinates(sr, token)
	if err != nil {
		return ""
	}
	return r.defaultBranch(source, auth)
}

func (r *Repository) defaultBranch(source git.SourceRef, auth *git.Credentials) string {
	lister, ok := r.Git.(branchNamer)
	if !ok {
		return ""
	}
	branch, _, err := gitOrZip(r, source, auth, nil,
		func() (string, error) { return lister.DefaultBranch(source, auth) },
		func() (string, error) { return r.Archive.DefaultBranch(source, auth) })
	if err != nil {
		return ""
	}
	return branch
}

// NewRepository caches REST responses under cacheDir.
func NewRepository(cacheDir string, log output.Log) *Repository {
	rest := git.NewGithubRest(git.NewHTTPTransport())
	rest.Timeout = fetchHTTPTimeout
	blobs := git.NewBlobStore(filepath.Join(cacheDir, "github-blobs"))
	rest.Blobs = blobs
	rest.ETags = git.NewETagStore(filepath.Join(cacheDir, "github-etags"))
	archive := git.NewArchive(git.NewETagStore(filepath.Join(cacheDir, "archive-etags")))
	return &Repository{REST: rest, Git: git.NewGitShallow(FetchTimeout), Archive: archive, Blobs: blobs, Log: log, failed: new(sync.Map)}
}

// Until ends the requests and git processes of what follows at deadline, on top
// of their own timeouts; zero takes that away.
func (r *Repository) Until(deadline time.Time) {
	if rest, ok := r.REST.(*git.GithubRest); ok {
		rest.Deadline = deadline
	}
	if shallow, ok := r.Git.(*git.GitShallow); ok {
		shallow.Deadline = deadline
	}
	if r.Archive != nil {
		r.Archive.Deadline = deadline
	}
}

// Close removes the clones and downloads of this repository.
func (r *Repository) Close() {
	if c, ok := r.Git.(io.Closer); ok {
		c.Close()
	}
	if r.Archive != nil {
		r.Archive.Close()
	}
}

// Pinned is a resolved tip, so the fetch gets exactly what was judged.
type Pinned struct {
	Snapshot git.RepoSnapshot
	backend  git.RepoFetchBackend
	rest     bool
	source   git.SourceRef
	auth     *git.Credentials
	gitErr   error // why it is a ZIP's
}

func (r *Repository) coordinates(sr SourceRef, token string) (git.SourceRef, *git.Credentials, bool, error) {
	resolved, err := git.ResolveRemoteSource(sr.Source)
	if err != nil {
		return git.SourceRef{}, nil, false, networkError(err.Error())
	}
	var auth *git.Credentials
	// Never attach a token to anything but https.
	if token != "" && strings.HasPrefix(resolved.CloneURL, "https://") {
		auth = &git.Credentials{Username: "x-access-token", Password: token}
	}
	host := resolved.Host
	if host == "" {
		host = urlHost(resolved.CloneURL)
	}
	rest := git.GithubAPIHost(host) != "" && r.REST != nil
	return git.SourceRef{URL: resolved.CloneURL, Ref: sr.refPtr()}, auth, rest, nil
}

func urlHost(url string) string {
	_, authority, ok := strings.Cut(url, "://")
	if !ok {
		return ""
	}
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	authority = authority[strings.LastIndex(authority, "@")+1:]
	if rest, ok := strings.CutPrefix(authority, "["); ok {
		authority, _, _ = strings.Cut(rest, "]")
	} else {
		authority, _, _ = strings.Cut(authority, ":")
	}
	return asciiLower(authority)
}

// Resolve pins the tip, fetching it when the source is served by git.
func (r *Repository) Resolve(sr SourceRef, token string) (*Pinned, error) {
	if root := fixtureRoot(); root != "" {
		return &Pinned{Snapshot: fixtureSnapshot(root), source: git.SourceRef{URL: sr.Source}}, nil
	}
	source, auth, rest, err := r.coordinates(sr, token)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	var restErr error
	if rest {
		if restErr = r.blockedBy("rest", source); restErr == nil {
			var snapshot git.RepoSnapshot
			snapshot, restErr = r.REST.Resolve(source, auth)
			if restErr == nil {
				r.Log.Debugf("skill repo resolve: backend=rest ref=%s took=%v", debugRef(sr.refPtr()), time.Since(started))
				return &Pinned{snapshot, r.REST, true, source, auth, nil}, nil
			}
			if !git.IsRestFallback(restErr) {
				return nil, mapGitError(restErr)
			}
			r.block("rest", source, restErr)
			r.Log.Debugf("skill repo resolve: rest declined after %v, falling back to gix", time.Since(started))
		}
		r.noteRestFallback(restErr)
	}
	gitStarted := time.Now()
	snapshot, gitErr, err := gitOrZip(r, source, auth, restErr,
		func() (git.RepoSnapshot, error) { return r.Git.Resolve(source, auth) },
		func() (git.RepoSnapshot, error) {
			r.Log.Debugf("skill repo resolve: git failed after %v, falling back to the ZIP download", time.Since(gitStarted))
			return r.Archive.Resolve(source, auth)
		})
	if err != nil {
		return nil, err
	}
	if gitErr == nil {
		r.Log.Debugf("skill repo resolve: backend=gix ref=%s took=%v total=%v", debugRef(sr.refPtr()), time.Since(gitStarted), time.Since(started))
		return &Pinned{snapshot, r.Git, false, source, auth, nil}, nil
	}
	r.Log.Debugf("skill repo resolve: backend=zip ref=%s total=%v", debugRef(sr.refPtr()), time.Since(started))
	r.observe(nil)
	return &Pinned{snapshot, r.Archive, false, source, auth, gitErr}, nil
}

// Tip is the tip commit without downloading objects (a ZIP download may have to,
// and then keeps it). pinned is set only over REST, whose resolve costs the same
// one request.
func (r *Repository) Tip(sr SourceRef, token string) (oid string, pinned *Pinned, err error) {
	if root := fixtureRoot(); root != "" {
		fixtureLog("resolve")
		return fixtureSnapshot(root).CommitOID, nil, nil
	}
	source, auth, rest, err := r.coordinates(sr, token)
	if err != nil {
		return "", nil, err
	}
	started := time.Now()
	var restErr error
	if rest {
		if restErr = r.blockedBy("rest", source); restErr == nil {
			var snapshot git.RepoSnapshot
			snapshot, restErr = r.REST.Resolve(source, auth)
			if restErr == nil {
				r.Log.Debugf("skill repo tip: backend=rest ref=%s took=%v", debugRef(sr.refPtr()), time.Since(started))
				return snapshot.CommitOID, &Pinned{snapshot, r.REST, true, source, auth, nil}, nil
			}
			if !git.IsRestFallback(restErr) {
				return "", nil, mapGitError(restErr)
			}
			r.block("rest", source, restErr)
			r.Log.Debugf("skill repo tip: rest declined after %v, falling back to ls-refs", time.Since(started))
		}
	}
	lsStarted := time.Now()
	tip, gitErr, err := gitOrZip(r, source, auth, restErr,
		func() (string, error) { return r.Git.AdvertiseTip(source, auth) },
		func() (string, error) { return r.Archive.AdvertiseTip(source, auth) })
	if err != nil {
		return "", nil, err
	}
	backend := "ls-refs"
	if gitErr != nil {
		backend = "zip"
	}
	r.Log.Debugf("skill repo tip: backend=%s ref=%s found=%t took=%v total=%v",
		backend, debugRef(sr.refPtr()), tip != "", time.Since(lsStarted), time.Since(started))
	if tip != "" {
		return tip, nil, nil
	}
	if sr.HasRef {
		return "", nil, networkError("remote has no ref '" + sr.Ref + "'")
	}
	return "", nil, networkError("remote advertised no default branch")
}

// Folder is an installed skill folder to verify against the tree.
type Folder struct {
	Path     skill.Path
	Manifest *Manifest // nil when there is nothing local to compare
}

// folderOf is the repo folder a lock's skillPath names.
func folderOf(skillPath string) (skill.Path, bool) {
	folder := skillPath
	if skillPath == "SKILL.md" {
		folder = ""
	} else if rest, ok := strings.CutSuffix(skillPath, "/SKILL.md"); ok {
		folder = rest
	}
	path, err := skill.ParsePath(folder)
	return path, err == nil
}

// Fetched is a fetched tree. Folders proven identical to the installed copy are
// not on disk: hash through FolderHashes, never the directory directly.
type Fetched struct {
	Root     string
	Snapshot git.RepoSnapshot
	proven   map[string]*Manifest
	handled  map[string]bool
	borrowed bool // the testhooks fixture, not ours to delete
	// What Deps.recorded fetched to compare with, removed along.
	commits map[SourceRef]*commitTree
	past    []*Fetched
}

// Remove deletes the tree.
func (f *Fetched) Remove() {
	for _, tree := range f.past {
		tree.Remove()
	}
	for _, at := range f.commits {
		if at.repo != nil {
			at.repo.Close()
		}
	}
	if !f.borrowed {
		os.RemoveAll(f.Root)
	}
}

// FolderHashes is the upstream raw and comparison hash of folder, materialized
// at dir unless proven.
func (f *Fetched) FolderHashes(folder skill.Path, dir string) (raw, comparison string, err error) {
	if m := f.proven[string(folder)]; m != nil {
		return m.Raw, m.Comparison, nil
	}
	return skill.FolderHashes(dir)
}

func (f *Fetched) covers(installed []Folder) bool {
	if f.borrowed { // the whole tree, not a verified part of it
		return true
	}
	for _, folder := range installed {
		if !f.handled[string(folder.Path)] {
			return false
		}
	}
	return true
}

// Fetch reads the tree at pinned and writes only the installed folders it cannot
// prove unchanged, plus every SKILL.md of the catalog when catalog is set.
func (r *Repository) Fetch(pinned *Pinned, installed []Folder, catalog bool) (*Fetched, error) {
	if root := fixtureRoot(); root != "" {
		return fixtureFetch(root, pinned.source.URL)
	}
	if pinned.gitErr != nil {
		return r.fetchZip(pinned, pinned.Snapshot, pinned.gitErr, installed, catalog)
	}
	fetched, err := r.fetchOn(pinned.Snapshot, pinned.backend, installed, catalog)
	if err == nil || !git.IsRestFallback(err) || !pinned.rest {
		return fetched, asFetchError(err)
	}
	r.noteRestFallback(err)
	// REST resolved but declined a later step: git takes over, at the same commit.
	restErr := err
	r.Log.Debugf("skill repo fetch: rest declined after resolve (%s), re-resolving over gix", restReason(err))
	started := time.Now()
	tip, gitErr, err := gitOrZip(r, pinned.source, pinned.auth, restErr,
		func() (git.RepoSnapshot, error) { return r.Git.Resolve(pinned.source, pinned.auth) },
		func() (git.RepoSnapshot, error) { return r.pinnedZip(pinned) })
	if err != nil {
		return nil, err
	}
	if gitErr != nil {
		return r.fetchZip(pinned, tip, gitErr, installed, catalog)
	}
	r.Log.Debugf("skill repo resolve: backend=gix ref=%s took=%v", debugRef(pinned.source.Ref), time.Since(started))
	if tip.CommitOID != pinned.Snapshot.CommitOID {
		return nil, networkError("source moved while fetching: resolved " + pinned.Snapshot.CommitOID +
			" but the tip is now " + tip.CommitOID + "; retry")
	}
	if fetched, err = r.fetchOn(tip, r.Git, installed, catalog); err != nil {
		return nil, asFetchError(err)
	}
	r.backfill(tip, fetched.Root)
	fetched.Snapshot = pinned.Snapshot
	return fetched, nil
}

// fetchZip is fetchOn a ZIP. One that is refused, for what .gitattributes may have
// left out of it, is no help either: a git that was cut short gets all its time.
func (r *Repository) fetchZip(pinned *Pinned, zip git.RepoSnapshot, gitErr error, installed []Folder, catalog bool) (*Fetched, error) {
	fetched, err := r.fetchOn(zip, r.Archive, installed, catalog)
	if err != nil && git.CutShort(pinned.source.URL, gitErr) {
		var tip git.RepoSnapshot
		if git.Unhurried(pinned.source.URL, func() (err error) {
			tip, err = r.Git.Resolve(pinned.source, pinned.auth)
			return err
		}) == nil && tip.CommitOID == pinned.Snapshot.CommitOID {
			fetched, err = r.fetchOn(tip, r.Git, installed, catalog)
		}
	}
	if err != nil {
		return nil, asFetchError(err)
	}
	if fetched.Snapshot.CommitOID == pinned.Snapshot.CommitOID {
		r.observe(nil)
	}
	fetched.Snapshot = pinned.Snapshot
	return fetched, nil
}

// pinnedZip takes the ZIP of the commit REST pinned, verified blob by blob against
// REST's listing when REST can still give it.
func (r *Repository) pinnedZip(pinned *Pinned) (git.RepoSnapshot, error) {
	commit := pinned.Snapshot.CommitOID
	if tree, err := r.REST.ReadTree(pinned.Snapshot); err == nil {
		r.Archive.Expect(commit, tree)
	} else {
		r.Log.Debugf("skill repo fetch: no REST listing to verify the ZIP against: %s", restReason(err))
	}
	snapshot, err := r.Archive.Resolve(git.SourceRef{URL: pinned.source.URL, Ref: &commit}, pinned.auth)
	if err == nil {
		r.Log.Debugf("skill repo resolve: backend=zip commit=%s", commit)
	}
	return snapshot, err
}

func restReason(err error) string {
	var e *git.Error
	if errors.As(err, &e) {
		return e.Msg
	}
	return err.Error()
}

// asFetchError keeps a FetchError and classifies everything else.
func asFetchError(err error) error {
	var fetch *FetchError
	if err == nil || errors.As(err, &fetch) {
		return err
	}
	return mapGitError(err)
}

func (r *Repository) backfill(tip git.RepoSnapshot, root string) {
	if r.Blobs == nil {
		return
	}
	tree, err := r.Git.ReadTree(tip)
	if err != nil {
		return
	}
	for _, e := range tree.Entries {
		if (e.Mode != git.Regular && e.Mode != git.Executable) || r.Blobs.Contains(e.OID) {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(e.Path))); err == nil {
			r.Blobs.Put(e.OID, data)
		}
	}
}

func (r *Repository) fetchOn(snapshot git.RepoSnapshot, backend git.RepoFetchBackend, installed []Folder, catalog bool) (*Fetched, error) {
	paths, proven, handled, err := r.plan(backend, snapshot, installed, catalog)
	if err != nil {
		return nil, err
	}
	// Also the folders judged from the tree alone: a ZIP's tree has to be earned.
	if archive, ok := backend.(*git.Archive); ok {
		if err := archive.Verify(snapshot, selectedFolders(installed, paths)); err != nil {
			return nil, err
		}
	}
	if slices.Contains(paths, "") {
		tree, err := backend.ReadTree(snapshot)
		if err != nil {
			return nil, err
		}
		var bytes uint64
		for _, e := range tree.Entries {
			if e.Size != nil {
				bytes += min(*e.Size, skill.MaxTotalBytes+1)
			}
		}
		if len(tree.Entries) > skill.MaxFiles || bytes > skill.MaxTotalBytes {
			return nil, &FetchError{Detail: "skill folder exceeds the source-hash size limits", TooLarge: true}
		}
	}
	dest, err := git.TempDir()
	if err != nil {
		return nil, networkError("temp dir: " + err.Error())
	}
	if len(paths) > 0 {
		started := time.Now()
		if err := backend.Materialize(snapshot, paths, dest); err != nil {
			os.RemoveAll(dest)
			return nil, err
		}
		r.Log.Debugf("skill repo materialize: paths=%d took=%v", len(paths), time.Since(started))
	}
	return &Fetched{Root: dest, Snapshot: snapshot, proven: proven, handled: handled}, nil
}

func folderContains(folder, path string) bool {
	return folder == "" || path == folder || strings.HasPrefix(path, folder+"/")
}

func isSkillMD(path string) bool {
	return strings.EqualFold(path[strings.LastIndex(path, "/")+1:], "SKILL.md")
}

// plan decides what to materialize from the tree alone.
func (r *Repository) plan(backend git.RepoFetchBackend, snapshot git.RepoSnapshot, installed []Folder, catalog bool) (
	paths []string, proven map[string]*Manifest, handled map[string]bool, err error) {
	tree, err := backend.ReadTree(snapshot)
	if err != nil {
		return nil, nil, nil, err
	}
	if r.whole {
		folders, err := r.catalogFolders(backend, snapshot)
		if err != nil {
			return nil, nil, nil, err
		}
		return append(folders, "CHANGELOG.md"), nil, nil, nil
	}
	if r.exact {
		for _, item := range installed {
			if !slices.Contains(paths, string(item.Path)) {
				paths = append(paths, string(item.Path))
			}
		}
		return paths, nil, nil, nil
	}
	var folders []string
	if catalog {
		if folders, err = r.catalogFolders(backend, snapshot); err != nil {
			return nil, nil, nil, err
		}
	}
	served := func(folder string) bool {
		return !catalog || slices.ContainsFunc(folders, func(c string) bool { return folderContains(c, folder) })
	}
	proven, handled = map[string]*Manifest{}, map[string]bool{}
	whole := map[string]bool{}
	for _, item := range installed {
		folder := string(item.Path)
		handled[folder] = true
		if proven[folder] != nil {
			continue
		}
		if item.Manifest != nil && proves(tree, folder, item.Manifest) {
			delete(whole, folder)
			proven[folder] = item.Manifest
		} else if served(folder) {
			whole[folder] = true
		}
	}
	selected := maps.Clone(whole)
	if catalog {
		for _, c := range folders {
			if slices.ContainsFunc(slices.Collect(maps.Keys(whole)), func(w string) bool { return folderContains(w, c) }) {
				continue
			}
			var under []git.TreeEntry
			link := false
			for _, e := range tree.Entries {
				if folderContains(c, e.Path) && (isSkillMD(e.Path) || e.Path[strings.LastIndex(e.Path, "/")+1:] == ".ignore") {
					under = append(under, e)
					link = link || e.Mode == git.Symlink
				}
			}
			if link {
				selected[c] = true
				continue
			}
			for _, e := range under {
				selected[e.Path] = true
			}
		}
		selected["CHANGELOG.md"] = true
	}
	r.Log.Debugf("skill repo verify: installed=%d proven=%d materialized_whole=%d paths=%d",
		len(handled), len(proven), len(whole), len(selected))
	return slices.Sorted(maps.Keys(selected)), proven, handled, nil
}

// CatalogSkill is one skill of a snapshot, listed from its frontmatter alone.
type CatalogSkill struct {
	Folder, Name, Description string
	Version, Author           *string
}

// Catalog lists the skills at pinned without fetching the tree. Unlike Fetch it
// does not hand over to git when REST declines.
func (r *Repository) Catalog(pinned *Pinned) ([]CatalogSkill, error) {
	if root := fixtureRoot(); root != "" {
		return nil, networkError("the fetch hook serves no catalog")
	}
	_, skills, err := r.catalog(pinned.backend, pinned.Snapshot)
	return skills, asFetchError(err)
}

// Branches are the remote's branch names: REST on github when it serves them,
// else git. Where git is blocked only the default one can be known.
func (r *Repository) Branches(sr SourceRef, token string) ([]string, error) {
	source, auth, rest, err := r.coordinates(sr, token)
	if err != nil {
		return nil, err
	}
	if rest {
		branches, err := r.REST.ListBranches(source, auth)
		if err == nil || !git.IsRestFallback(err) {
			return branches, asFetchError(err)
		}
	}
	branches, gitErr, err := gitOrZip(r, source, auth, nil,
		func() ([]string, error) { return r.Git.ListBranches(source, auth) },
		func() ([]string, error) {
			name, err := r.Archive.DefaultBranch(source, auth)
			if err == nil && name == "" {
				err = errNoBranches
			}
			return []string{name}, err
		})
	switch {
	case err != nil:
		return nil, mapGitError(gitErr) // no ZIP would answer this
	case gitErr != nil:
		r.Log.Warnf("git cannot list the branches here (%s): only the default one is offered", git.Reason(gitErr))
	}
	return branches, nil
}

var errNoBranches = errors.New("the server states no default branch")

// ImportRef is the branch pinned was asked for, else the remote's default
// branch name, else "".
func (r *Repository) ImportRef(pinned *Pinned) string {
	if pinned.source.Ref != nil {
		return *pinned.source.Ref
	}
	return r.defaultBranch(pinned.source, pinned.auth)
}

// catalogFolders lists the skill folders of a tree, downloading only SKILL.md
// blobs.
func (r *Repository) catalogFolders(backend git.RepoFetchBackend, snapshot git.RepoSnapshot) ([]string, error) {
	folders, _, err := r.catalog(backend, snapshot)
	return folders, err
}

func (r *Repository) catalog(backend git.RepoFetchBackend, snapshot git.RepoSnapshot) ([]string, []CatalogSkill, error) {
	started := time.Now()
	type skillMD struct{ oid, folder string }
	list := func(tree git.RepoTree) []skillMD {
		var out []skillMD
		for _, e := range tree.Entries {
			if !isSkillMD(e.Path) {
				continue
			}
			folder := e.Path[:max(strings.LastIndex(e.Path, "/"), 0)]
			if folderDepth(folder) <= catalogMaxDepth {
				out = append(out, skillMD{e.OID, folder})
			}
		}
		return out
	}
	tree, blobs, err := backend.ReadTreeAndBlobs(snapshot, func(tree git.RepoTree) []string {
		var oids []string
		for _, s := range list(tree) {
			oids = append(oids, s.oid)
		}
		return oids
	})
	if err != nil {
		return nil, nil, err
	}
	byOID, size := map[string][]byte{}, 0
	for _, b := range blobs {
		byOID[b.OID] = b.Bytes
		size += len(b.Bytes)
	}
	r.Log.Debugf("skill repo list: tree_entries=%d skill_md_blobs=%d blob_bytes=%d took=%v",
		len(tree.Entries), len(blobs), size, time.Since(started))
	var candidates []skill.Candidate
	meta := map[string]CatalogSkill{}
	for _, s := range list(tree) {
		content, ok := byOID[s.oid]
		if !ok {
			continue
		}
		parsed, err := skill.ParseSkillMD(strings.ToValidUTF8(string(content), "\uFFFD"))
		if err != nil {
			continue
		}
		candidates = append(candidates, skill.Candidate{Path: s.folder, Depth: folderDepth(s.folder), HasSkillMD: true, Name: &parsed.Name})
		meta[s.folder] = CatalogSkill{s.folder, parsed.Name, parsed.Description, parsed.Version, parsed.Author}
	}
	folders := skill.DiscoverFromEntries(candidates, catalogMaxDepth, true)
	skills := make([]CatalogSkill, len(folders))
	for i, folder := range folders {
		skills[i] = meta[folder]
	}
	return folders, skills, nil
}

func folderDepth(folder string) int {
	return len(strings.FieldsFunc(folder, func(r rune) bool { return r == '/' }))
}
