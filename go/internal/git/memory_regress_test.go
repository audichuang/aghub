package git

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

// privateTemp points os.TempDir at an empty directory and returns a check that
// nothing was left in it.
func privateTemp(t *testing.T) func() {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, dir)
	}
	return func() {
		t.Helper()
		for _, e := range must(os.ReadDir(dir)) {
			t.Error("left in the temp dir:", e.Name())
		}
	}
}

func TestMemoryDoesNotGrowWithSources(t *testing.T) {
	// A blob far smaller than the real 50 MB keeps disk writes down and is still
	// thirteen times over the margin if it is retained.
	h := newMemHub(t, memTreeBytes, 8<<20)
	root := t.TempDir()
	run := func(from, n int) (uint64, uint64) {
		g := h.backend(root)
		defer runtime.KeepAlive(g)
		return peakHeap(func() {
			for i := range n {
				h.source(t, g, from+i)
			}
		})
	}
	run(100, 1) // fill the blob store, so every measured source takes the same path
	one, oneTotal := run(0, 1)
	before := h.reqs.Load()
	conns := h.conns.Load()
	many, _ := run(1, 13)
	t.Logf("peak live: 1 source %d MB (%d MB allocated), 13 sources %d MB", one>>20, oneTotal>>20, many>>20)
	for _, peak := range []uint64{one, many} {
		if peak > 40<<20 {
			t.Errorf("peak live heap %d MB, want at most 40", peak>>20)
		}
	}
	if many > one+10<<20 {
		t.Errorf("peak grew with the sources: %d MB for 1, %d MB for 13", one>>20, many>>20)
	}
	// Commit and tree; every blob is in the store.
	if got := h.reqs.Load() - before; got != 13*2 {
		t.Errorf("%d requests for 13 sources", got)
	}
	if got := h.conns.Load() - conns; got > 2 {
		t.Errorf("%d new connections for sequential requests", got)
	}
}

// Blob contents go to disk, so neither their number nor their size shows up in
// the heap or in the allocation total.
func TestColdMaterializeStreamsBlobs(t *testing.T) {
	h := newMemHub(t, 64<<10, memBigBlob)
	g := h.backend(t.TempDir())
	clean := privateTemp(t)
	peak, total := peakHeap(func() { h.source(t, g, 0) })
	clean()
	t.Logf("peak live %d MB, %d MB allocated, %d connections", peak>>20, total>>20, h.conns.Load())
	if peak > 16<<20 || total > 32<<20 {
		t.Errorf("a 50 MB blob and 99 small ones: peak %d MB, allocated %d MB", peak>>20, total>>20)
	}
	if got := h.conns.Load(); got > 2*DefaultConcurrency {
		t.Errorf("%d connections for %d blobs: they are not reused", got, memSmall+1)
	}
}

func TestGitMaterializeStreamsObjects(t *testing.T) {
	origin := memRepo(t, 5, memBigBlob)
	clean := privateTemp(t)
	g := NewGitShallow(0)
	peak, total := peakHeap(func() { shallowSource(t, g, origin) })
	check(t, g.Close())
	clean()
	if peak > 16<<20 || total > 32<<20 {
		t.Errorf("peak %d MB, allocated %d MB", peak>>20, total>>20)
	}
}

// openFiles is -1 where /dev/fd does not exist.
func openFiles() int {
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		return -1
	}
	return len(entries)
}

