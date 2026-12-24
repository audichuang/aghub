package git

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	commitOID     = "1111111111111111111111111111111111111111"
	treeOID       = "2222222222222222222222222222222222222222"
	musicSkillOID = "3333333333333333333333333333333333333333"
	musicRunOID   = "4444444444444444444444444444444444444444"
	musicLinkOID  = "5555555555555555555555555555555555555555"
	otherSkillOID = "6666666666666666666666666666666666666666"
	otherBigOID   = "7777777777777777777777777777777777777777"
	readmeOID     = "8888888888888888888888888888888888888888"
)

type responder func(HTTPRequest) (HTTPResponse, error)

// fakeTransport records every request, then delegates.
type fakeTransport struct {
	respond responder
	mu      sync.Mutex
	log     []HTTPRequest
}

func (f *fakeTransport) Execute(r HTTPRequest) (HTTPResponse, error) {
	f.mu.Lock()
	f.log = append(f.log, r)
	f.mu.Unlock()
	return f.respond(r)
}

func (f *fakeTransport) requests() []HTTPRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.log)
}

func (f *fakeTransport) count(match string) (n int) {
	for _, r := range f.requests() {
		if strings.Contains(r.URL, match) {
			n++
		}
	}
	return n
}

func backendWith(r responder) (*GithubRest, *fakeTransport) {
	f := &fakeTransport{respond: r}
	return NewGithubRest(f), f
}

