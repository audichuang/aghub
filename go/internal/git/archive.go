package git

// The web archive backend: the ZIP a browser downloads, for networks that block
// the git program or protocol. It is the last route update.Repository tries, and
// the backend of `source sync --archive`. The ZIP is hostile input.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	// StallTimeout bounds the wait for an answer, and between two reads, of the
	// REST and archive requests.
	StallTimeout = 10 * time.Second

	maxArchiveBytes   int64  = 512 << 20
	maxUnpackedBytes  uint64 = 1 << 30
	maxArchiveEntries        = 100_000
)

// ArchiveError is why a ZIP could not be fetched or must not be installed.
type ArchiveError struct{ Msg string }

func (e *ArchiveError) Error() string { return e.Msg }

func archiveErr(format string, args ...any) error {
	return &ArchiveError{RedactURLUserinfo(fmt.Sprintf(format, args...))}
}

// Archive serves snapshots out of repository ZIPs. Create it with NewArchive or
// NewFileArchive and Close it.
type Archive struct {
	file   string     // a ZIP the user downloaded; no network at all
	strict bool       // see NewStrictFileArchive
	etags  *ETagStore // URL -> commit, for conditional tip checks

	// Deadline, when set, ends every download still running at it.
	Deadline time.Time

	mu     sync.Mutex
	zips   map[string]*zipRepo // by commit
	byURL  map[string]*zipRepo
	expect map[string]RepoTree // the tree another backend listed, by commit
}

// NewArchive downloads from the web archive URLs, remembering ETags in etags.
func NewArchive(etags *ETagStore) *Archive {
	return &Archive{etags: etags}
}

// NewFileArchive reads one local ZIP instead.
func NewFileArchive(file string) *Archive { return &Archive{file: file} }

// NewStrictFileArchive is NewFileArchive for a caller that cannot warn: asked
// for the default branch, it refuses a ZIP that is named after another ref.
func NewStrictFileArchive(file string) *Archive { return &Archive{file: file, strict: true} }

type zipEntry struct {
	file *zip.File
	TreeEntry
}

type zipRepo struct {
	path      string // of the ZIP on disk
	temporary bool
	reader    *zip.ReadCloser
	top       string // the folder every entry is under, without "/"
	commit    string
	entries   map[string]*zipEntry
	tree      RepoTree
	// raw is the URL of a file of the commit, "" for a local ZIP.
	raw  func(string) string
	auth *Credentials
}

// Close removes what was downloaded.
func (a *Archive) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.zips {
		r.close()
	}
	a.zips, a.byURL = nil, nil
	return nil
}

func (r *zipRepo) close() {
	r.reader.Close()
	if r.temporary {
		os.Remove(r.path)
	}
}

// webRepo is the web side of a repository: where its ZIPs and files are.
type webRepo struct{ base, name, kind string }

func webRepoOf(cloneURL string) (webRepo, error) {
	u, err := parseWebURL(cloneURL)
	if err != nil || u.scheme != "https" || u.host == "" {
		return webRepo{}, archiveErr("only https repositories have a ZIP download")
	}
	repoPath := trimGitSuffix(strings.Trim(u.path, "/"))
	name := percentDecode(repoPath[strings.LastIndex(repoPath, "/")+1:])
	if !strings.Contains(repoPath, "/") || name == "" {
		return webRepo{}, archiveErr("the URL does not name a repository")
	}
	host := u.host
	if u.port != "" {
		host += ":" + u.port
	}
	kind := "gitea" // Forgejo too, and the shape any other host is tried with
	switch {
	case IsGithubComHost(u.host):
		kind = "github"
	case u.host == "gitlab.com":
		kind = "gitlab"
	}
	return webRepo{"https://" + host + "/" + repoPath, name, kind}, nil
}

func escapeRef(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = percentEncode(p, setPathSegment)
	}
	return strings.Join(parts, "/")
}

