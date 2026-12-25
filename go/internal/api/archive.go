package api

// The way past a network where git is blocked (Go only). A repository ZIP the
// user downloaded is uploaded once, then named by archiveHeader on the requests
// it serves instead of the network; the replies say in headers, so that no body
// changes, that the web's ZIP stood in for git or which routes all failed.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

const (
	archiveHeader = "X-Aghub-Archive"
	viaZipHeader  = "X-Aghub-Via-Zip"
	blockedHeader = "X-Aghub-Blocked" // base64 of a JSON list of git.Blocked
	noTokenHeader = "X-Aghub-No-Token"
	uploadPrefix  = "aghub-upload-" // then digits and ".zip"
)

// archiveTTL is how long an upload is kept: the client stops naming it after 10
// minutes, and one more lets a request sent at the last moment find it. A test
// shortens it.
var archiveTTL = 11 * time.Minute

func init() {
	handle("POST /archives", uploadArchive)
	handle("DELETE /archives/{id}", removeArchive)
}

var errNoArchive = fail(http.StatusNotFound, "ARCHIVE_NOT_FOUND", "The uploaded ZIP is gone. Choose the file again")

type upload struct {
	path  string
	added time.Time
}

type archiveStore struct {
	mu sync.Mutex
	m  map[string]upload
}

// drop keeps an entry whose file will not go, as Windows holds an open one, for
// the next try.
func (s *archiveStore) drop(id string) {
	v, ok := s.m[id]
	if !ok {
		return
	}
	if err := os.Remove(v.path); err == nil || errors.Is(err, fs.ErrNotExist) {
		delete(s.m, id)
	}
}

func (s *archiveStore) evict() {
	for id, v := range s.m {
		if time.Since(v.added) >= archiveTTL {
			s.drop(id)
		}
	}
}

func (s *archiveStore) add(id, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict()
	if s.m == nil {
		s.m = map[string]upload{}
	}
	s.m[id] = upload{path, time.Now()}
	time.AfterFunc(archiveTTL, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.evict()
	})
}

func (s *archiveStore) path(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict()
	v, ok := s.m[id]
	return v.path, ok && time.Since(v.added) < archiveTTL
}

func (s *archiveStore) remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop(id)
}

func (s *archiveStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.m {
		os.Remove(v.path)
	}
	s.m = nil
}

// sweepUploads removes the uploads a killed program left in dir. Only the names
// uploadArchive gives, and a young one, which another running server may still
// serve, only once its time is up.
func sweepUploads(dir string) {
	entries, _ := os.ReadDir(dir) // nothing to sweep in a folder that cannot be read
	for _, e := range entries {
		digits, ours := strings.CutPrefix(e.Name(), uploadPrefix)
		digits, isZip := strings.CutSuffix(digits, ".zip")
		if !ours || !isZip || digits == "" || strings.Trim(digits, "0123456789") != "" || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if left := archiveTTL - time.Since(info.ModTime()); left > 0 {
			time.AfterFunc(left, func() { os.Remove(path) })
		} else {
			os.Remove(path)
		}
	}
}

// removeArchive is the client saying it will not name the upload again.
func removeArchive(r *request) (any, error) {
	r.server.archives.remove(r.params["id"])
	return noContent{}, nil
}

// uploadArchive streams the body to a file, bounded as a downloaded ZIP is.
func uploadArchive(r *request) (any, error) {
	f, err := os.CreateTemp("", uploadPrefix+"*.zip")
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(f, http.MaxBytesReader(nil, r.Body, git.MaxArchiveBytes()))
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(f.Name())
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, fail(http.StatusRequestEntityTooLarge, "ARCHIVE_TOO_LARGE", "The ZIP is larger than a repository download may be")
		}
		return nil, err
	}
	id := uuid()
	r.server.archives.add(id, f.Name())
	return created{struct {
		ID string `json:"id"`
	}{id}}, nil
}

// routeNote is what a request learned about the ZIP routes. Abandoned fetches
// may still report after the reply.
type routeNote struct {
	mu      sync.Mutex
	viaZip  bool
	blocked []git.Blocked
	// noToken: the source refused, or did not know, a request without a
	// token, so that it may be gone or private.
	noToken bool
}

func (n *routeNote) refusedWithoutToken() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.noToken = true
}

// observe is update.Repository.Observe.
func (n *routeNote) observe(b *git.Blocked) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if b == nil {
		n.viaZip = true
		return
	}
	if !slices.ContainsFunc(n.blocked, func(x git.Blocked) bool {
		return x.Source == b.Source && x.Ref == b.Ref && x.Marketplace == b.Marketplace
	}) {
		n.blocked = append(n.blocked, *b)
	}
}

func (n *routeNote) write(h http.Header) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.viaZip {
		h.Set(viaZipHeader, "1")
	}
	if n.noToken {
		h.Set(noTokenHeader, "1")
	}
	if len(n.blocked) > 0 {
		if text, err := json.Marshal(n.blocked); err == nil {
			h.Set(blockedHeader, base64.StdEncoding.EncodeToString(text))
		}
	}
}