func reply(status int, body string, headers ...string) (HTTPResponse, error) {
	h := http.Header{}
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return HTTPResponse{Status: status, Headers: h, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func bodyOf(res HTTPResponse) string {
	defer res.Body.Close()
	return string(must(io.ReadAll(res.Body)))
}

func requestedBlob(url string) (string, bool) {
	_, oid, ok := strings.Cut(url, "/git/blobs/")
	return oid, ok
}

func commitJSON() string {
	return `{"sha":"` + commitOID + `","commit":{"tree":{"sha":"` + treeOID + `"},"committer":{"date":"2026-07-17T00:00:00Z"}}}`
}

func treeJSONOf(entries ...string) string {
	return `{"sha":"` + treeOID + `","truncated":false,"tree":[` + strings.Join(entries, ",") + `]}`
}

func entryJSON(path, mode, oid string, size int) string {
	kind := "blob"
	if mode == "040000" {
		kind = "tree"
	}
	return `{"path":"` + path + `","mode":"` + mode + `","type":"` + kind + `","sha":"` + oid + `","size":` + strconv.Itoa(size) + `}`
}

var cannedLink = entryJSON("skills/music/link.md", "120000", musicLinkOID, 8)

// cannedTree has no link where one cannot be written.
var cannedTree = func() string {
	tree := fullTree
	if !canLink {
		tree = strings.Replace(tree, cannedLink+",", "", 1)
	}
	return tree
}()

var fullTree = treeJSONOf(
	entryJSON("README.md", "100644", readmeOID, 10),
	entryJSON("skills", "040000", "deadbeef00000000000000000000000000000001", 0),
	entryJSON("skills/music/SKILL.md", "100644", musicSkillOID, 60),
	entryJSON("skills/music/scripts/run.sh", "100755", musicRunOID, 18),
	cannedLink,
	entryJSON("skills/other/SKILL.md", "100644", otherSkillOID, 40),
	entryJSON("skills/other/big.bin", "100644", otherBigOID, 52428800),
)

var cannedBlobs = map[string]string{
	musicSkillOID: skillBody, musicRunOID: "#!/bin/sh\necho hi\n", musicLinkOID: "SKILL.md",
	otherSkillOID: "other skill", otherBigOID: "xxxx", readmeOID: "readme",
}

func happy(r HTTPRequest) (HTTPResponse, error) {
	if oid, ok := requestedBlob(r.URL); ok {
		if b, found := cannedBlobs[oid]; found {
			return reply(200, b)
		}
		return reply(404, "")
	}
	switch {
	case strings.Contains(r.URL, "/git/trees/"):
		return reply(200, cannedTree)
	case strings.Contains(r.URL, "/commits/"):
		return reply(200, commitJSON())
	}
	return reply(404, "")
}

var githubRef = SourceRef{URL: "https://github.com/acme/skills.git", Ref: new("main")}

func wantFallback(t *testing.T, err error) {
	t.Helper()
	if !IsRestFallback(err) {
		t.Fatalf("want a REST fallback, got %v", err)
	}
}

func TestRestFetchesOnlyTheSelectedSkill(t *testing.T) {
	g, f := backendWith(happy)
	snap := must(g.Resolve(githubRef, nil))
	if snap != (RepoSnapshot{commitOID, treeOID, "2026-07-17T00:00:00Z"}) {
		t.Fatal(snap)
	}
	dest := filepath.Join(t.TempDir(), "staged")
	check(t, g.Materialize(snap, []string{"skills/music"}, dest))

	var blobs []string
	for _, r := range f.requests() {
		if oid, ok := requestedBlob(r.URL); ok {
			blobs = append(blobs, oid)
		}
		if strings.HasSuffix(r.URL, "/commits") || strings.Contains(r.URL, "/git/commits/") {
			t.Error("history requested", r.URL)
		}
	}
	slices.Sort(blobs)
	want := []string{musicSkillOID, musicRunOID}
	files := []string{"skills/music/SKILL.md", "skills/music/scripts/run.sh"}
	if canLink {
		want, files = append(want, musicLinkOID), append(files, "skills/music/link.md")
	}
	if !slices.Equal(blobs, want) {
		t.Error(blobs)
	}
	if got := f.requests()[0].URL; got != "https://api.github.com/repos/acme/skills/commits/main" {
		t.Error(got)
	}
	if f.count("/commits/") != 1 {
		t.Error("exactly one tip resolve")
	}
	for _, p := range files {
		if _, err := os.Lstat(dest + "/" + p); err != nil {
			t.Error(err)
		}
	}
	for _, p := range []string{"skills/other", "README.md"} {
		if _, err := os.Lstat(dest + "/" + p); err == nil {
			t.Error("unselected", p)
		}
	}
}

func TestRestTokenFirst(t *testing.T) {
	g, f := backendWith(happy)
	must(g.Resolve(githubRef, &Credentials{"x-access-token", "ghp_TESTTOKEN"}))
	h := f.requests()[0].Headers
	if h.Get("Authorization") != "Bearer ghp_TESTTOKEN" || h.Get("User-Agent") != "aghub" ||
		h.Get("X-GitHub-Api-Version") != "2022-11-28" || h.Get("Accept") != "application/vnd.github+json" {
		t.Error(h)
	}
	g, f = backendWith(happy)
	must(g.Resolve(githubRef, nil))
	if f.requests()[0].Headers.Get("Authorization") != "" {
		t.Error("no token, no header")
	}
}

func TestRestSecondIdentityOnOneCommitIsDeclined(t *testing.T) {
	g, f := backendWith(happy)
	snap := must(g.Resolve(githubRef, nil))
	fork := SourceRef{URL: "https://github.com/forkco/skills.git", Ref: new("main")}
	_, err := g.Resolve(fork, &Credentials{"x-access-token", "ghp_FORKTOKEN"})
	wantFallback(t, err)
	must(g.ReadTree(snap))
	last := f.requests()[len(f.requests())-1]
	if !strings.Contains(last.URL, "/repos/acme/skills/") || last.Headers.Get("Authorization") != "" {
		t.Error("the first snapshot keeps its own context", last.URL)
	}
}

func TestRestFallbacks(t *testing.T) {
	for name, r := range map[string]responder{
		"403":       func(HTTPRequest) (HTTPResponse, error) { return reply(403, "", "x-ratelimit-remaining", "0") },
		"401":       func(HTTPRequest) (HTTPResponse, error) { return reply(401, "") },
		"malformed": func(HTTPRequest) (HTTPResponse, error) { return reply(200, "this is not json") },
		"network": func(HTTPRequest) (HTTPResponse, error) {
			return HTTPResponse{}, cloneFailed("connection refused")
		},
		"no sha": func(HTTPRequest) (HTTPResponse, error) { return reply(200, `{"sha":1}`) },
	} {
		g, _ := backendWith(r)
		if _, err := g.Resolve(githubRef, nil); !IsRestFallback(err) {
			t.Error(name, err)
		}
	}
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if strings.Contains(r.URL, "/git/trees/") {
			return reply(200, `{"truncated":true,"tree":[]}`)
		}
		return happy(r)
	})
	_, err := g.ReadTree(must(g.Resolve(githubRef, nil)))
	wantFallback(t, err)
	if err.Error() != "GitHub REST unavailable, fall back to git: tree truncated" {
		t.Error(err)
	}
}