func (w webRepo) zipURL(ref *string) (string, error) {
	name := "HEAD"
	if ref != nil {
		name = *ref
		if err := checkRefName(name); err != nil {
			return "", archiveErr("invalid ref name '%s': %s", name, err)
		}
	}
	if w.kind == "gitlab" {
		return w.base + "/-/archive/" + escapeRef(name) + "/" +
			percentEncode(w.name+"-"+strings.ReplaceAll(name, "/", "-"), setPathSegment) + ".zip", nil
	}
	return w.base + "/archive/" + escapeRef(name) + ".zip", nil
}

func (w webRepo) rawURL(commit, file string) string {
	switch w.kind {
	case "github":
		return w.base + "/raw/" + commit + "/" + escapeRef(file)
	case "gitlab":
		return w.base + "/-/raw/" + commit + "/" + escapeRef(file)
	}
	return w.base + "/raw/commit/" + commit + "/" + escapeRef(file)
}

// DownloadURL is the address a browser gets the ZIP of source at; ok is false
// for a host that is only tried as if it were Gitea.
func DownloadURL(source SourceRef) (address string, ok bool) {
	w, err := webRepoOf(source.URL)
	if err != nil {
		return "", false
	}
	if host := strings.Split(w.base, "/")[2]; w.kind == "gitea" && host != "codeberg.org" && host != "gitea.com" {
		return "", false
	}
	u, err := w.zipURL(source.Ref)
	return u, err == nil
}

// lastSHA is the last path segment of u when it is a commit id.
func lastSHA(u *url.URL) string {
	if last := path.Base(u.Path); isSHA(last) {
		return strings.ToLower(last)
	}
	return ""
}

// stalled cancels a request that stops making progress.
type stalled struct {
	io.ReadCloser
	timer  *time.Timer
	cancel context.CancelFunc
}

func (s stalled) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	s.timer.Reset(StallTimeout)
	return n, err
}

func (s stalled) Close() error {
	s.timer.Stop()
	err := s.ReadCloser.Close()
	s.cancel()
	return err
}

// webDo sends one request. With stopAtSHA a redirect to a commit's own URL is
// returned, not followed: it already says which commit the ref is at.
// A zero deadline is none.
func webDo(deadline time.Time, method, address string, auth *Credentials, etag string, stopAtSHA bool) (*http.Response, error) {
	ctx, cancel := context.WithCancel(Life())
	if !deadline.IsZero() {
		ctx, cancel = context.WithDeadline(Life(), deadline)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		cancel()
		return nil, archiveErr("%s", err)
	}
	req.Header.Set("User-Agent", "aghub")
	if auth != nil {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(auth.Username+":"+auth.Password)))
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	client := *sharedClient
	if stopAtSHA {
		follow := client.CheckRedirect
		client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			if lastSHA(r.URL) != "" {
				return http.ErrUseLastResponse
			}
			return follow(r, via)
		}
	}
	timer := time.AfterFunc(StallTimeout, cancel)
	res, err := client.Do(req)
	if err != nil {
		stuck := !timer.Stop()
		cancel()
		if stuck {
			return nil, archiveErr("no answer within %s", StallTimeout)
		}
		// A url.Error quotes the address, which may carry a signed token.
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, archiveErr("operation timed out")
		}
		return nil, archiveErr("%s", err)
	}
	res.Body = stalled{res.Body, timer, cancel}
	return res, nil
}

func statusError(res *http.Response) error {
	if strings.HasSuffix(res.Request.URL.Path, "/users/sign_in") {
		return archiveErr("the server asks for a sign-in (private repository, or it does not exist)")
	}
	switch res.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		return archiveErr("HTTP 404: no such repository or ref, or it is private and no token was accepted")
	case http.StatusProxyAuthRequired:
		return archiveErr("HTTP 407: %s", &proxyRefusal{&url.URL{}, challengeSchemes(res.Header)})
	}
	return archiveErr("HTTP %d", res.StatusCode)
}

