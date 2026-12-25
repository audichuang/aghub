package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultConcurrency bounds blob downloads per repository.
	DefaultConcurrency = 16
	// MaxRestBlobs is the most blobs one Materialize downloads over REST when a
	// BlobStore is attached; past it git serves the commit at no REST quota.
	MaxRestBlobs = 100
	// BulkHandoff marks that deliberate handoff; it is not a failure.
	BulkHandoff = "bulk download handed to git"
	// maxBlobsInFlight bounds the listed size of the blobs being downloaded at
	// once, across every repository of a backend. With a disk slower than the
	// network net/http buffers much of it: 32 MiB then peaked at 72 MB of RSS, 16
	// at 54.
	maxBlobsInFlight = 16 << 20
	// streamBuffer is how far net/http reads ahead of one HTTP/2 response, 4 MiB
	// by default. That alone broke the 64 MB on Windows with Defender on.
	streamBuffer = 1 << 20

	acceptJSON = "application/vnd.github+json"
	acceptRaw  = "application/vnd.github.raw"
	apiVersion = "2022-11-28"
)

// HTTPRequest is one GET. Timeout bounds connect through body; zero takes the
// transport default.
type HTTPRequest struct {
	URL     string
	Headers http.Header
	Timeout time.Duration
}

// HTTPResponse is one response. Body is never nil on success and the caller
// closes it: a tree or a blob is far too large to hand over as one slice.
type HTTPResponse struct {
	Status  int
	Headers http.Header
	Body    io.ReadCloser
}

// HTTPTransport is the injectable seam.
type HTTPTransport interface {
	Execute(HTTPRequest) (HTTPResponse, error)
}

// One client per process so the connection pool is shared. No cookie jar and no
// default headers: one source's token must not ride on another's request.
var sharedClient = &http.Client{Transport: pooledTransport(), CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	// net/http copies the first request's headers onto every hop, so a token
	// dropped on an earlier hop has to be dropped again.
	previous := via[len(via)-1]
	if previous.Header.Get("Authorization") == "" || !sameOrigin(previous.URL.String(), req.URL.String()) {
		req.Header.Del("Authorization")
	}
	return nil
}}

// pooledTransport keeps one idle connection per blob worker; the default of two
// redials for most of an HTTP/1.1 (proxied) download.
func pooledTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = Proxy
	t.MaxIdleConnsPerHost = DefaultConcurrency
	t.HTTP2 = &http.HTTP2Config{MaxReceiveBufferPerStream: streamBuffer}
	return t
}

func sameOrigin(a, b string) bool {
	x, errX := parseWebURL(a)
	y, errY := parseWebURL(b)
	return errX == nil && errY == nil && x.scheme == y.scheme && x.host == y.host && x.port == y.port
}

type netTransport struct{}

// NewHTTPTransport is the production transport.
func NewHTTPTransport() HTTPTransport { return netTransport{} }

func (netTransport) Execute(r HTTPRequest) (HTTPResponse, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second // reqwest's blocking default
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		cancel()
		return HTTPResponse{}, restFallback("HTTP request failed: " + err.Error())
	}
	if r.Headers != nil {
		req.Header = r.Headers.Clone()
	}
	// A network that swallows requests is given up on early, not at the deadline.
	stall := time.AfterFunc(StallTimeout, cancel)
	res, err := sharedClient.Do(req)
	stall.Stop()
	if err != nil {
		cancel()
		return HTTPResponse{}, restFallback("HTTP request failed: " + err.Error())
	}
	return HTTPResponse{Status: res.StatusCode, Headers: res.Header, Body: netBody{res.Body, cancel}}, nil
}

type netBody struct {
	body   io.ReadCloser
	cancel context.CancelFunc
}

func (b netBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if err != nil && err != io.EOF {
		err = restFallback("reading response body: " + err.Error())
	}
	return n, err
}

// Close drains a short unread tail so the connection can be reused.
func (b netBody) Close() error {
	_, _ = io.CopyN(io.Discard, b.body, 64<<10)
	err := b.body.Close()
	b.cancel()
	return err
}

// recordReader tells a failed body read apart from a failure of whatever
// consumed the body. The first failure is kept: reading again reports a
// different one.
type recordReader struct {
	r   io.Reader
	err error
}