func TestRestHostGate(t *testing.T) {
	for host, want := range map[string]string{
		"github.com": "api.github.com", "GitHub.com": "api.github.com", "github.com.": "api.github.com",
		"www.github.com": "", "codeload.github.com": "", "api.github.com": "", "github.example.com": "",
		"evilgithub.com": "", "gitlab.com": "",
	} {
		if got := GithubAPIHost(host); got != want {
			t.Error(host, got)
		}
	}
	g, f := backendWith(happy)
	_, err := g.Resolve(SourceRef{URL: "https://gitlab.com/acme/skills.git", Ref: new("main")}, nil)
	wantFallback(t, err)
	if len(f.requests()) != 0 {
		t.Error("rejected before any request")
	}
}

func TestRestDeadline(t *testing.T) {
	g, f := backendWith(happy)
	g.Deadline = time.Now().Add(-time.Second)
	_, err := g.Resolve(githubRef, nil)
	wantFallback(t, err)
	if len(f.requests()) != 0 {
		t.Error("no request past the deadline")
	}
}

func TestRestTreeAndBlobsShareOneDeadline(t *testing.T) {
	var checked atomic.Bool
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if strings.Contains(r.URL, "/git/trees/") {
			time.Sleep(100 * time.Millisecond)
		}
		if _, ok := requestedBlob(r.URL); ok {
			if r.Timeout <= 0 || r.Timeout >= 250*time.Millisecond {
				t.Error("blob phase reset the deadline", r.Timeout)
			}
			checked.Store(true)
		}
		return happy(r)
	})
	g.Timeout = 300 * time.Millisecond
	check(t, g.Materialize(must(g.Resolve(githubRef, nil)), []string{"skills/music"}, t.TempDir()))
	if !checked.Load() {
		t.Error("no blob request")
	}
}

func TestRestEscapingSymlinkIsAHardError(t *testing.T) {
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if _, ok := requestedBlob(r.URL); ok {
			return reply(200, "../../../../etc/passwd")
		}
		if strings.Contains(r.URL, "/git/trees/") {
			return reply(200, treeJSONOf(entryJSON("skills/evil/link", "120000", musicLinkOID, 20)))
		}
		return happy(r)
	})
	err := g.Materialize(must(g.Resolve(githubRef, nil)), []string{"skills/evil"}, t.TempDir())
	if err == nil || IsRestFallback(err) ||
		err.Error() != "Git clone failed: Staging materialize failed: symlink target escapes its selected root: skills/evil/link" {
		t.Error(err)
	}
}

func TestRestLinkIsWrittenOrRefused(t *testing.T) {
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if strings.Contains(r.URL, "/git/trees/") {
			return reply(200, fullTree)
		}
		return happy(r)
	})
	dest := filepath.Join(t.TempDir(), "staged")
	err := g.Materialize(must(g.Resolve(githubRef, nil)), []string{"skills/music"}, dest)
	if !canLink {
		if err == nil || IsRestFallback(err) ||
			err.Error() != "Git clone failed: Staging materialize failed: "+linkRefused+"skills/music/link.md" {
			t.Error(err)
		}
		return
	}
	check(t, err)
	if got := must(os.Readlink(dest + "/skills/music/link.md")); got != "SKILL.md" {
		t.Error(got)
	}
}

func TestRestRequestBudget(t *testing.T) {
	const shared, support = "abababababababababababababababababababab", "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd"
	g, f := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if strings.Contains(r.URL, "/git/trees/") {
			return reply(200, treeJSONOf(
				entryJSON("skills/music/SKILL.md", "100644", shared, 10),
				entryJSON("skills/music/copy.md", "100644", shared, 10),
				entryJSON("skills/music/support.md", "100644", support, 20),
			), "x-ratelimit-remaining", "1")
		}
		return happy(r)
	})
	err := g.Materialize(must(g.Resolve(githubRef, nil)), []string{"skills/music"}, t.TempDir())
	wantFallback(t, err)
	want := "blob admission needs 2 requests and 30 bytes, but only 1 requests remain"
	if !strings.HasSuffix(err.Error(), want) || f.count("/git/blobs/") != 0 {
		t.Error(err)
	}
}