// headerCommit is the commit a Gitea or Forgejo answer names without its body.
func headerCommit(h http.Header) string {
	if link := h.Get("Link"); strings.Contains(link, `rel="immutable"`) {
		if _, rest, ok := strings.Cut(link, "/archive/"); ok && len(rest) >= 40 && isSHA(rest[:40]) {
			return strings.ToLower(rest[:40])
		}
	}
	if tag := strings.Trim(strings.TrimPrefix(h.Get("Etag"), "W/"), `"`); len(tag) > 40 && isSHA(tag[:40]) && tag[40] == '-' {
		return strings.ToLower(tag[:40])
	}
	return ""
}

// download spools the ZIP of an answer to disk and opens it.
func (a *Archive) download(res *http.Response, w webRepo, auth *Credentials) (*zipRepo, error) {
	if err := statusError(res); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp("", "aghub-archive*.zip")
	if err != nil {
		return nil, archiveErr("temp file: %s", err)
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, maxArchiveBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxArchiveBytes {
		err = fmt.Errorf("the ZIP is larger than %d MB", maxArchiveBytes>>20)
	}
	var repo *zipRepo
	if err == nil {
		repo, err = openZip(f.Name(), w.name)
	} else {
		err = archiveErr("download failed: %s", err)
	}
	if err != nil {
		os.Remove(f.Name())
		return nil, err
	}
	// The URL the request ended at names the commit when the ref was HEAD or an id.
	if want := lastSHA(res.Request.URL); want != "" && want != repo.commit {
		repo.temporary = true
		repo.close()
		return nil, archiveErr("the ZIP says commit %s but its address says %s", repo.commit, want)
	}
	repo.temporary, repo.auth = true, auth
	repo.raw = func(file string) string { return w.rawURL(repo.commit, file) }
	return repo, nil
}

// add keeps the first ZIP of a commit, as GitShallow keeps the first clone.
func (a *Archive) add(address string, repo *zipRepo) *zipRepo {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.zips == nil {
		a.zips, a.byURL = map[string]*zipRepo{}, map[string]*zipRepo{}
	}
	if have, ok := a.zips[repo.commit]; ok {
		repo.close()
		repo = have
	} else {
		a.zips[repo.commit] = repo
	}
	if address != "" {
		a.byURL[address] = repo
	}
	return repo
}

func (a *Archive) remember(address string, header http.Header, commit string) {
	if tag := header.Get("Etag"); a.etags != nil && tag != "" {
		a.etags.Put(address, tag, []byte(commit))
	}
}

func snapshotOf(commit string) RepoSnapshot {
	return RepoSnapshot{CommitOID: commit, TreeOID: "zip-" + commit}
}

// Resolve downloads the ZIP of source; its commit is the ZIP's comment.
func (a *Archive) Resolve(source SourceRef, auth *Credentials) (RepoSnapshot, error) {
	var none RepoSnapshot
	if a.file != "" {
		// Any source can be imported; only the folder name is compared.
		repo, err := openZip(a.file, repoName(source.URL))
		if err != nil {
			return none, err
		}
		commit := repo.commit
		repo = a.add("", repo)
		if source.Ref != nil && isSHA(*source.Ref) && !strings.EqualFold(*source.Ref, commit) {
			return none, archiveErr("the ZIP holds commit %s, not %s", commit, *source.Ref)
		}
		switch suffix := ZipSuffix(a.file, source.URL); {
		case suffix == "":
		case source.Ref != nil && !suffixIsOf(suffix, *source.Ref, commit):
			return none, archiveErr("the ZIP's folder is '%s', which is not how a download of '%s' at '%s' is named: "+
				"it is of another ref or another repository", repo.top, repoName(source.URL), *source.Ref)
		case source.Ref == nil && a.strict && !slices.ContainsFunc([]string{"HEAD", "main", "master"},
			func(ref string) bool { return suffixIsOf(suffix, ref, commit) }):
			// A default branch of another name still imports from the HEAD address.
			from := ""
			if address, ok := DownloadURL(source); ok {
				from = "; download it from " + address
			}
			return none, archiveErr("the ZIP's folder is '%s', a download of '%s' or of another repository, "+
				"but the default branch of '%s' is wanted%s", repo.top, suffix, repoName(source.URL), from)
		}
		return snapshotOf(commit), nil
	}
	w, err := webRepoOf(source.URL)
	if err != nil {
		return none, err
	}
	address, err := w.zipURL(source.Ref)
	if err != nil {
		return none, err
	}
	a.mu.Lock()
	repo := a.byURL[address]
	a.mu.Unlock()
	if repo == nil {
		res, err := webDo(a.Deadline, http.MethodGet, address, auth, "", false)
		if err != nil {
			return none, err
		}
		defer res.Body.Close()
		if err := askedRef(res, w, source.Ref); err != nil {
			return none, err
		}
		if repo, err = a.download(res, w, auth); err != nil {
			return none, err
		}
		a.remember(address, res.Header, repo.commit)
		repo = a.add(address, repo)
	}
	if source.Ref != nil && isSHA(*source.Ref) && !strings.EqualFold(*source.Ref, repo.commit) {
		return none, archiveErr("asked for commit %s but the ZIP holds %s", *source.Ref, repo.commit)
	}
	return snapshotOf(repo.commit), nil
}

// AdvertiseTip is the tip commit, downloading only when nothing cheaper names
// it: GitHub redirects HEAD to the commit's URL, Gitea and Forgejo name it in a
// header, and a named ref is asked for conditionally on the ETag last seen.
func (a *Archive) AdvertiseTip(source SourceRef, auth *Credentials) (string, error) {
	if a.file != "" {
		snapshot, err := a.Resolve(source, auth)
		return snapshot.CommitOID, err
	}
	w, err := webRepoOf(source.URL)
	if err != nil {
		return "", err
	}
	address, err := w.zipURL(source.Ref)
	if err != nil {
		return "", err
	}
	var etag, known string
	if a.etags != nil {
		if tag, body, ok := a.etags.Get(address); ok && isSHA(string(body)) {
			etag, known = tag, string(body)
		}
	}
	res, err := webDo(a.Deadline, http.MethodGet, address, auth, etag, true)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if err := askedRef(res, w, source.Ref); err != nil {
		return "", err
	}
	switch {
	case res.StatusCode >= 300 && res.StatusCode < 400 && res.StatusCode != http.StatusNotModified:
		if to, err := res.Location(); err == nil && lastSHA(to) != "" {
			return lastSHA(to), nil
		}
	case res.StatusCode == http.StatusNotModified && known != "":
		return known, nil
	case res.StatusCode == http.StatusOK:
		if commit := headerCommit(res.Header); commit != "" {
			return commit, nil
		}
	}
	repo, err := a.download(res, w, auth)
	if err != nil {
		return "", err
	}
	a.remember(address, res.Header, repo.commit)
	return a.add(address, repo).commit, nil
}

// branchURL is where the server states its default branch.
func (w webRepo) branchURL() string {
	if w.kind == "github" {
		return w.base + "/commits.atom" // open where api.github.com is blocked
	}
	p := strings.Split(w.base, "/") // "https:", "", host, path...
	if w.kind == "gitlab" {
		return "https://gitlab.com/api/v4/projects/" + url.PathEscape(percentDecode(strings.Join(p[3:], "/")))
	}
	n := len(p)
	return strings.Join(p[:n-2], "/") + "/api/v1/repos/" + p[n-2] + "/" + p[n-1]
}

// atomBranch reads the branch from the feed's own address,
// https://github.com/<owner>/<repo>/commits/<branch>.atom.
func atomBranch(body io.Reader) string {
	var feed struct {
		Links []struct {
			Rel  string `xml:"rel,attr"`
			Href string `xml:"href,attr"`
		} `xml:"link"`
	}
	// The link precedes the entries, so a cut-off feed still has it.
	_ = xml.NewDecoder(body).Decode(&feed)
	for _, l := range feed.Links {
		u, err := url.Parse(l.Href)
		if err != nil || l.Rel != "self" {
			continue
		}
		if parts := strings.SplitN(u.Path, "/", 5); len(parts) == 5 && parts[3] == "commits" {
			if branch, ok := strings.CutSuffix(parts[4], ".atom"); ok {
				return branch
			}
		}
	}
	return ""
}

// DefaultBranch is the name the server states, "" when it says none. Comparing
// ZIPs cannot tell: GitHub serves a renamed branch under its old name, and any
// branch may sit on the default one's commit. A local ZIP says it in its folder
// name, as "Download ZIP" names it.
func (a *Archive) DefaultBranch(source SourceRef, auth *Credentials) (string, error) {
	if a.file != "" {
		if suffix := ZipSuffix(a.file, source.URL); suffix == "main" || suffix == "master" {
			return suffix, nil
		}
		return "", nil
	}
	w, err := webRepoOf(source.URL)
	if err != nil {
		return "", err
	}
	res, err := webDo(a.Deadline, http.MethodGet, w.branchURL(), auth, "", false)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", nil
	}
	body := io.LimitReader(res.Body, 4<<20)
	var name string
	if w.kind == "github" {
		name = atomBranch(body)
	} else {
		var repo struct {
			Branch string `json:"default_branch"`
		}
		_ = json.NewDecoder(body).Decode(&repo) // a sign-in page names none
		name = repo.Branch
	}
	if checkRefName(name) != nil {
		return "", nil
	}
	return name, nil
}