// settled drops pooled connections and waits for goroutines and descriptors to
// come back down to the limits.
func settled(goroutines, files int) (int, int) {
	deadline := time.Now().Add(3 * time.Second)
	for {
		sharedClient.CloseIdleConnections()
		g, f := runtime.NumGoroutine(), openFiles()
		if (g <= goroutines && f <= files) || time.Now().After(deadline) {
			return g, f
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func liveHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestRepeatedRunsStayFlat(t *testing.T) {
	h := newMemHub(t, 1<<20, 1<<20)
	origin := memRepo(t, 5, 1<<20)
	root := t.TempDir()
	clean := privateTemp(t)
	rest, shallow := h.backend(root), NewGitShallow(0)
	defer shallow.Close()
	// Each run sees a new commit, as repeated update checks do.
	run := func(i int) {
		h.source(t, rest, i)
		shallowSource(t, shallow, origin)
		clean()
	}
	run(0)
	run(1)
	goroutines, files := settled(0, -1)
	heap := liveHeap()
	for i := 2; i < 22; i++ {
		run(i)
	}
	g, f := settled(goroutines, files)
	if g > goroutines {
		t.Errorf("goroutines grew from %d to %d", goroutines, g)
	}
	if f > files {
		t.Errorf("open files grew from %d to %d", files, f)
	}
	if now := liveHeap(); now > heap+2<<20 {
		t.Errorf("live heap grew from %d KB to %d KB over 20 runs", heap>>10, now>>10)
	}
	runtime.KeepAlive(rest)
}

func TestReleaseWaitsForEveryResolve(t *testing.T) {
	g, _ := backendWith(happy)
	a := must(g.Resolve(githubRef, nil))
	b := must(g.Resolve(githubRef, nil))
	g.Release(a)
	must(g.ReadTree(b))
	g.Release(b)
	if _, err := g.ReadTree(b); err == nil {
		t.Error("still held")
	}
	g.Release(b) // releasing twice is harmless

	origin := buildOrigin(t, canLink)
	clean := privateTemp(t)
	s := NewGitShallow(0)
	ref := SourceRef{URL: fileURL(origin), Ref: new("main")}
	a = must(s.Resolve(ref, nil))
	b = must(s.Resolve(ref, nil))
	s.Release(a)
	check(t, s.Materialize(b, []string{""}, filepath.Join(t.TempDir(), "d")))
	s.Release(b)
	if _, err := s.ReadBlobs(b, nil); err == nil {
		t.Error("still held")
	}
	clean()
}

// failingBlobs answers each blob request with a response of its own: the blobs
// are fetched concurrently.
func failingBlobs(fail func() (HTTPResponse, error)) responder {
	return func(r HTTPRequest) (HTTPResponse, error) {
		if _, ok := requestedBlob(r.URL); ok {
			return fail()
		}
		return happy(r)
	}
}

func TestNoTempLeftAfterFailure(t *testing.T) {
	origin := buildOrigin(t, canLink)
	clean := privateTemp(t)
	cutBody := func() (HTTPResponse, error) {
		cut := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("operation was canceled")))
		return HTTPResponse{Status: 200, Headers: http.Header{}, Body: io.NopCloser(cut)}, nil
	}
	for name, c := range map[string]struct {
		respond responder
		timeout time.Duration
	}{
		"status": {failingBlobs(func() (HTTPResponse, error) { return reply(500, "") }), 0},
		"body":   {failingBlobs(cutBody), 0},
		"deadline": {func(r HTTPRequest) (HTTPResponse, error) {
			time.Sleep(30 * time.Millisecond)
			return happy(r)
		}, 20 * time.Millisecond},
	} {
		g, _ := backendWith(c.respond)
		root := t.TempDir()
		g.Blobs = NewBlobStore(root)
		g.Timeout = c.timeout
		snap := must(g.Resolve(githubRef, nil))
		if err := g.Materialize(snap, []string{"skills/music"}, t.TempDir()+"/d"); !IsRestFallback(err) {
			t.Error(name, err)
		}
		check(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(d.Name(), ".tmp") {
				t.Error(name, "left", p)
			}
			return err
		}))
		clean()
	}

	// Staging fails on a destination that already holds an entry.
	s := NewGitShallow(0)
	snap := must(s.Resolve(SourceRef{URL: fileURL(origin), Ref: new("main")}, nil))
	dest := t.TempDir()
	writeT(t, dest+"/UNRELATED.txt", "mine")
	if err := s.Materialize(snap, []string{""}, dest); err == nil {
		t.Error("collision not reported")
	}
	check(t, s.Close())
	clean()
}