func TestRestTreeFetchedOnceAndKeptAcrossResolves(t *testing.T) {
	g, f := backendWith(happy)
	snap := must(g.Resolve(githubRef, nil))
	tmp := t.TempDir()
	must(g.ReadTree(snap))
	check(t, g.Materialize(snap, []string{"skills/music"}, tmp+"/a"))
	check(t, g.Materialize(snap, []string{"skills/other"}, tmp+"/b"))
	again := must(g.Resolve(SourceRef{URL: githubRef.URL}, nil))
	must(g.ReadTree(again))
	if f.count("/git/trees/") != 1 || again.CommitOID != snap.CommitOID {
		t.Error("an immutable tree costs one call")
	}
	if got := f.requests()[len(f.requests())-1].URL; !strings.HasSuffix(got, "/commits/HEAD") {
		t.Error(got)
	}
}

func manyBlobs(n int) (oids []string, tree string) {
	var entries []string
	for i := range n {
		oid := blobOID([]byte("body" + strconv.Itoa(i)))
		oids = append(oids, oid)
		entries = append(entries, entryJSON("skills/many/f"+strconv.Itoa(i)+".md", "100644", oid, 5))
	}
	return oids, treeJSONOf(entries...)
}

func TestRestSlowBlobDoesNotStallTheQueue(t *testing.T) {
	const concurrency, n = 4, 12
	_, tree := manyBlobs(n)
	var started, observed atomic.Int64
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if _, ok := requestedBlob(r.URL); ok {
			if started.Add(1) == 1 {
				stop := time.Now().Add(2 * time.Second)
				for started.Load() <= concurrency && time.Now().Before(stop) {
					time.Sleep(2 * time.Millisecond)
				}
				observed.Store(started.Load())
			}
			return reply(200, "body")
		}
		if strings.Contains(r.URL, "/git/trees/") {
			return reply(200, tree)
		}
		return happy(r)
	})
	g.Concurrency = concurrency
	dest := t.TempDir()
	check(t, g.Materialize(must(g.Resolve(githubRef, nil)), []string{"skills/many"}, dest))
	if observed.Load() <= concurrency {
		t.Error("the pool is barriered", observed.Load())
	}
}

// Past MaxRestBlobs a backend with a blob store hands the bulk to git; blobs
// already stored do not count.
func TestRestBulkHandoffAndBlobStore(t *testing.T) {
	oids, tree := manyBlobs(MaxRestBlobs + 1)
	respond := func(r HTTPRequest) (HTTPResponse, error) {
		if oid, ok := requestedBlob(r.URL); ok {
			return reply(200, "body"+strconv.Itoa(slices.Index(oids, oid)))
		}
		if strings.Contains(r.URL, "/git/trees/") {
			return reply(200, tree)
		}
		return happy(r)
	}
	store := NewBlobStore(t.TempDir())
	g, f := backendWith(respond)
	g.Blobs = store
	snap := must(g.Resolve(githubRef, nil))
	err := g.Materialize(snap, []string{""}, t.TempDir())
	wantFallback(t, err)
	if !strings.HasSuffix(err.Error(), "bulk download handed to git: 101 blobs > 100") || f.count("/git/blobs/") != 0 {
		t.Fatal(err)
	}
	must(g.ReadBlobs(snap, oids[:2])) // listing is never handed off
	g, f = backendWith(respond)
	g.Blobs = store
	check(t, g.Materialize(must(g.Resolve(githubRef, nil)), []string{""}, t.TempDir()))
	if got := f.count("/git/blobs/"); got != MaxRestBlobs-1 {
		t.Error("stored blobs served from disk", got)
	}
}

func TestRestETag(t *testing.T) {
	store := NewETagStore(t.TempDir())
	respond := func(r HTTPRequest) (HTTPResponse, error) {
		if r.Headers.Get("If-None-Match") == `"c"` {
			return reply(304, "")
		}
		return reply(200, commitJSON(), "etag", `"c"`)
	}
	for range 2 {
		g, _ := backendWith(respond)
		g.ETags = store
		if snap := must(g.Resolve(githubRef, nil)); snap.CommitOID != commitOID {
			t.Fatal(snap)
		}
	}
}