// askedRef refuses a ref GitHub answered with another one: it serves a renamed
// branch under its old name, where git says there is no such ref.
func askedRef(res *http.Response, w webRepo, ref *string) error {
	parts := strings.Split(strings.Trim(res.Request.URL.Path, "/"), "/") // codeload: o/r/zip/...
	if w.kind != "github" || ref == nil || *ref == "HEAD" || len(parts) < 4 || parts[2] != "zip" {
		return nil
	}
	switch got := strings.Join(parts[3:], "/"); {
	case got == *ref, got == "refs/"+*ref, got == "refs/heads/"+*ref, got == "refs/tags/"+*ref:
		return nil
	case isSHA(got) && strings.HasPrefix(got, strings.ToLower(*ref)):
		return nil
	default:
		return archiveErr("no branch or tag named '%s': GitHub answers it with '%s' (a renamed branch)", *ref, got)
	}
}

// ListBranches is not something a ZIP can answer.
func (a *Archive) ListBranches(SourceRef, *Credentials) ([]string, error) {
	return nil, archiveErr("a ZIP download cannot list branches")
}

// ZipSuffix is what follows the repository name in the top folder of a ZIP of
// source: a branch, a tag without its "v", or a commit; "" when unknown.
func ZipSuffix(file, source string) string {
	reader, err := zip.OpenReader(file)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return ""
	}
	defer reader.Close()
	if len(reader.File) == 0 {
		return ""
	}
	top, _, _ := strings.Cut(reader.File[0].Name, "/")
	name := repoName(source)
	if len(top) > len(name)+1 && strings.EqualFold(top[:len(name)+1], name+"-") {
		return top[len(name)+1:]
	}
	return ""
}

