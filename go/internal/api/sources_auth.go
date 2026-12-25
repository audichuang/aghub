package api

// Which token a source is fetched with (crates/api/src/credentials). A token
// only ever goes to the origin it was scoped to, and never into a log or an
// error.

import (
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/keyring"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/update"
)

// origin is (scheme, host, port), the port being the scheme's default one when
// the URL names none.
type origin struct{ scheme, host, port string }

func originOf(url string) (origin, bool) {
	u, ok := git.ParseWebURL(url)
	if !ok || u.Host == "" {
		return origin{}, false
	}
	return origin{u.Scheme, strings.ToLower(u.Host), u.Port}, true
}

func originsMatch(a, b string) bool {
	x, okA := originOf(a)
	y, okB := originOf(b)
	return okA && okB && x == y
}

// sourceOrigin is the origin a source is fetched from.
func sourceOrigin(source string) (origin, bool) {
	r, err := git.ResolveRemoteSource(source)
	if err != nil {
		return origin{}, false
	}
	return originOf(r.CloneURL)
}

func (o tokenOrigin) origin() origin {
	out := origin{scheme: o.Scheme, host: o.Host}
	if o.Port != nil {
		out.port = strconv.Itoa(int(*o.Port))
	}
	return out
}

// forwardedFor is the forwarded token of source. strict demands that both
// origins are known and equal; otherwise only two known, different ones refuse.
func forwardedFor(tokens map[string]forwardedToken, source string, strict bool) (string, bool) {
	keys := lookupKeys(source)
	if len(keys) == 0 {
		return "", false
	}
	want, known := sourceOrigin(source)
	if strict && !known {
		return "", false
	}
	for _, key := range slices.Sorted(maps.Keys(tokens)) {
		if !sameSource(key, keys) {
			continue
		}
		entry := tokens[key]
		if !strict {
			if entry.Origin != nil && known && entry.Origin.origin() != want {
				return "", false
			}
			return entry.Token, true
		}
		var have origin
		ok := entry.Origin != nil
		if ok {
			have = entry.Origin.origin()
		} else {
			have, ok = sourceOrigin(key)
		}
		if ok && have == want {
			return entry.Token, true
		}
	}
	return "", false
}

// sourceAuth is what one request authenticates sources with: the forwarded
// tokens first, then one read of the keyring.
type sourceAuth struct {
	forwarded   map[string]forwardedToken
	store       bundle
	unavailable bool // the keyring cannot be asked
}

func (r *request) sourceAuth() *sourceAuth {
	a := &sourceAuth{forwarded: r.gitTokens()}
	b, err := r.server.creds.read()
	var failure *storeError
	if err != nil {
		a.unavailable = errors.As(err, &failure) && failure.unavailable
	} else {
		a.store = b
	}
	return a
}

// token is "" for an anonymous fetch.
func (a *sourceAuth) token(source string) string {
	if t, ok := forwardedFor(a.forwarded, source, false); ok {
		return t
	}
	t, _ := a.store.token(source, update.CredentialHost(source))
	return t
}

// blocked reports that whether source has a token cannot be told.
func (a *sourceAuth) blocked(source string) bool {
	_, ok := forwardedFor(a.forwarded, source, false)
	return !ok && a.unavailable
}

var errKeychain = fail(503, model.CodeKeychainUnavailable,
	"Credential storage is temporarily unavailable. Please try again.")

type syncWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

var logLock sync.Mutex

func (w syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}

// updateDeps wires the update package to this server. The REST cache lives in
// the shared app data root, as in Rust.
func (r *request) updateDeps(token func(string) string, blocked func(string) bool) update.Deps {
	log := r.server.log
	if log.W != nil {
		log = output.Log{W: syncWriter{&logLock, log.W}}
	}
	cache := paths.Join(paths.AppDataDir(), "cache")
	deps := update.Deps{
		Token:       token,
		Unavailable: blocked,
		NewRepository: func() *update.Repository {
			repo := update.NewRepository(cache, log)
			repo.Observe = r.note.observe
			return repo
		},
		Log: log,
	}
	if r.archive != "" {
		deps = deps.FromArchive(r.archive, true)
	}
	return deps
}

// ResolvedToken is a stored token and the origin it is pinned to.
type ResolvedToken struct {
	Token string
	// Scheme and Host are "" for a source that resolves to no host.
	Scheme, Host string
	Port         *uint16
}

// ResolveGitToken is the stored token of source, for a controller that forwards
// it to a remote server. false when the keyring cannot be read or nothing
// matches.
func ResolveGitToken(open func() (keyring.Keyring, error), source string) (ResolvedToken, bool) {
	if open == nil {
		open = keyring.Open
	}
	b, err := (&credentialStore{open: open}).read()
	if err != nil {
		return ResolvedToken{}, false
	}
	o, _ := sourceOrigin(source)
	token, ok := b.token(source, o.host)
	if !ok {
		return ResolvedToken{}, false
	}
	out := ResolvedToken{Token: token, Scheme: o.scheme, Host: o.host}
	if port, err := strconv.ParseUint(o.port, 10, 16); err == nil {
		p := uint16(port)
		out.Port = &p
	}
	return out, true
}