func TestRestFailedBatchKeepsPaidBlobs(t *testing.T) {
	g, f := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if oid, _ := requestedBlob(r.URL); oid == musicRunOID {
			return reply(500, "")
		}
		return happy(r)
	})
	g.Concurrency = 1
	snap := must(g.Resolve(githubRef, nil))
	err := g.Materialize(snap, []string{"skills/music"}, t.TempDir())
	wantFallback(t, err)
	before := len(f.requests())
	blobs := must(g.ReadBlobs(snap, []string{musicSkillOID}))
	if string(blobs[0].Bytes) != skillBody || len(f.requests()) != before {
		t.Error("must be served from cache")
	}
}

func TestRestAbortedBatchReconcilesTheTally(t *testing.T) {
	reset := strconv.FormatInt(time.Now().Unix()+3600, 10)
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		res, err := happy(r)
		if oid, _ := requestedBlob(r.URL); oid == musicRunOID {
			res.Status = 500
		}
		// 3 is the batch size: an unreconciled reservation drains to 0.
		res.Headers.Set("x-ratelimit-remaining", "3")
		res.Headers.Set("x-ratelimit-reset", reset)
		return res, err
	})
	g.Concurrency = 1
	snap := must(g.Resolve(githubRef, nil))
	if err := g.Materialize(snap, []string{"skills/music"}, t.TempDir()); err == nil {
		t.Fatal("a 500 must fail")
	}
	if _, err := g.ReadBlobs(snap, []string{musicLinkOID}); err != nil {
		t.Error("the tally must follow the server:", err)
	}
}

func TestRestMaterializeMatchesClone(t *testing.T) {
	origin := buildOrigin(t, canLink)
	ground := checkoutOf(t, origin)
	tree := must(walkTree(origin+"/.git", gitT(t, origin, "rev-parse", "HEAD^{tree}")))
	var entries, oids []string
	modes := map[StagedEntryMode]string{Regular: "100644", Executable: "100755", Symlink: "120000"}
	for _, e := range tree.Entries {
		entries = append(entries, entryJSON(e.Path, modes[e.Mode], e.OID, 0))
		oids = append(oids, e.OID)
	}
	objects := must(catFile(origin+"/.git", oids, true))
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if oid, ok := requestedBlob(r.URL); ok {
			return reply(200, string(objects[oid].data))
		}
		if strings.Contains(r.URL, "/git/trees/") {
			return reply(200, treeJSONOf(entries...))
		}
		return happy(r)
	})
	dest := filepath.Join(t.TempDir(), "staged")
	check(t, g.Materialize(must(g.Resolve(githubRef, nil)), []string{"skills/music"}, dest))
	sameTree(t, dest+"/skills/music", ground+"/skills/music")
}

// ─── Rate-limit ledger ───

func TestAdmissionWindow(t *testing.T) {
	now := time.Now()
	var a blobAdmission
	a.observe(1, now.Add(time.Hour))
	if n, ok := a.remainingAt(now.Add(10 * time.Minute)); !ok || n != 1 {
		t.Error("authoritative for its whole window")
	}
	a.observe(0, now.Add(time.Minute))
	if _, ok := a.remainingAt(now.Add(59 * time.Second)); !ok {
		t.Error("still inside")
	}
	for _, s := range []time.Duration{60, 61} {
		if _, ok := a.remainingAt(now.Add(s * time.Second)); ok {
			t.Error("the reset instant belongs to the next window")
		}
	}
}

func TestMergeReading(t *testing.T) {
	for _, c := range []struct {
		in   []rateReading
		want rateReading
	}{
		{[]rateReading{{1000, 0}, {4600, 4999}}, rateReading{4600, 4999}},
		{[]rateReading{{1000, 40}, {1000, 12}, {1000, 27}}, rateReading{1000, 12}},
		{[]rateReading{{4600, 4999}, {1000, 0}}, rateReading{4600, 4999}},
	} {
		var cur *rateReading
		for _, r := range c.in {
			cur = mergeReading(cur, r)
		}
		if *cur != c.want {
			t.Error(*cur, c.want)
		}
	}
	h := http.Header{}
	h.Set("x-ratelimit-reset", "18446744073709551615")
	if _, ok := rateLimitReset(h); ok {
		t.Error("unrepresentable reset")
	}
}