var notInFolderName = regexp.MustCompile(`[^a-z0-9.]+`)

// suffixIsOf reports whether a server names the folder of ref's ZIP so. GitHub
// drops the "v" of v1.2, a branch's "/" and other signs become "-", GitLab may
// add the commit, and a download by commit names only that.
func suffixIsOf(suffix, ref, commit string) bool {
	plain := func(s string) string { return notInFolderName.ReplaceAllString(strings.ToLower(s), "-") }
	got := plain(suffix)
	short := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(ref, "refs/"), "heads/"), "tags/")
	for _, name := range []string{plain(ref), plain(short)} {
		if len(name) > 1 && name[0] == 'v' && name[1] >= '0' && name[1] <= '9' && got == name[1:] {
			return true
		}
		if got == name || got == name+"-"+commit {
			return true
		}
	}
	return got == commit
}

// repoName is the last path segment of any spelling of a source.
func repoName(source string) string {
	if w, err := webRepoOf(source); err == nil {
		return w.name
	}
	name := trimGitSuffix(strings.TrimRight(source, "/"))
	return name[strings.LastIndexAny(name, "/:")+1:]
}

var deviceNames = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

func init() {
	for _, port := range []string{"COM", "LPT"} {
		for _, n := range "0123456789" {
			deviceNames[port+string(n)] = true
		}
	}
}