func (r *recordReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && err != io.EOF && r.err == nil {
		r.err = err
	}
	return n, err
}

// errSpool marks a blob that arrived but could not be written to the spool.
var errSpool = errors.New("spool")

// inFlight is a byte budget for concurrent downloads. A blob over the whole
// budget is downloaded alone.
type inFlight struct {
	mu    sync.Mutex
	freed *sync.Cond
	max   uint64
	used  uint64
}

func newInFlight(max uint64) *inFlight {
	f := &inFlight{max: max}
	f.freed = sync.NewCond(&f.mu)
	return f
}

// acquire waits for room, no longer than deadline, and returns what gives it
// back.
func (f *inFlight) acquire(n uint64, deadline time.Time) (release func(), err error) {
	n = min(n, f.max)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.used+n > f.max && !deadline.IsZero() {
		defer time.AfterFunc(time.Until(deadline), func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.freed.Broadcast()
		}).Stop()
	}
	for f.used+n > f.max {
		if _, err := remainingTimeout(deadline); err != nil {
			return nil, err
		}
		f.freed.Wait()
	}
	f.used += n
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.used -= n
		f.freed.Broadcast()
	}, nil
}

type repoContext struct {
	apiHost, owner, repo, token, treeOID string
	hasToken                             bool

	// phase is held for one reserve, download, reconcile pass so two batches
	// cannot interleave their bookkeeping.
	phase sync.Mutex

	refs int // unreleased Resolves, guarded by GithubRest.mu

	mu sync.Mutex // guards the fields below
	// blobs holds only what no BlobStore took: the store is the cache.
	blobs     map[string][]byte
	trees     map[string]RepoTree
	admission blobAdmission
}

// blobAdmission is a courtesy preflight of the rate limit, per repository; the
// server is the enforcement point.
type blobAdmission struct {
	remaining uint64
	known     bool
	resetsAt  time.Time   // zero: the reading had no reset header
	listing   []TreeEntry // of the tree last read, for blob sizes
}

// blobSizes is the listed size of each of oids.
func (a *blobAdmission) blobSizes(oids []string) map[string]uint64 {
	wanted := make(map[string]bool, len(oids))
	for _, oid := range oids {
		wanted[oid] = true
	}
	sizes := make(map[string]uint64, len(oids))
	for _, e := range a.listing {
		if wanted[e.OID] && e.Size != nil {
			sizes[e.OID] = *e.Size
			delete(wanted, e.OID)
		}
	}
	return sizes
}

func (a *blobAdmission) observe(remaining uint64, resetsAt time.Time) {
	a.remaining, a.known, a.resetsAt = remaining, true, resetsAt
}

// remainingAt is false once the window that produced the count rolled over.
func (a *blobAdmission) remainingAt(now time.Time) (uint64, bool) {
	if !a.known || (!a.resetsAt.IsZero() && !now.Before(a.resetsAt)) {
		return 0, false
	}
	return a.remaining, true
}

// rateReading keeps remaining with its window: mixing min(remaining) with
// max(reset) could weld a spent 0 onto the next window.
type rateReading struct{ reset, remaining uint64 }

func mergeReading(current *rateReading, seen rateReading) *rateReading {
	switch {
	case current != nil && seen.reset < current.reset:
		return current
	case current != nil && seen.reset == current.reset:
		return &rateReading{seen.reset, min(current.remaining, seen.remaining)}
	}
	return &seen
}

func rateLimitReset(headers http.Header) (uint64, bool) {
	secs, err := strconv.ParseUint(headers.Get("x-ratelimit-reset"), 10, 64)
	// An absurdly large value is a broken proxy, not a deadline.
	return secs, err == nil && secs < 1<<62
}

func rateRemaining(headers http.Header) (uint64, bool) {
	n, err := strconv.ParseUint(headers.Get("x-ratelimit-remaining"), 10, 64)
	return n, err == nil
}

