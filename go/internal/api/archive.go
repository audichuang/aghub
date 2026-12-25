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
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

const (
	archiveHeader = "X-Aghub-Archive"
	viaZipHeader  = "X-Aghub-Via-Zip"
	blockedHeader = "X-Aghub-Blocked" // base64 of a JSON list of git.Blocked
	// A scan's session reads the file for up to sessionTTL after it named it.
	archiveTTL = 3 * sessionTTL
)

func init() { handle("POST /archives", uploadArchive) }

var errNoArchive = fail(http.StatusNotFound, "ARCHIVE_NOT_FOUND", "The uploaded ZIP is gone. Choose the file again")

type upload struct {
	path string
	used time.Time
}

type archiveStore struct {
	mu sync.Mutex
	m  map[string]upload
}

func (s *archiveStore) evict() {
	for id, v := range s.m {
		if time.Since(v.used) >= archiveTTL {
			delete(s.m, id)
			os.Remove(v.path)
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
}

func (s *archiveStore) path(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict()
	v, ok := s.m[id]
	if ok {
		s.m[id] = upload{v.path, time.Now()}
	}
	return v.path, ok
}

func (s *archiveStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.m {
		os.Remove(v.path)
	}
	s.m = nil
}

// uploadArchive streams the body to a file, bounded as a downloaded ZIP is.
func uploadArchive(r *request) (any, error) {
	f, err := os.CreateTemp("", "aghub-upload-*.zip")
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
	if len(n.blocked) > 0 {
		if text, err := json.Marshal(n.blocked); err == nil {
			h.Set(blockedHeader, base64.StdEncoding.EncodeToString(text))
		}
	}
}