// windowsUnsafe: a name Windows reads as a device or silently changes.
func windowsUnsafe(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	return deviceNames[strings.ToUpper(strings.TrimRight(stem, " "))] ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ")
}

// openZip reads the listing of a repository ZIP and hashes every file, keeping
// no content in memory. name is the repository the top folder must be of.
func openZip(file, name string) (*zipRepo, error) {
	reader, err := zip.OpenReader(file)
	if errors.Is(err, zip.ErrInsecurePath) {
		err = nil // every name is checked below
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, archiveErr("%s does not exist", file)
	}
	if err != nil {
		return nil, archiveErr("not a ZIP archive (a proxy's block page?): %s", err)
	}
	r := &zipRepo{path: file, reader: reader, entries: map[string]*zipEntry{}, commit: strings.ToLower(reader.Comment)}
	fail := func(format string, args ...any) (*zipRepo, error) {
		reader.Close()
		return nil, archiveErr(format, args...)
	}
	if !isSHA(r.commit) {
		return fail("the ZIP does not name its commit, so it cannot be pinned (is it a repository download?)")
	}
	if len(reader.File) > maxArchiveEntries {
		return fail("the ZIP holds more than %d entries", maxArchiveEntries)
	}
	var total uint64
	for _, f := range reader.File {
		top, rel, ok := strings.Cut(f.Name, "/")
		if r.top == "" {
			r.top = top
		}
		if !ok || top != r.top || !IsSafeTreeEntryName([]byte(top)) {
			return fail("unsafe ZIP: %q is not under one top folder", f.Name)
		}
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" {
			continue
		}
		parts := strings.Split(rel, "/")
		if len(parts) > maxTreeDepth {
			return fail("unsafe ZIP: %q is nested too deeply", f.Name)
		}
		for _, part := range parts {
			// No git tree holds ".git", so only a made-up ZIP does.
			if !IsSafeTreeEntryName([]byte(part)) || strings.EqualFold(part, ".git") {
				return fail("unsafe ZIP: entry name %q", f.Name)
			}
		}
		if strings.HasSuffix(f.Name, "/") {
			continue // a folder, or a submodule, which git leaves empty too
		}
		if r.entries[rel] != nil {
			return fail("unsafe ZIP: %q twice", f.Name)
		}
		if total += f.UncompressedSize64; f.UncompressedSize64 > maxUnpackedBytes || total > maxUnpackedBytes {
			return fail("the ZIP unpacks to more than %d MB", maxUnpackedBytes>>20)
		}
		e := &zipEntry{file: f, TreeEntry: TreeEntry{Path: rel, Mode: zipMode(f)}}
		size := f.UncompressedSize64
		if e.Mode == Symlink && size > 4096 {
			return fail("unsafe ZIP: link target of %q is too long", f.Name)
		}
		hasher := NewBlobHasher(size)
		if err := readZipFile(f, hasher); err != nil {
			return fail("corrupt ZIP at %q: %s", f.Name, err)
		}
		if e.OID, ok = hasher.Finish(); !ok {
			return fail("corrupt ZIP at %q: size differs from the listing", f.Name)
		}
		if e.Mode != Symlink {
			e.Size = &size
		}
		r.entries[rel] = e
		r.tree.Entries = append(r.tree.Entries, e.TreeEntry)
	}
	lower, want := strings.ToLower(r.top), strings.ToLower(name)
	if lower != want && !strings.HasPrefix(lower, want+"-") {
		return fail("this ZIP is of another repository: its folder is '%s', expected '%s' or '%s-<branch>'", r.top, name, name)
	}
	return r, nil
}

