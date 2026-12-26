package git

import (
	"bufio"
	"bytes"
	"io"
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

// spool is Get into a file under dir, so the bytes never pass through memory. A
// hard link costs no copy and outlives a sweep that evicts the entry meanwhile;
// across filesystems it is a copy.
func (s *BlobStore) spool(oid, dir string) (string, bool) {
	p, ok := s.path(oid)
	if !ok {
		return "", false
	}
	file := filepath.Join(dir, oid)
	if os.Link(p, file) != nil {
		entry, err := os.Open(p)
		if err != nil {
			return "", false
		}
		defer entry.Close()
		if file, err = spoolFile(dir, entry); err != nil {
			return "", false
		}
	}
	if fileOID(file) != oid {
		return "", false
	}
	touch(p)
	return file, true
}

// Put stores data if it hashes to oid, replacing a corrupted entry.
func (s *BlobStore) Put(oid string, data []byte) { s.put(oid, data) }

// put reports whether the entry was written.
func (s *BlobStore) put(oid string, data []byte) bool {
	if blobOID(data) != oid {
		return false
	}
	return s.write(oid, bytes.NewReader(data))
}

// putFile is put for a blob on disk.
func (s *BlobStore) putFile(oid, src string) bool {
	if fileOID(src) != oid {
		return false
	}
	f, err := os.Open(src)
	if err != nil {
		return false
	}
	defer f.Close()
	return s.write(oid, f)
}

func (s *BlobStore) write(oid string, content io.Reader) bool {
	p, ok := s.path(oid)
	if !ok {
		return false
	}
	written := false
	if f := createAtomic(p); f != nil {
		if _, err := io.Copy(f, content); err != nil {
			f.failed = true
		}
		written = f.commit()
	}
	s.cap.sweepOnce(s.dir)
	return written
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
	etag, r, ok := s.open(url)
	if !ok {
		return "", nil, false
	}
	defer r.Close()
	body, err := io.ReadAll(r)
	return etag, body, err == nil
}

// open is Get with the body left on disk; the caller closes it.
func (s *ETagStore) open(url string) (string, io.ReadCloser, bool) {
	p := s.path(url)
	f, err := os.Open(p)
	if err != nil {
		return "", nil, false
	}
	r := bufio.NewReader(f)
	first := make([]byte, len(url)+1)
	if _, err := io.ReadFull(r, first); err == nil && string(first) == url+"\n" {
		etag, err := r.ReadString('\n')
		etag = strings.TrimSuffix(etag, "\n")
		if err == nil && etag != "" && utf8.ValidString(etag) {
			touch(p)
			return etag, struct {
				io.Reader
				io.Closer
			}{r, f}, true
		}
	}
	f.Close()
	return "", nil, false
}

// Put remembers body as the representation etag names for url.
func (s *ETagStore) Put(url, etag string, body []byte) {
	if f := s.create(url, etag); f != nil {
		_, _ = f.Write(body)
		s.commit(f)
	}
}

// create starts an entry whose body is written to it and then committed; nil
// when it cannot be stored.
func (s *ETagStore) create(url, etag string) *atomicFile {
	if strings.Contains(url, "\n") || strings.Contains(etag, "\n") || etag == "" {
		return nil
	}
	f := createAtomic(s.path(url))
	if f != nil {
		_, _ = io.WriteString(f, url+"\n"+etag+"\n")
	}
	return f
}

func (s *ETagStore) commit(f *atomicFile) {
	f.commit()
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

// atomicFile is a temp file renamed into place on commit, so concurrent runs
// never see a half-written entry. A failed write is remembered, not returned: a
// cache must not fail the download being copied into it.
type atomicFile struct {
	tmp    *os.File
	path   string
	failed bool
}

func createAtomic(path string) *atomicFile {
	parent := filepath.Dir(path)
	if os.MkdirAll(parent, 0o777) != nil {
		return nil
	}
	tmp, err := os.CreateTemp(parent, ".tmp*")
	if err != nil {
		return nil
	}
	return &atomicFile{tmp: tmp, path: path}
}

func (f *atomicFile) Write(p []byte) (int, error) {
	if !f.failed {
		_, err := f.tmp.Write(p)
		f.failed = err != nil
	}
	return len(p), nil
}

// commit reports whether the entry is now in place.
func (f *atomicFile) commit() bool {
	defer os.Remove(f.tmp.Name()) // no-op after the rename
	if f.tmp.Close() != nil || f.failed {
		return false
	}
	return os.Rename(f.tmp.Name(), f.path) == nil
}

// discard drops an entry that did not arrive whole. A nil receiver is a no-op.
func (f *atomicFile) discard() {
	if f != nil {
		f.failed = true
		f.commit()
	}
}

// spoolFile writes content to a new file under dir. The name is never taken
// from a server's oid.
func spoolFile(dir string, content io.Reader) (string, error) {
	f, err := os.CreateTemp(dir, "blob*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return f.Name(), err
}

// fileOID is blobOID of a file's content, "" when it cannot be read.
func fileOID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	h := NewBlobHasher(uint64(info.Size()))
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	oid, _ := h.Finish()
	return oid
}