// A tree body cut off mid-stream must not become a cache entry: a later 304
// would serve the fragment forever.
func TestCutBodyIsNotCached(t *testing.T) {
	root := t.TempDir()
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		if strings.Contains(r.URL, "/git/trees/") {
			h := http.Header{}
			h.Set("ETag", `"t"`)
			cut := io.MultiReader(strings.NewReader(cannedTree[:100]), iotest.ErrReader(errors.New("reset")))
			return HTTPResponse{Status: 200, Headers: h, Body: io.NopCloser(cut)}, nil
		}
		return happy(r)
	})
	g.ETags = NewETagStore(root)
	snap := must(g.Resolve(githubRef, nil))
	_, err := g.ReadTree(snap)
	if err == nil || !strings.Contains(err.Error(), "transport error") {
		t.Fatal(err)
	}
	check(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			t.Error("cached", p)
		}
		return err
	}))
}

// A server that returns other bytes than the oid names is staged as before, and
// not downloaded twice.
func TestUnstorableBlobIsKeptForTheSession(t *testing.T) {
	g, f := backendWith(happy) // the canned bytes do not hash to the canned oids
	g.Blobs = NewBlobStore(t.TempDir())
	snap := must(g.Resolve(githubRef, nil))
	for range 2 {
		dest := filepath.Join(t.TempDir(), "d")
		check(t, g.Materialize(snap, []string{"skills/other"}, dest))
		if got := must(os.ReadFile(dest + "/skills/other/SKILL.md")); string(got) != "other skill" {
			t.Error(string(got))
		}
	}
	if n := f.count("/git/blobs/"); n != 2 {
		t.Error(n, "blob requests")
	}
}

// Entries written by the streaming paths are swept like any other.
func TestStoresStayUnderTheirCaps(t *testing.T) {
	h := newMemHub(t, 64<<10, 1<<20)
	root := t.TempDir()
	h.source(t, h.backend(root), 0)
	size := func(dir string) (total uint64) {
		check(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				total += uint64(must(d.Info()).Size())
				age(t, p, time.Hour)
			}
			return err
		}))
		return total
	}
	blobs, etags := filepath.Join(root, "github-blobs"), filepath.Join(root, "github-etags")
	size(blobs)
	size(etags)
	// The next process: its first write, by either streaming path, trims.
	g := h.backend(root)
	g.Blobs.cap.max, g.ETags.cap.max = 512<<10, 32<<10
	src := filepath.Join(t.TempDir(), "new")
	writeT(t, src, "hello\n")
	if !g.Blobs.putFile(helloOID, src) {
		t.Fatal("not stored")
	}
	entry := g.ETags.create("https://h/a", `"a"`)
	_, _ = io.WriteString(entry, "body")
	g.ETags.commit(entry)
	if n := size(etags); n > 32<<10 {
		t.Error("etag store holds", n)
	}
	if n := size(blobs); n > 512<<10 {
		t.Error("blob store holds", n)
	}
}

// A store hit being staged must survive the entry being evicted.
func TestSpooledBlobOutlivesItsEntry(t *testing.T) {
	s := NewBlobStore(t.TempDir())
	s.Put(helloOID, []byte("hello\n"))
	file, ok := s.spool(helloOID, t.TempDir())
	if !ok {
		t.Fatal("miss")
	}
	entry, _ := s.path(helloOID)
	check(t, os.Remove(entry))
	if fileOID(file) != helloOID {
		t.Fatal("gone with the entry")
	}
}