// readZipFile copies an entry, never more than it declares.
func readZipFile(f *zip.File, to io.Writer) error {
	body, err := f.Open()
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.Copy(to, io.LimitReader(body, int64(f.UncompressedSize64)+1))
	return err
}

// zipMode reads the unix mode git archive records for links and executables.
func zipMode(f *zip.File) StagedEntryMode {
	if f.CreatorVersion>>8 != 3 {
		return Regular
	}
	switch mode := f.ExternalAttrs >> 16; {
	case mode&0o170000 == 0o120000:
		return Symlink
	case mode&0o111 != 0:
		return Executable
	}
	return Regular
}

func (a *Archive) repo(snapshot RepoSnapshot) (*zipRepo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r := a.zips[snapshot.CommitOID]; r != nil {
		return r, nil
	}
	return nil, archiveErr("snapshot commit %s was not downloaded; call resolve first", snapshot.CommitOID)
}

// Expect makes tree, listed by another backend, the truth for commit: the ZIP
// must then hold exactly its blobs.
func (a *Archive) Expect(commit string, tree RepoTree) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.expect == nil {
		a.expect = map[string]RepoTree{}
	}
	a.expect[commit] = tree
}

func (a *Archive) expected(commit string) (RepoTree, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	tree, ok := a.expect[commit]
	return tree, ok
}

// ReadTree is the expected tree when there is one, else what the ZIP holds.
func (a *Archive) ReadTree(snapshot RepoSnapshot) (RepoTree, error) {
	if tree, ok := a.expected(snapshot.CommitOID); ok {
		return tree, nil
	}
	r, err := a.repo(snapshot)
	if err != nil {
		return RepoTree{}, err
	}
	return r.tree, nil
}

// byOID is the ZIP entry holding each of oids.
func (a *Archive) byOID(snapshot RepoSnapshot, oids []string) (map[string]*zipEntry, error) {
	r, err := a.repo(snapshot)
	if err != nil {
		return nil, err
	}
	all := make(map[string]*zipEntry, len(r.entries))
	for _, e := range r.entries {
		all[e.OID] = e
	}
	for _, oid := range oids {
		if all[oid] == nil {
			return nil, archiveErr("the ZIP has no file with blob %s: it differs from the repository (export-ignore, export-subst or line-ending rules)", oid)
		}
	}
	return all, nil
}

// ReadBlobs holds every blob in memory, as the other backends do.
func (a *Archive) ReadBlobs(snapshot RepoSnapshot, oids []string) ([]Blob, error) {
	entries, err := a.byOID(snapshot, oids)
	if err != nil {
		return nil, err
	}
	var out []Blob
	for _, oid := range oids {
		var b bytes.Buffer
		if err := readZipFile(entries[oid].file, &b); err != nil {
			return nil, archiveErr("corrupt ZIP: %s", err)
		}
		out = append(out, Blob{OID: oid, Bytes: b.Bytes()})
	}
	return out, nil
}

// ReadTreeAndBlobs reads both from the one ZIP.
func (a *Archive) ReadTreeAndBlobs(snapshot RepoSnapshot, selectOIDs func(RepoTree) []string) (RepoTree, []Blob, error) {
	tree, err := a.ReadTree(snapshot)
	if err != nil {
		return tree, nil, err
	}
	blobs, err := a.ReadBlobs(snapshot, selectOIDs(tree))
	return tree, blobs, err
}

