package git

// Memory harness: the library driven against a loopback GitHub that generates
// its responses on the fly, so the heap measured is the library's own.
//
//	go test -run '^$' -bench Memory -benchtime 1x ./internal/git
//
// Peak RSS is a per-process high-water mark, so measure one scenario per run
// (the loopback server is included):
//
//	go test -c -o /tmp/git.test ./internal/git
//	/usr/bin/time -l /tmp/git.test -test.run '^$' -test.benchtime 1x \
//		-test.bench 'Memory$/^13sources$'    # GNU time: -v

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	memTreeBytes = 14 << 20 // the largest real tree response (stablyai/orca)
	memBigBlob   = 50 << 20
	memSmallBlob = 16 << 10
	memSmall     = MaxRestBlobs - 1
	memSkills    = 10
)

// memPattern is an endless, seed-dependent byte stream of length n.
func memPattern(w io.Writer, seed, n int) {
	chunk := []byte(strings.Repeat(fmt.Sprintf("%08d-abcdefghijklmnopqrstuv\n", seed), 1024))
	for n > 0 {
		m := min(n, len(chunk))
		if _, err := w.Write(chunk[:m]); err != nil {
			return
		}
		n -= m
	}
}

func memOID(seed, n int) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", n)
	memPattern(h, seed, n)
	return hex.EncodeToString(h.Sum(nil))
}

type memHub struct {
	url   string
	tree  int               // bytes of a tree response
	blobs map[string][2]int // oid -> seed, size
	names []string          // selected paths, in tree order
	oids  []string
	conns atomic.Int64
	reqs  atomic.Int64
}

func newMemHub(tb testing.TB, tree, big int) *memHub {
	h := &memHub{tree: tree, blobs: map[string][2]int{}}
	add := func(name string, seed, size int) {
		oid := memOID(seed, size)
		h.blobs[oid] = [2]int{seed, size}
		h.names, h.oids = append(h.names, name), append(h.oids, oid)
	}
	for i := range memSmall {
		name := fmt.Sprintf("sel/s%02d/SKILL.md", i)
		add(name, i, memSmallBlob)
	}
	add("sel/big.bin", memSmall, big)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(h.serve))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			h.conns.Add(1)
		}
	}
	srv.Start()
	tb.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

func (h *memHub) serve(w http.ResponseWriter, r *http.Request) {
	h.reqs.Add(1)
	parts := strings.Split(r.URL.Path, "/") // /repos/o/r7/...
	n, _ := strconv.Atoi(strings.TrimPrefix(parts[3], "r"))
	last := parts[len(parts)-1]
	switch {
	case strings.Contains(r.URL.Path, "/git/blobs/"):
		b := h.blobs[last]
		w.Header().Set("Content-Length", strconv.Itoa(b[1]))
		memPattern(w, b[0], b[1])
		return
	}
	etag := `"` + r.URL.Path + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if strings.Contains(r.URL.Path, "/commits/") {
		fmt.Fprintf(w, `{"sha":"%040x","commit":{"tree":{"sha":"%040x"},"committer":{"date":"2026-07-17T00:00:00Z"}}}`, n+1, n+1000)
		return
	}
	out := bufio.NewWriter(w)
	defer out.Flush()
	written := 0
	entry := func(sep, path, oid string, size int) {
		k, _ := fmt.Fprintf(out, `%s{"path":%q,"mode":"100644","type":"blob","sha":%q,"size":%d,"url":"https://api.github.com/repos/o/r%d/git/blobs/%s"}`,
			sep, path, oid, size, n, oid)
		written += k
	}
	fmt.Fprintf(out, `{"sha":%q,"url":"x","truncated":false,"tree":[`, last)
	for i, name := range h.names {
		sep := ","
		if i == 0 {
			sep = ""
		}
		entry(sep, name, h.oids[i], h.blobs[h.oids[i]][1])
	}
	for i := 0; written < h.tree; i++ {
		entry(",", fmt.Sprintf("other/package-%05d/references/some-longer-file-name.md", i), fmt.Sprintf("%040x", i), 1234)
	}
	io.WriteString(out, "]}")
}

// Execute sends api.github.com requests to the loopback server through the
// production transport.
func (h *memHub) Execute(r HTTPRequest) (HTTPResponse, error) {
	r.URL = h.url + strings.TrimPrefix(r.URL, "https://api.github.com")
	return NewHTTPTransport().Execute(r)
}

func (h *memHub) backend(root string) *GithubRest {
	g := NewGithubRest(h)
	g.Blobs = NewBlobStore(filepath.Join(root, "github-blobs"))
	g.ETags = NewETagStore(filepath.Join(root, "github-etags"))
	return g
}