// GithubRest fetches only the selected files of a github.com repository through
// the REST API. Create it with NewGithubRest and set the exported fields before
// first use.
type GithubRest struct {
	NoRefBackend // ref operations are served by git
	Transport    HTTPTransport
	// Deadline is absolute; Timeout derives a fresh deadline per operation,
	// never past Deadline.
	Deadline time.Time
	Timeout  time.Duration
	// Concurrency of blob downloads, DefaultConcurrency when zero.
	Concurrency int
	Blobs       *BlobStore
	ETags       *ETagStore

	flight *inFlight

	mu    sync.Mutex
	cache map[string]*repoContext // by commit oid
}

// NewGithubRest has no deadline and no on-disk stores.
func NewGithubRest(t HTTPTransport) *GithubRest {
	return &GithubRest{Transport: t, flight: newInFlight(maxBlobsInFlight)}
}

func (g *GithubRest) operationDeadline() (time.Time, error) {
	end := g.Deadline
	if g.Timeout > 0 && (end.IsZero() || time.Now().Add(g.Timeout).Before(end)) {
		return time.Now().Add(g.Timeout), nil
	}
	if end.IsZero() {
		return end, nil
	}
	_, err := remainingTimeout(end)
	return end, err
}

func remainingTimeout(deadline time.Time) (time.Duration, error) {
	if deadline.IsZero() {
		return 0, nil
	}
	if d := time.Until(deadline); d > 0 {
		return d, nil
	}
	return 0, restFallback("deadline exceeded")
}

func (g *GithubRest) context(commit string) (*repoContext, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c, ok := g.cache[commit]; ok {
		return c, nil
	}
	return nil, cloneFailed("snapshot commit " + commit + " is not in the GithubRest cache; call resolve first")
}