// Materialize writes the selected folders, through the checks every backend's
// files pass.
func (a *Archive) Materialize(snapshot RepoSnapshot, paths []string, dest string) error {
	tree, err := a.ReadTree(snapshot)
	if err != nil {
		return err
	}
	spool, err := tempDir()
	if err != nil {
		return err
	}
	defer os.RemoveAll(spool)
	return stageSelected(tree, paths, dest, func(oids []string) (map[string]blobSource, error) {
		entries, err := a.byOID(snapshot, oids)
		if err != nil {
			return nil, err
		}
		blobs := map[string]blobSource{}
		for _, oid := range slices.Compact(slices.Sorted(slices.Values(oids))) {
			body, err := entries[oid].file.Open()
			if err != nil {
				return nil, archiveErr("corrupt ZIP: %s", err)
			}
			file, err := spoolFile(spool, io.LimitReader(body, int64(entries[oid].file.UncompressedSize64)))
			body.Close()
			if err != nil {
				return nil, archiveErr("unpacking the ZIP: %s", err)
			}
			blobs[oid] = blobSource{file: file}
		}
		return blobs, nil
	})
}

// Release is a no-op: Close removes the downloads, and a later Tip or Resolve of
// the same commit reuses them.
func (a *Archive) Release(RepoSnapshot) {}

var _ RepoFetchBackend = (*Archive)(nil)

// Verify refuses folders whose content could differ from what git would fetch.
func (a *Archive) Verify(snapshot RepoSnapshot, folders []string) error {
	r, err := a.repo(snapshot)
	if err != nil {
		return err
	}
	folders = slices.Compact(slices.Sorted(slices.Values(folders)))
	selected := func(file string) bool {
		return slices.ContainsFunc(folders, func(f string) bool { return pathIsInRoot(file, f) })
	}
	if err := r.checkNames(selected); err != nil {
		return err
	}
	if tree, ok := a.expected(snapshot.CommitOID); ok {
		return r.matches(tree, selected)
	}
	return r.checkAttributes(folders)
}

// checkNames refuses names that collide or change on a case-blind filesystem or
// on Windows.
func (r *zipRepo) checkNames(selected func(string) bool) error {
	seen := map[string]string{}
	for _, e := range r.tree.Entries {
		if !selected(e.Path) {
			continue
		}
		for i := 0; i <= len(e.Path); i++ {
			if i < len(e.Path) && e.Path[i] != '/' {
				continue
			}
			prefix := e.Path[:i]
			if windowsUnsafe(prefix[strings.LastIndex(prefix, "/")+1:]) {
				return archiveErr("unsafe ZIP: '%s' is a Windows device name or ends in a dot or space", prefix)
			}
			if other, ok := seen[strings.ToLower(prefix)]; ok && other != prefix {
				return archiveErr("unsafe ZIP: '%s' and '%s' differ only in case", other, prefix)
			}
			seen[strings.ToLower(prefix)] = prefix
		}
	}
	return nil
}

// matches compares the selected part of the ZIP with the listed tree.
func (r *zipRepo) matches(tree RepoTree, selected func(string) bool) error {
	differs := func(file string) error {
		return archiveErr("the ZIP differs from the repository at '%s' (export-ignore, export-subst or line-ending "+
			"rules in .gitattributes); installing it would give other files than git does, so nothing was written", file)
	}
	listed := map[string]bool{}
	for _, want := range tree.Entries {
		if want.Mode == Gitlink || !selected(want.Path) {
			continue
		}
		listed[want.Path] = true
		if got := r.entries[want.Path]; got == nil || got.OID != want.OID || got.Mode != want.Mode {
			return differs(want.Path)
		}
	}
	for _, e := range r.tree.Entries {
		if selected(e.Path) && !listed[e.Path] {
			return differs(e.Path)
		}
	}
	return nil
}
