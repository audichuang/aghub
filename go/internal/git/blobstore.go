package git

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// On-disk caches shared with the Rust build (same layout). Every failure is a
// miss or a skipped write.
const (
	blobStoreMaxBytes = 256 << 20
	etagStoreMaxBytes = 128 << 20
	// Another process may still be writing a young temp file, and the entry just
	// written must survive the sweep it triggered.
	sweepMinAge = 60 * time.Second
)

// byteCap is enforced at most once per store, on its first write.
type byteCap struct {
	max  uint64
	once sync.Once
}

func (c *byteCap) sweepOnce(dir string) { c.once.Do(func() { sweep(dir, c.max) }) }

// BlobStore keeps blobs at <oid[:2]>/<oid[2:]>.
type BlobStore struct {
	dir string
	cap byteCap
}

// NewBlobStore is rooted at dir, created on first write.
func NewBlobStore(dir string) *BlobStore {
	return &BlobStore{dir: dir, cap: byteCap{max: blobStoreMaxBytes}}
}

// path rejects anything that is not a 40-hex oid: it comes from a server and
// must never steer a path.
func (s *BlobStore) path(oid string) (string, bool) {
	if len(oid) != 40 || strings.Trim(oid, "0123456789abcdef") != "" {
		return "", false
	}
	return filepath.Join(s.dir, oid[:2], oid[2:]), true
}

// Contains is cheap and does not verify.
func (s *BlobStore) Contains(oid string) bool {
	p, ok := s.path(oid)
	if !ok {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// Get returns the bytes only if they still hash to oid.
func (s *BlobStore) Get(oid string) ([]byte, bool) {
	p, ok := s.path(oid)
	if !ok {
		return nil, false
	}
	data, err := os.ReadFile(p)
	if err != nil || blobOID(data) != oid {
		return nil, false
	}
	touch(p)
	return data, true
}

// Put stores data if it hashes to oid, replacing a corrupted entry.
func (s *BlobStore) Put(oid string, data []byte) {
	p, ok := s.path(oid)
	if !ok || blobOID(data) != oid {
		return
	}
	writeAtomic(p, data)
	s.cap.sweepOnce(s.dir)
}

// ETagStore caches GitHub JSON GETs by URL, never by token: the server decides
// each 304 for the request's own credential.
type ETagStore struct {
	dir string
	cap byteCap
}

// NewETagStore is rooted at dir, created on first write.
func NewETagStore(dir string) *ETagStore {
	return &ETagStore{dir: dir, cap: byteCap{max: etagStoreMaxBytes}}
}

func (s *ETagStore) path(url string) string {
	key := blobOID([]byte(url))
	return filepath.Join(s.dir, key[:2], key[2:])
}

// Get returns the etag and body stored for exactly url.
func (s *ETagStore) Get(url string) (etag string, body []byte, ok bool) {
	p := s.path(url)
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", nil, false
	}
	parts := bytes.SplitN(raw, []byte("\n"), 3)
	if len(parts) != 3 || string(parts[0]) != url || len(parts[1]) == 0 || !utf8.Valid(parts[1]) {
		return "", nil, false
	}
	touch(p)
	return string(parts[1]), parts[2], true
}

// Put remembers body as the representation etag names for url.
func (s *ETagStore) Put(url, etag string, body []byte) {
	if strings.Contains(url, "\n") || strings.Contains(etag, "\n") || etag == "" {
		return
	}
	writeAtomic(s.path(url), append([]byte(url+"\n"+etag+"\n"), body...))
	s.cap.sweepOnce(s.dir)
}

// sweep deletes least-recently-used entries until the two-level layout holds at
// most max bytes.
func sweep(dir string, max uint64) {
	type entry struct {
		mtime time.Time
		size  uint64
		path  string
	}
	var files []entry
	var total uint64
	shards, _ := os.ReadDir(dir)
	for _, shard := range shards {
		sub := filepath.Join(dir, shard.Name())
		entries, _ := os.ReadDir(sub)
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			total += uint64(info.Size())
			files = append(files, entry{info.ModTime(), uint64(info.Size()), filepath.Join(sub, e.Name())})
		}
	}
	if total <= max {
		return
	}
	protectAfter := time.Now().Add(-sweepMinAge)
	slices.SortStableFunc(files, func(a, b entry) int { return a.mtime.Compare(b.mtime) })
	for _, f := range files {
		if total <= max || f.mtime.After(protectAfter) {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

// touch marks an entry as used so the sweep keeps it.
func touch(path string) { _ = os.Chtimes(path, time.Time{}, time.Now()) }

// writeAtomic renames a temp file into place so concurrent runs never see a
// half-written entry.
func writeAtomic(path string, data []byte) {
	parent := filepath.Dir(path)
	if os.MkdirAll(parent, 0o777) != nil {
		return
	}
	tmp, err := os.CreateTemp(parent, ".tmp*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil && cerr == nil {
		_ = os.Rename(tmp.Name(), path)
	}
}