// The streaming decoder accepts and reads exactly what decoding the whole
// document did.
func TestStreamedTreeMatchesWholeDocumentDecode(t *testing.T) {
	entry := `{"path":"a","mode":"100644","type":"blob","sha":"s","size":3}`
	ok := `{"tree":[` + entry + `]}`
	read := func(body string) (RepoTree, error) {
		g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
			if strings.Contains(r.URL, "/git/trees/") {
				return reply(200, body)
			}
			return happy(r)
		})
		return g.ReadTree(must(g.Resolve(githubRef, nil)))
	}
	const bad = "malformed tree response: invalid JSON"
	for body, want := range map[string]string{
		ok:                              "",
		ok + " \n":                      "",
		`{"tree":5,"x":[{}],"tree":[]}`: "",
		`{"truncated":true,"truncated":false,"tree":[]}`: "",
		`{"truncated":"true","tree":[]}`:                 "",
		`{"tree":[],"truncated":true}`:                   "tree truncated",
		`{"tree":[{}],"truncated":true}`:                 "tree truncated",
		`{"tree":[],"tree":5}`:                           "missing tree array",
		`{"tree":{}}`:                                    "missing tree array",
		`[]`:                                             "missing tree array",
		`7`:                                              "missing tree array",
		`{"tree":[7]}`:                                   "missing path",
		`{"tree":[{},{"path":1}]}`:                       "missing path",
		`{"tree":[{"path":"a"}]}`:                        "missing sha",
		"":                                               bad,
		ok + "x":                                         bad,
		ok + "{}":                                        bad,
		ok + "]":                                         bad,
		ok[:len(ok)-1]:                                   bad,
		`{"tree":[` + entry + `,]}`:                      bad,
		`{"tree":[` + entry + entry + `]}`:               bad,
		`{"tree":[],}`:                                   bad,
		`{"tree" []}`:                                    bad,
		`{"a":1 "tree":[]}`:                              bad,
		`{1:2}`:                                          bad,
		`{"tree":[{}],"x":tru}`:                          bad,
		"{\"x\":\"\xff\",\"tree\":[]}":                   bad,
	} {
		tree, err := read(body)
		switch {
		case want == "" && err != nil:
			t.Errorf("%q: %v", body, err)
		case want != "" && (err == nil || !strings.HasSuffix(err.Error(), want)):
			t.Errorf("%q: %v, want %s", body, err, want)
		case want == bad && json.Valid([]byte(body)) && !strings.Contains(body, "\xff"):
			t.Errorf("%q: the fixture is valid JSON", body)
		}
		if body == ok && !slices.Equal([]string{tree.Entries[0].Path, tree.Entries[0].OID}, []string{"a", "s"}) {
			t.Error(tree.Entries)
		}
	}

	// A rune split across reads is still valid UTF-8; a cut one is not.
	text := "\"\u00e9\u4e2d\U0001F600\""
	if got, err := io.ReadAll(&serdeReader{r: iotest.OneByteReader(strings.NewReader(text))}); err != nil || string(got) != text {
		t.Error(string(got), err)
	}
	if _, err := io.ReadAll(&serdeReader{r: strings.NewReader("a\xe4\xb8")}); err == nil {
		t.Error("truncated rune accepted")
	}
}

// failThen fails with one error, then with another, as a timed out connection
// does when it is read again.
type failThen struct{ n int }

func (f *failThen) Read([]byte) (int, error) {
	f.n++
	if f.n == 1 {
		return 0, errors.New("first failure")
	}
	return 0, errors.New("use of closed network connection")
}

// A cut off body is a transport error carrying the first failure, on success
// and error statuses alike.
func TestCutBodyReportsTheReadFailure(t *testing.T) {
	for _, path := range []string{"/commits/", "/git/trees/", "/git/blobs/"} {
		for _, status := range []int{200, 500} {
			g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
				if strings.Contains(r.URL, path) {
					body := io.MultiReader(strings.NewReader("{"), &failThen{})
					return HTTPResponse{Status: status, Headers: http.Header{}, Body: io.NopCloser(body)}, nil
				}
				return happy(r)
			})
			snap, err := g.Resolve(githubRef, nil)
			if err == nil {
				err = g.Materialize(snap, []string{"skills/other"}, t.TempDir()+"/d")
			}
			if err == nil || !strings.HasSuffix(err.Error(), "transport error: first failure") {
				t.Error(path, status, err)
			}
		}
	}
}