// source is one source's whole flow: tip, listing, staging the selection.
func (h *memHub) source(tb testing.TB, g *GithubRest, n int) {
	tb.Helper()
	snap, err := g.Resolve(SourceRef{URL: fmt.Sprintf("https://github.com/o/r%d.git", n)}, nil)
	if err != nil {
		tb.Fatal(err)
	}
	_, blobs, err := g.ReadTreeAndBlobs(snap, func(RepoTree) []string { return h.oids[:memSkills] })
	if err != nil || len(blobs) != memSkills {
		tb.Fatal(len(blobs), err)
	}
	dest, err := os.MkdirTemp("", "staged")
	if err != nil {
		tb.Fatal(err)
	}
	defer os.RemoveAll(dest)
	if err := g.Materialize(snap, []string{"sel"}, dest); err != nil {
		tb.Fatal(err)
	}
	big := h.oids[memSmall]
	if fileOID(filepath.Join(dest, "sel", "big.bin")) != big {
		tb.Fatal("big.bin does not hold its blob")
	}
	g.Release(snap)
}

// peakHeap runs fn and reports the highest live heap above the starting one,
// sampled by forcing collections, and the bytes allocated meanwhile.
func peakHeap(fn func()) (peak, total uint64) {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	base, baseTotal := m.HeapAlloc, m.TotalAlloc
	stop, done := make(chan struct{}), make(chan uint64)
	go func() {
		var high uint64
		var m runtime.MemStats
		for {
			runtime.GC()
			runtime.ReadMemStats(&m)
			high = max(high, m.HeapAlloc)
			select {
			case <-stop:
				done <- high
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	fn()
	close(stop)
	high := <-done
	runtime.ReadMemStats(&m)
	return high - min(high, base), m.TotalAlloc - baseTotal
}

func BenchmarkMemory(b *testing.B) {
	for _, c := range []struct {
		name    string
		sources int
		warm    bool
	}{{"1source", 1, false}, {"1source-304", 1, true}, {"13sources", 13, false}} {
		b.Run(c.name, func(b *testing.B) {
			h := newMemHub(b, memTreeBytes, memBigBlob)
			root := b.TempDir()
			if c.warm {
				h.source(b, h.backend(root), 0)
			}
			for b.Loop() {
				g := h.backend(root)
				peak, total := peakHeap(func() {
					for i := range c.sources {
						h.source(b, g, i)
					}
				})
				b.ReportMetric(float64(peak)/(1<<20), "peakLiveMB")
				b.ReportMetric(float64(total)/(1<<20), "allocMB")
				b.ReportMetric(float64(h.conns.Load()), "conns")
				runtime.KeepAlive(g)
			}
		})
	}
}

// memRepo is a local repository with many files and one big one, for the git
// backend.
func memRepo(tb testing.TB, files, big int) string {
	tb.Helper()
	origin := tb.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = origin
		if out, err := cmd.CombinedOutput(); err != nil {
			tb.Fatal(args, string(out))
		}
	}
	git("init", "-q", "-b", "main")
	for i := range files {
		writeMem(tb, filepath.Join(origin, "sel", fmt.Sprintf("s%03d", i), "SKILL.md"), i, memSmallBlob)
	}
	writeMem(tb, filepath.Join(origin, "sel", "big.bin"), 1000, big)
	git("add", "-A")
	git("commit", "-q", "-m", "init")
	return origin
}

func writeMem(tb testing.TB, path string, seed, size int) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		tb.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	defer f.Close()
	memPattern(f, seed, size)
}

func shallowSource(tb testing.TB, g *GitShallow, origin string) {
	tb.Helper()
	snap, err := g.Resolve(SourceRef{URL: fileURL(origin), Ref: new("main")}, nil)
	if err != nil {
		tb.Fatal(err)
	}
	dest, err := os.MkdirTemp("", "staged")
	if err != nil {
		tb.Fatal(err)
	}
	defer os.RemoveAll(dest)
	if err := g.Materialize(snap, []string{"sel"}, dest); err != nil {
		tb.Fatal(err)
	}
	g.Release(snap)
}

func BenchmarkMemoryGit(b *testing.B) {
	origin := memRepo(b, 200, memBigBlob)
	for b.Loop() {
		g := NewGitShallow(0)
		peak, total := peakHeap(func() { shallowSource(b, g, origin) })
		g.Close()
		b.ReportMetric(float64(peak)/(1<<20), "peakLiveMB")
		b.ReportMetric(float64(total)/(1<<20), "allocMB")
	}
}