func TestBatchHoldsThePhase(t *testing.T) {
	var ctx *repoContext
	var held atomic.Bool
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if _, ok := requestedBlob(r.URL); ok {
			if ctx.phase.TryLock() {
				ctx.phase.Unlock()
			} else {
				held.Store(true)
			}
		}
		return happy(r)
	})
	snap := must(g.Resolve(githubRef, nil))
	ctx = must(g.context(snap.CommitOID))
	must(g.ReadBlobs(snap, []string{musicSkillOID}))
	if !held.Load() {
		t.Error("the phase was free while a blob request was in flight")
	}
}

// ─── Production transport ───

func TestTransportGzipAndSharedPool(t *testing.T) {
	var conns atomic.Int64
	var encoding atomic.Value
	gzipBody := []byte{
		0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02, 0xff, 0xab, 0x56,
		0x4a, 0xaf, 0xca, 0x2c, 0x50, 0xb2, 0x52, 0xca, 0xcf, 0x56, 0xaa, 0x05,
		0x00, 0x68, 0x08, 0x54, 0x8a, 0x0d, 0x00, 0x00, 0x00,
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encoding.Store(r.Header.Get("Accept-Encoding"))
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(gzipBody)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	for range 2 {
		res, err := NewHTTPTransport().Execute(HTTPRequest{URL: srv.URL, Timeout: 5 * time.Second})
		check(t, err)
		if bodyOf(res) != `{"gzip":"ok"}` {
			t.Error(bodyOf(res))
		}
	}
	if encoding.Load() != "gzip" || conns.Load() != 1 {
		t.Error(encoding.Load(), conns.Load())
	}
}

func TestTransportDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	start := time.Now()
	_, err := NewHTTPTransport().Execute(HTTPRequest{URL: srv.URL, Timeout: 120 * time.Millisecond})
	wantFallback(t, err)
	if elapsed := time.Since(start); elapsed > 700*time.Millisecond && runtime.GOOS != "windows" {
		t.Error("exceeded its deadline", elapsed)
	}
}

func TestTransportDropsTokenOnCrossHostRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "auth="+r.Header.Get("Authorization"))
	}))
	defer target.Close()
	srv := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer srv.Close()
	res, err := NewHTTPTransport().Execute(HTTPRequest{URL: srv.URL, Headers: buildHeaders("SECRET", true, acceptRaw)})
	check(t, err)
	if bodyOf(res) != "auth=" {
		t.Error(bodyOf(res))
	}
}

func TestRedirectKeepsTokenOnlyWithinOneOrigin(t *testing.T) {
	for _, c := range []struct {
		previous, next string
		keep           bool
	}{
		{"https://api.github.com/x", "https://api.github.com/y", true},
		{"https://api.github.com/x", "https://api.github.com:443/y", true},
		{"https://api.github.com/x", "http://api.github.com/x", false},
		{"https://api.github.com/x", "http://api.github.com:443/x", false},
		{"https://api.github.com/x", "https://api.github.com:444/x", false},
		{"https://api.github.com/x", "https://codeload.github.com/x", false},
	} {
		previous := must(http.NewRequest("GET", c.previous, nil))
		next := must(http.NewRequest("GET", c.next, nil))
		previous.Header.Set("Authorization", "Bearer SECRET")
		next.Header.Set("Authorization", "Bearer SECRET")
		check(t, sharedClient.CheckRedirect(next, []*http.Request{previous}))
		if keep := next.Header.Get("Authorization") != ""; keep != c.keep {
			t.Errorf("%s -> %s: kept %v", c.previous, c.next, keep)
		}
	}
}

func TestTransportNeverRestoresADroppedToken(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/end" {
			http.Redirect(w, r, "/end", http.StatusFound)
			return
		}
		io.WriteString(w, "auth="+r.Header.Get("Authorization"))
	}))
	defer target.Close()
	srv := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer srv.Close()
	res, err := NewHTTPTransport().Execute(HTTPRequest{URL: srv.URL, Headers: buildHeaders("SECRET", true, acceptRaw)})
	check(t, err)
	if bodyOf(res) != "auth=" {
		t.Error(bodyOf(res))
	}
}
