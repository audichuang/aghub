package git

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBlobStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := NewBlobStore(dir)
	s.Put(helloOID, []byte("not hello\n"))
	if s.Contains(helloOID) {
		t.Fatal("mismatched bytes stored")
	}
	s.Put(helloOID, []byte("hello\n"))
	if got, ok := s.Get(helloOID); !ok || string(got) != "hello\n" {
		t.Fatal(string(got))
	}
	// The on-disk layout is shared with the Rust build.
	path := filepath.Join(dir, helloOID[:2], helloOID[2:])
	check(t, os.WriteFile(path, []byte("tampered\n"), 0o600))
	if _, ok := s.Get(helloOID); ok {
		t.Fatal("a corrupted entry must miss")
	}
	for _, oid := range []string{"../../etc/passwd", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"} {
		if _, ok := s.path(oid); ok {
			t.Error(oid)
		}
	}
}

func TestETagStoreServesOnlyItsURL(t *testing.T) {
	dir := t.TempDir()
	s := NewETagStore(dir)
	s.Put("https://h/a", `W/"1"`, []byte("{\"sha\":\"x\"}\n"))
	etag, body, ok := s.Get("https://h/a")
	if !ok || etag != `W/"1"` || string(body) != "{\"sha\":\"x\"}\n" {
		t.Fatal(etag, string(body))
	}
	// Byte layout: key is the git blob oid of the URL, content url\netag\nbody.
	key := blobOID([]byte("https://h/a"))
	if raw := must(os.ReadFile(filepath.Join(dir, key[:2], key[2:]))); string(raw) != "https://h/a\nW/\"1\"\n{\"sha\":\"x\"}\n" {
		t.Fatalf("%q", raw)
	}
	if _, _, ok := s.Get("https://h/b"); ok {
		t.Fatal("unknown url hit")
	}
	// A colliding key on disk still names its own URL.
	writeT(t, s.path("https://h/b"), string(must(os.ReadFile(s.path("https://h/a")))))
	if _, _, ok := s.Get("https://h/b"); ok {
		t.Fatal("served another url's body")
	}
}

func age(t *testing.T, path string, d time.Duration) {
	t.Helper()
	when := time.Now().Add(-d)
	check(t, os.Chtimes(path, when, when))
}

func TestETagStoreEvictsSupersededTreesOnly(t *testing.T) {
	dir := t.TempDir()
	s := NewETagStore(dir)
	tree := make([]byte, 1000)
	const base = "https://api.github.com/repos/o/r/git/trees/"
	oldA, oldB, unmoved, tip := base+"aaa?recursive=1", base+"bbb?recursive=1", base+"ccc?recursive=1", base+"ddd?recursive=1"
	for _, u := range []string{oldA, oldB, unmoved} {
		s.Put(u, `W/"1"`, tree)
	}
	age(t, s.path(oldA), 3*time.Hour)
	age(t, s.path(oldB), 2*time.Hour)
	age(t, s.path(unmoved), 4*time.Hour)
	if _, _, ok := s.Get(unmoved); !ok {
		t.Fatal("unmoved source re-checks")
	}
	next := &ETagStore{dir: dir, cap: byteCap{max: 2500}}
	next.Put(tip, `W/"2"`, tree)
	for url, want := range map[string]bool{oldA: false, oldB: false, unmoved: true, tip: true} {
		if _, _, ok := next.Get(url); ok != want {
			t.Errorf("%s present=%v", url, ok)
		}
	}
}

func TestBlobStoreSweepsOncePerInstance(t *testing.T) {
	dir := t.TempDir()
	s := &BlobStore{dir: dir, cap: byteCap{max: 1}}
	path := func() string { p, _ := s.path(helloOID); return p }()
	s.Put(helloOID, []byte("hello\n"))
	if !s.Contains(helloOID) {
		t.Fatal("young files are kept")
	}
	age(t, path, time.Hour)
	s.Put(helloOID, []byte("hello\n"))
	age(t, path, time.Hour)
	s.Put(emptyOID, nil)
	if !s.Contains(helloOID) {
		t.Fatal("one sweep per instance")
	}
	(&BlobStore{dir: dir, cap: byteCap{max: 1}}).Put(emptyOID, nil)
	if s.Contains(helloOID) {
		t.Fatal("a new instance trims the stale entry")
	}
}