func buildHeaders(token string, hasToken bool, accept string) http.Header {
	h := http.Header{}
	h.Set("User-Agent", "aghub")
	h.Set("X-GitHub-Api-Version", apiVersion)
	h.Set("Accept", accept)
	if hasToken {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

func (g *GithubRest) execute(url string, headers http.Header, deadline time.Time) (HTTPResponse, error) {
	timeout, err := remainingTimeout(deadline)
	if err != nil {
		return HTTPResponse{}, err
	}
	res, err := g.Transport.Execute(HTTPRequest{URL: url, Headers: headers, Timeout: timeout})
	if err != nil {
		return res, restFallback("transport error: " + err.Error())
	}
	// As in Rust, a body that cannot be read whole is reported instead of its
	// status.
	if res.Status < 200 || res.Status >= 300 {
		if _, err := io.Copy(io.Discard, res.Body); err != nil {
			res.Body.Close()
			return HTTPResponse{}, restFallback("transport error: " + err.Error())
		}
	}
	return res, nil
}

// getJSON is a conditional GET whose body streams through decode, never held
// whole. A 304 decodes the stored body under its own headers, whose rate-limit
// reading is the live one; a fresh body is copied to the ETag store on its way.
func (g *GithubRest) getJSON(url, token string, hasToken bool, deadline time.Time, what string, decode func(*json.Decoder) error) (http.Header, error) {
	headers := buildHeaders(token, hasToken, acceptJSON)
	var etag string
	var cached io.ReadCloser
	var hit bool
	if g.ETags != nil {
		if etag, cached, hit = g.ETags.open(url); hit {
			defer cached.Close()
			headers.Set("If-None-Match", etag)
		}
	}
	res, err := g.execute(url, headers, deadline)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body := &recordReader{r: res.Body}
	var src io.Reader = body
	var save *atomicFile
	switch {
	case res.Status == http.StatusNotModified && hit:
		src = cached
	case res.Status < 200 || res.Status >= 300:
		return nil, restFallback(fmt.Sprintf("HTTP %d", res.Status))
	default:
		if tag := res.Headers.Get("etag"); g.ETags != nil && tag != "" {
			if hit {
				cached.Close() // Windows cannot rename over an open file
			}
			if save = g.ETags.create(url, tag); save != nil {
				src = io.TeeReader(body, save)
			}
		}
	}
	err = decodeDocument(src, decode)
	// Whatever the decoder left still belongs in the cache.
	_, _ = io.Copy(io.Discard, src)
	if body.err != nil {
		save.discard()
		return nil, restFallback("transport error: " + body.err.Error())
	}
	if save != nil {
		g.ETags.commit(save)
	}
	if err != nil {
		return nil, restFallback("malformed " + what + " response: " + errInvalidJSON.Error())
	}
	return res.Headers, nil
}

var restModes = map[string]StagedEntryMode{"120000": Symlink, "160000": Gitlink, "100755": Executable}

func field(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func (g *GithubRest) Resolve(source SourceRef, auth *Credentials) (RepoSnapshot, error) {
	var none RepoSnapshot
	deadline, err := g.operationDeadline()
	if err != nil {
		return none, err
	}
	u, err := parseWebURL(source.URL)
	if err != nil {
		return none, restFallback("invalid source URL: " + err.Error())
	}
	if u.host == "" {
		return none, restFallback("source URL has no host")
	}
	apiHost := GithubAPIHost(u.host)
	if apiHost == "" {
		return none, restFallback("host '" + u.host + "' is not github")
	}
	owner, repo, err := parseOwnerRepo(u.path)
	if err != nil {
		return none, err
	}
	ref := "HEAD"
	if source.Ref != nil {
		ref = *source.Ref
	}
	var token string
	if auth != nil {
		token = auth.Password
	}
	// Only these two members are kept: a commit can list megabytes of patches.
	var sha, detail any
	_, err = g.getJSON(commitsURL(apiHost, owner, repo, ref), token, auth != nil, deadline, "commit", func(d *json.Decoder) error {
		_, err := members(d, func(key string) error {
			switch key {
			case "sha":
				return d.Decode(&sha)
			case "commit":
				return d.Decode(&detail)
			}
			return skipValue(d)
		})
		return err
	})
	if err != nil {
		return none, err
	}
	commit, ok := sha.(string)
	if !ok {
		return none, restFallback("malformed commit response: missing sha")
	}
	tree, ok := field(detail, "tree", "sha").(string)
	if !ok {
		return none, restFallback("malformed commit response: missing tree sha")
	}
	date, ok := field(detail, "committer", "date").(string)
	if !ok {
		date, _ = field(detail, "author", "date").(string)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	// Written once. Another repository or credential on the same commit is
	// declined: identical content is not identical access.
	if have, ok := g.cache[commit]; ok {
		if have.owner != owner || have.repo != repo || have.apiHost != apiHost ||
			have.token != token || have.hasToken != (auth != nil) {
			return none, restFallback("commit " + commit + " is already pinned to a different repository or credential in this session")
		}
	} else {
		if g.cache == nil {
			g.cache = map[string]*repoContext{}
		}
		g.cache[commit] = &repoContext{
			apiHost: apiHost, owner: owner, repo: repo, token: token, hasToken: auth != nil, treeOID: tree,
			blobs: map[string][]byte{}, trees: map[string]RepoTree{},
		}
	}
	g.cache[commit].refs++
	return RepoSnapshot{CommitOID: commit, TreeOID: tree, CommitTime: date}, nil
}

// Release drops the snapshot's listing and blobs once every Resolve that
// returned it has been released.
func (g *GithubRest) Release(snapshot RepoSnapshot) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c, ok := g.cache[snapshot.CommitOID]; ok {
		if c.refs--; c.refs <= 0 {
			delete(g.cache, snapshot.CommitOID)
		}
	}
}

func parseOwnerRepo(path string) (string, string, error) {
	segments := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	if len(segments) == 0 {
		return "", "", restFallback("malformed github URL: missing owner")
	}
	if len(segments) == 1 {
		return "", "", restFallback("malformed github URL: missing repo")
	}
	repo := strings.TrimSuffix(segments[1], ".git")
	if repo == "" {
		return "", "", restFallback("malformed github URL: empty owner or repo")
	}
	return segments[0], repo, nil
}

func commitsURL(apiHost, owner, repo, ref string) string {
	url := "https://" + apiHost
	for _, s := range []string{"repos", owner, repo, "commits", ref} {
		if s != "." && s != ".." {
			url += "/" + percentEncode(s, setPathSegment)
		}
	}
	return url
}

func (g *GithubRest) ReadTree(snapshot RepoSnapshot) (RepoTree, error) {
	deadline, err := g.operationDeadline()
	if err != nil {
		return RepoTree{}, err
	}
	return g.readTree(snapshot, deadline)
}

func (g *GithubRest) readTree(snapshot RepoSnapshot, deadline time.Time) (RepoTree, error) {
	var none RepoTree
	c, err := g.context(snapshot.CommitOID)
	if err != nil {
		return none, err
	}
	oid := snapshot.TreeOID
	if oid == "" {
		oid = c.treeOID
	}
	// A hit skips the rate-limit refresh: nothing this context does can raise
	// its own tally.
	c.mu.Lock()
	tree, ok := c.trees[oid]
	c.mu.Unlock()
	if ok {
		return tree, nil
	}
	url := "https://" + c.apiHost + "/repos/" + c.owner + "/" + c.repo + "/git/trees/" + oid + "?recursive=1"
	var truncated, listed bool
	var entryErr error
	resHeaders, err := g.getJSON(url, c.token, c.hasToken, deadline, "tree", func(d *json.Decoder) error {
		_, err := members(d, func(key string) error {
			switch key {
			case "truncated":
				var v any
				err := d.Decode(&v)
				truncated = v == true
				return err
			case "tree":
				// The last duplicate key wins.
				tree.Entries, entryErr = nil, nil
				var err error
				listed, err = elements(d, '[', func() error {
					var e any
					if err := d.Decode(&e); err != nil || entryErr != nil {
						return err
					}
					entry, ok, err := restEntry(e)
					if ok {
						tree.Entries = append(tree.Entries, entry)
					}
					entryErr = err
					return nil
				})
				return err
			}
			return skipValue(d)
		})
		return err
	})
	switch {
	case err != nil:
		return none, err
	case truncated:
		return none, restFallback("tree truncated")
	case !listed:
		return none, restFallback("malformed tree response: missing tree array")
	case entryErr != nil:
		return none, entryErr
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if remaining, ok := rateRemaining(resHeaders); ok {
		var resetsAt time.Time
		if secs, ok := rateLimitReset(resHeaders); ok {
			resetsAt = time.Unix(int64(secs), 0)
		}
		c.admission.observe(remaining, resetsAt)
	}
	c.admission.listing = tree.Entries
	// Cached last: a failed read is never cached.
	c.trees[oid] = tree
	return tree, nil
}

// restEntry reads one element of a tree listing; ok is false for a sub-tree.
func restEntry(e any) (entry TreeEntry, ok bool, err error) {
	kind, _ := field(e, "type").(string)
	if kind == "tree" {
		return entry, false, nil
	}
	path, ok := field(e, "path").(string)
	if !ok {
		return entry, false, restFallback("malformed tree entry: missing path")
	}
	sha, ok := field(e, "sha").(string)
	if !ok {
		return entry, false, restFallback("malformed tree entry: missing sha")
	}
	mode, _ := field(e, "mode").(string)
	entry = TreeEntry{Path: path, OID: sha, Mode: restModes[mode]}
	// An unknown blob-like mode is a regular file.
	if mode == "160000" || (kind == "commit" && mode != "100644" && mode != "100755" && mode != "120000") {
		entry.Mode = Gitlink
	} else if n, ok := field(e, "size").(json.Number); ok {
		if size, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
			entry.Size = &size
		}
	}
	return entry, true, nil
}

// ReadBlobs holds every blob it returns in memory, which only the caller's
// selection bounds; Materialize is the way to fetch whole folders.
func (g *GithubRest) ReadBlobs(snapshot RepoSnapshot, oids []string) ([]Blob, error) {
	c, err := g.context(snapshot.CommitOID)
	if err != nil {
		return nil, err
	}
	// Started before the wait, so a queued caller gets no fresh budget.
	deadline, err := g.operationDeadline()
	if err != nil {
		return nil, err
	}
	return blobsOf(g.readBlobs(c, oids, deadline, ""))
}

// loadedBlob is a blob in memory, or in file when it was spooled to disk.
type loadedBlob struct {
	Blob
	file string
}

func blobsOf(loaded []loadedBlob, err error) ([]Blob, error) {
	if err != nil {
		return nil, err
	}
	blobs := make([]Blob, len(loaded))
	for i, b := range loaded {
		blobs[i] = b.Blob
	}
	return blobs, nil
}

// readBlobs returns each of oids once. With a spool directory, which needs a
// BlobStore, contents go to files there and stay out of memory.
func (g *GithubRest) readBlobs(c *repoContext, oids []string, deadline time.Time, spool string) ([]loadedBlob, error) {
	c.phase.Lock()
	defer c.phase.Unlock()
	// The wait may have consumed the whole budget.
	if _, err := remainingTimeout(deadline); err != nil {
		return nil, err
	}

	var out []loadedBlob
	var missing []string
	seen := map[string]bool{}
	c.mu.Lock()
	for _, oid := range oids {
		if seen[oid] {
			continue
		}
		seen[oid] = true
		b := loadedBlob{Blob: Blob{OID: oid}}
		var ok bool
		b.Bytes, ok = c.blobs[oid]
		if !ok && g.Blobs != nil {
			if spool != "" {
				b.file, ok = g.Blobs.spool(oid, spool)
			}
			if !ok {
				b.Bytes, ok = g.Blobs.Get(oid)
			}
		}
		if ok {
			out = append(out, b)
		} else {
			missing = append(missing, oid)
		}
	}
	if len(missing) == 0 {
		c.mu.Unlock()
		return out, nil
	}
	requests := uint64(len(missing))
	sizes := c.admission.blobSizes(missing)
	if remaining, ok := c.admission.remainingAt(time.Now()); ok {
		if requests > remaining {
			var size uint64
			for _, oid := range missing {
				size += sizes[oid]
			}
			c.mu.Unlock()
			return nil, restFallback(fmt.Sprintf(
				"blob admission needs %d requests and %d bytes, but only %d requests remain",
				requests, size, remaining))
		}
		// Reserved for the batch; the responses correct it below.
		c.admission.remaining = remaining - requests
	}
	c.mu.Unlock()

	workers := g.Concurrency
	if workers <= 0 {
		workers = DefaultConcurrency
	}
	var (
		wg       sync.WaitGroup
		next     atomic.Int64
		aborted  atomic.Bool
		mu       sync.Mutex // guards the three below
		fetched  []loadedBlob
		observed *rateReading
		failure  error
	)
	// A continuously fed pool: no batch barrier on the slowest blob.
	for range min(workers, len(missing)) {
		wg.Go(func() {
			for !aborted.Load() {
				i := int(next.Add(1)) - 1
				if i >= len(missing) {
					return
				}
				size, listed := sizes[missing[i]]
				weight := size
				if !listed {
					weight = g.flight.max / DefaultConcurrency
				}
				var blob loadedBlob
				var reading *rateReading
				release, err := g.flight.acquire(weight, deadline)
				if err == nil {
					if aborted.Load() { // while waiting
						release()
						return
					}
					blob, reading, err = g.fetchBlob(c, missing[i], size, spool, deadline)
					release()
				}
				mu.Lock()
				if reading != nil {
					observed = mergeReading(observed, *reading)
				}
				if err != nil {
					aborted.Store(true)
					if failure == nil {
						failure = err
					}
				} else {
					fetched = append(fetched, blob)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	// Kept before reporting any error: these blobs were paid for.
	for _, b := range fetched {
		g.keep(c, b)
	}
	// The tally must reflect what the server charged.
	if observed != nil {
		c.mu.Lock()
		c.admission.observe(observed.remaining, time.Unix(int64(observed.reset), 0))
		c.mu.Unlock()
	}
	if failure != nil {
		return nil, failure
	}
	return append(out, fetched...), nil
}

// keep puts a downloaded blob in the store, or in memory when there is none to
// take it.
func (g *GithubRest) keep(c *repoContext, b loadedBlob) {
	data := b.Bytes
	if g.Blobs != nil {
		if b.file == "" && g.Blobs.put(b.OID, data) || b.file != "" && g.Blobs.putFile(b.OID, b.file) {
			return
		}
	}
	if b.file != "" {
		var err error
		if data, err = os.ReadFile(b.file); err != nil {
			return
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.blobs[b.OID] = data
}

func (g *GithubRest) fetchBlob(c *repoContext, oid string, size uint64, spool string, deadline time.Time) (loadedBlob, *rateReading, error) {
	var none loadedBlob
	url := "https://" + c.apiHost + "/repos/" + c.owner + "/" + c.repo + "/git/blobs/" + oid
	res, err := g.execute(url, buildHeaders(c.token, c.hasToken, acceptRaw), deadline)
	if err != nil {
		return none, nil, err
	}
	defer res.Body.Close()
	var reading *rateReading
	remaining, hasRemaining := rateRemaining(res.Headers)
	if reset, ok := rateLimitReset(res.Headers); ok && hasRemaining {
		reading = &rateReading{reset, remaining}
	}
	if res.Status < 200 || res.Status >= 300 {
		return none, reading, restFallback(fmt.Sprintf("HTTP %d fetching blob %s", res.Status, oid))
	}
	body := &recordReader{r: res.Body}
	blob := loadedBlob{Blob: Blob{OID: oid}}
	if spool != "" {
		blob.file, err = spoolFile(spool, body)
	} else {
		blob.Bytes, err = readSized(body, size)
	}
	switch {
	case body.err != nil:
		return none, nil, restFallback("transport error: " + body.err.Error())
	case err != nil: // only the spool file can fail here
		return none, reading, errSpool
	}
	return blob, reading, nil
}

// readSized is io.ReadAll without the doubling when the length is listed.
func readSized(r io.Reader, size uint64) ([]byte, error) {
	if size == 0 || size > blobStoreMaxBytes {
		return io.ReadAll(r)
	}
	buf := bytes.NewBuffer(make([]byte, 0, size+bytes.MinRead))
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}

func (g *GithubRest) ReadTreeAndBlobs(snapshot RepoSnapshot, selectOIDs func(RepoTree) []string) (RepoTree, []Blob, error) {
	var none RepoTree
	deadline, err := g.operationDeadline()
	if err != nil {
		return none, nil, err
	}
	tree, err := g.readTree(snapshot, deadline)
	if err != nil {
		return none, nil, err
	}
	c, err := g.context(snapshot.CommitOID)
	if err != nil {
		return none, nil, err
	}
	blobs, err := blobsOf(g.readBlobs(c, selectOIDs(tree), deadline, ""))
	if err != nil {
		return none, nil, err
	}
	return tree, blobs, nil
}

func (g *GithubRest) Materialize(snapshot RepoSnapshot, paths []string, dest string) error {
	deadline, err := g.operationDeadline()
	if err != nil {
		return err
	}
	tree, err := g.readTree(snapshot, deadline)
	if err != nil {
		return err
	}
	c, err := g.context(snapshot.CommitOID)
	if err != nil {
		return err
	}
	var spool string
	if g.Blobs != nil {
		// Rust needs no temp dir here, so without one blobs stay in memory.
		if dir, err := tempDir(); err == nil {
			spool = dir
			defer os.RemoveAll(dir)
		}
	}
	return stageSelected(tree, paths, dest, func(oids []string) (map[string]blobSource, error) {
		// Checked here and not in ReadBlobs: listing reads blobs too, and a
		// decline there is a clean error, not a re-fetch over git.
		if g.Blobs != nil {
			toDownload := map[string]bool{}
			c.mu.Lock()
			for _, oid := range oids {
				if _, ok := c.blobs[oid]; !ok && !g.Blobs.Contains(oid) {
					toDownload[oid] = true
				}
			}
			c.mu.Unlock()
			if len(toDownload) > MaxRestBlobs {
				return nil, restFallback(fmt.Sprintf("%s: %d blobs > %d", BulkHandoff, len(toDownload), MaxRestBlobs))
			}
		}
		loaded, err := g.readBlobs(c, oids, deadline, spool)
		if err == errSpool { // the temp dir's disk is full, say
			os.RemoveAll(spool)
			loaded, err = g.readBlobs(c, oids, deadline, "")
		}
		sources := make(map[string]blobSource, len(loaded))
		for _, b := range loaded {
			sources[b.OID] = blobSource{data: b.Bytes, file: b.file}
		}
		return sources, err
	})
}

var (
	_ RepoFetchBackend = (*GitShallow)(nil)
	_ RepoFetchBackend = (*GithubRest)(nil)
)
