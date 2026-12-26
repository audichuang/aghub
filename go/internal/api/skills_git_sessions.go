package api

import (
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/update"
)

// sessionTTL bounds how long a scan's clone and credential are kept.
const sessionTTL = 10 * time.Minute

// pinnedSession is one scan: the repository holding its clone and the commit it
// listed, so an install fetches exactly that. Only claim hands out the
// repository; active callers read the fields.
type pinnedSession struct {
	repo     *update.Repository
	pinned   *update.Pinned
	created  time.Time
	url      string // without credentials
	token    string // "" = anonymous; only for url's origin
	branches []string
	current  string
	branch   *string // the branch asked for, nil = the default one
}

type sessionStore struct {
	mu sync.Mutex
	m  map[string]*pinnedSession
}

func (s *sessionStore) evict() {
	if s.m == nil {
		s.m = map[string]*pinnedSession{}
	}
	for id, v := range s.m {
		if time.Since(v.created) >= sessionTTL {
			delete(s.m, id)
			v.repo.Close()
		}
	}
}

// active is the session id names, nil when there is none.
func (s *sessionStore) active(id string) *pinnedSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict()
	return s.m[id]
}

// claim takes the session for one request: a concurrent or repeated one finds
// nothing. The caller puts it back with restore, or closes its repository.
func (s *sessionStore) claim(id string) (*pinnedSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict()
	v, ok := s.m[id]
	delete(s.m, id)
	return v, ok
}

func (s *sessionStore) restore(id string, v *pinnedSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict() // the map is gone after close
	s.m[id] = v
}

// put stores v as id in place of the session old names.
func (s *sessionStore) put(old, id string, v *pinnedSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict()
	if replaced, ok := s.m[old]; ok {
		delete(s.m, old)
		replaced.repo.Close()
	}
	s.m[id] = v
}

// close removes every clone a scan left behind.
func (s *sessionStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.m {
		v.repo.Close()
	}
	s.m = nil
}

// Close waits for the requests that outlived their connection, and frees what the
// server keeps between requests.
func (s *server) Close() error {
	s.running.Wait()
	s.sessions.close()
	s.archives.close()
	return nil
}