func TestJSONNestingStopsWhereSerdeDoes(t *testing.T) {
	nest := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	for name, decode := range map[string]func(*json.Decoder) error{
		"skipped": skipValue,
		"decoded": func(d *json.Decoder) error { var v any; return d.Decode(&v) },
	} {
		for body, ok := range map[string]bool{
			nest(maxJSONDepth):     true,
			nest(maxJSONDepth + 1): false,
			nest(20000):            false,
			// Brackets in a string do not nest.
			`["\"` + strings.Repeat("[{", 100) + `\\"]`: true,
		} {
			err := decodeDocument(iotest.OneByteReader(strings.NewReader(body)), decode)
			if (err == nil) != ok {
				t.Errorf("%s %.20s (%d bytes): %v", name, body, len(body), err)
			}
		}
	}
}

// The heap while a 14 MB listing is being decoded holds neither the body nor a
// copy of it, whether it arrives fresh or from the ETag store.
func TestTreeBodyIsNeverHeldWhole(t *testing.T) {
	h := newMemHub(t, memTreeBytes, 1<<20)
	root := t.TempDir()
	for _, name := range []string{"fresh", "304"} {
		g := h.backend(root)
		base := liveHeap()
		var peak uint64
		decoded := 0
		_, err := g.getJSON("https://api.github.com/repos/o/r0/git/trees/x", "", false, time.Time{}, "tree", func(d *json.Decoder) error {
			_, err := members(d, func(key string) error {
				if key != "tree" {
					return skipValue(d)
				}
				_, err := elements(d, '[', func() error {
					if decoded%10000 == 0 {
						peak = max(peak, liveHeap())
					}
					decoded++
					return skipValue(d)
				})
				return err
			})
			return err
		})
		check(t, err)
		if decoded < 50000 {
			t.Fatal(name, "only", decoded, "entries")
		}
		if grown := peak - min(peak, base); grown > 4<<20 {
			t.Errorf("%s: %d KB live while decoding a 14 MB body", name, grown>>10)
		}
	}
}

// trackedBody reports its listed size as in flight until it is closed.
type trackedBody struct {
	io.Reader
	closed func()
}

func (b trackedBody) Close() error { b.closed(); return nil }

func TestBlobBytesInFlightAreBounded(t *testing.T) {
	const limit = 1000
	sizes := map[string]int{}
	var oids, entries []string
	for i := range 40 {
		oid, size := fmt.Sprintf("%040x", i+1), 300
		if i%10 == 0 {
			size = 5000 // over the whole budget, so downloaded alone
		}
		sizes[oid] = size
		oids = append(oids, oid)
		entries = append(entries, entryJSON("f"+oid, "100644", oid, size))
	}
	var mu sync.Mutex
	var bytes, blobs, peak, peakBlobs int
	g, _ := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
		oid, ok := requestedBlob(r.URL)
		switch {
		case strings.Contains(r.URL, "/git/trees/"):
			return reply(200, treeJSONOf(entries...))
		case !ok: // two repositories share the backend's budget
			sha := commitOID
			if strings.Contains(r.URL, "/other/") {
				sha = treeOID
			}
			return reply(200, strings.Replace(commitJSON(), commitOID, sha, 1))
		}
		size := sizes[oid]
		mu.Lock()
		defer mu.Unlock()
		bytes, blobs = bytes+size, blobs+1
		peakBlobs = max(peakBlobs, blobs)
		if blobs > 1 { // one oversized blob alone is allowed
			peak = max(peak, bytes)
		}
		return HTTPResponse{Status: 200, Headers: http.Header{}, Body: trackedBody{
			Reader: slowReader{strings.NewReader(strings.Repeat("x", size))},
			closed: func() {
				mu.Lock()
				defer mu.Unlock()
				bytes, blobs = bytes-size, blobs-1
			},
		}}, nil
	})
	g.flight = newInFlight(limit)
	var wg sync.WaitGroup
	for _, repo := range []string{"skills", "other"} {
		snap := must(g.Resolve(SourceRef{URL: "https://github.com/acme/" + repo}, nil))
		wg.Go(func() {
			_, got, err := g.ReadTreeAndBlobs(snap, func(RepoTree) []string { return oids })
			if err != nil || len(got) != len(oids) {
				t.Error(len(got), err)
			}
		})
	}
	wg.Wait()
	if peak > limit || peakBlobs < 2 {
		t.Errorf("%d bytes in flight at once, want at most %d; %d blobs", peak, limit, peakBlobs)
	}
	if g.flight.used != 0 {
		t.Error(g.flight.used, "bytes never given back")
	}
}

type slowReader struct{ io.Reader }

func (r slowReader) Read(p []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return r.Reader.Read(p)
}

// Waiting for room does not outlast the operation's deadline.
func TestInFlightWaitEndsAtTheDeadline(t *testing.T) {
	f := newInFlight(10)
	release := must(f.acquire(10, time.Time{}))
	if _, err := f.acquire(1, time.Now().Add(20*time.Millisecond)); !IsRestFallback(err) {
		t.Fatal(err)
	}
	release()
	must(f.acquire(10, time.Now().Add(time.Minute)))()
	if f.used != 0 {
		t.Error(f.used)
	}
}

// Rust stages without a temp dir, so a missing or failing one must not change
// the result.
func TestMaterializeWithoutUsableTempDir(t *testing.T) {
	stage := func(t *testing.T, g *GithubRest, dest string) {
		t.Helper()
		check(t, g.Materialize(must(g.Resolve(githubRef, nil)), []string{"skills/other"}, dest))
		if got := must(os.ReadFile(dest + "/skills/other/SKILL.md")); string(got) != "other skill" {
			t.Error(string(got))
		}
	}
	t.Run("missing", func(t *testing.T) {
		privateTemp(t)
		g, _ := backendWith(happy)
		g.Blobs = NewBlobStore(t.TempDir())
		dir := t.TempDir()
		missing := filepath.Join(dir, "gone")
		for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(k, missing)
		}
		stage(t, g, filepath.Join(dir, "d"))
	})
	// The spool vanishing under a download stands in for a full disk.
	t.Run("failing", func(t *testing.T) {
		dir := t.TempDir()
		clean := privateTemp(t)
		tmp := os.TempDir()
		var once sync.Once
		g, f := backendWith(func(r HTTPRequest) (HTTPResponse, error) {
			if _, ok := requestedBlob(r.URL); ok {
				once.Do(func() {
					for _, e := range must(os.ReadDir(tmp)) {
						os.RemoveAll(filepath.Join(tmp, e.Name()))
					}
				})
			}
			return happy(r)
		})
		g.Blobs = NewBlobStore(filepath.Join(dir, "blobs"))
		stage(t, g, filepath.Join(dir, "d"))
		if n := f.count("/git/blobs/"); n < 3 {
			t.Error("the spool never failed:", n, "blob requests")
		}
		clean()
	})
	t.Run("git missing", func(t *testing.T) {
		origin := buildOrigin(t, canLink)
		g, snap := resolveT(t, origin)
		dir := t.TempDir()
		for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(k, filepath.Join(dir, "gone"))
		}
		check(t, g.Materialize(snap, []string{"skills/music"}, filepath.Join(dir, "d")))
		sameTree(t, filepath.Join(dir, "d", "skills/music"), filepath.Join(origin, "skills/music"))
	})
	t.Run("git failing", func(t *testing.T) {
		origin := buildOrigin(t, canLink)
		g, snap := resolveT(t, origin)
		oid := gitT(t, origin, "rev-parse", "HEAD:skills/music/SKILL.md")
		repo := must(g.cached(snap))
		blobs := must(loadBlobs(repo.gitDir, []string{oid}, filepath.Join(t.TempDir(), "gone")))
		if got := string(blobs[oid].data); got != skillBody {
			t.Error(got)
		}
	})
}
