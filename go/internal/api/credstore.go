package api

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/keyring"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
)

// Stored git credentials and the sources bound to them, all in one keyring
// entry so a new signing identity is asked about once. Only the API has this
// store; the layout is crates/api/src/credentials.

const (
	keyringService = "aghub"
	bundleEntry    = "credentials"
	// The entries the bundle replaced, read only to migrate them.
	legacyCredentials = "github_credentials"
	legacyBindings    = "skill_source_bindings"
)

// A keyring read can block for seconds or raise a dialog, so it is reused
// briefly; a failure too, so one dismissed dialog is not reopened at once.
const (
	cacheTTL   = 30 * time.Second
	failureTTL = 5 * time.Second
)

type credential struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token"`
}

type bundle struct {
	Credentials []credential      `json:"credentials"`
	Bindings    map[string]string `json:"bindings"` // source -> credential id
}

var (
	credentialType = object("StoredCredential", field("id", jsonString), field("name", jsonString), field("token", jsonString))
	credentialList = &jsonc.Type{Kind: jsonc.List, Elem: credentialType}
	bindingsType   = &jsonc.Type{Kind: jsonc.Map, Elem: jsonString}
	bundleType     = defaulted("CredentialBundle",
		field("credentials", &jsonc.Type{Kind: jsonc.List, Optional: true, Elem: credentialType}),
		field("bindings", &jsonc.Type{Kind: jsonc.Map, Optional: true, Elem: jsonString}))
)

// storeError is a credential failure: the backend is out of reach (try again),
// or the data is wrong.
type storeError struct {
	unavailable bool
	message     string
}

func (e *storeError) Error() string { return e.message }

func keyringError(err error) *storeError {
	var failure *keyring.Error
	return &storeError{errors.As(err, &failure) && failure.Unavailable, err.Error()}
}

// credentialFailure is the HTTP answer to a failure of the store.
func credentialFailure(err error) error {
	var failure *storeError
	if !errors.As(err, &failure) {
		return err
	}
	if failure.unavailable {
		return fail(http.StatusServiceUnavailable, model.CodeKeychainUnavailable,
			"Credential storage is temporarily unavailable. Please try again.")
	}
	return fail(http.StatusInternalServerError, "KEYCHAIN_ERROR", failure.message)
}

type cachedEntry struct {
	at     time.Time
	value  string
	absent bool
	err    *storeError
}

type credentialStore struct {
	open func() (keyring.Keyring, error)
	log  output.Log
	// mu covers every read and write, so a migration cannot overwrite what a
	// route just stored.
	mu    sync.Mutex
	cache map[string]cachedEntry
}

func (s *credentialStore) put(user string, e cachedEntry) {
	if s.cache == nil {
		s.cache = map[string]cachedEntry{}
	}
	e.at = time.Now()
	s.cache[user] = e
}

// get reads an entry; present is false when there is none.
func (s *credentialStore) get(user string) (value string, present bool, err error) {
	if e, ok := s.cache[user]; ok {
		ttl := cacheTTL
		if e.err != nil {
			ttl = failureTTL
		}
		if time.Since(e.at) < ttl {
			if e.err != nil {
				return "", false, e.err
			}
			return e.value, !e.absent, nil
		}
	}
	ring, err := s.open()
	if err == nil {
		defer ring.Close()
		value, err = ring.Get(keyringService, user)
	}
	switch {
	case errors.Is(err, keyring.ErrNotFound):
		s.put(user, cachedEntry{absent: true})
		return "", false, nil
	case err != nil:
		failure := keyringError(err)
		s.put(user, cachedEntry{err: failure})
		return "", false, failure
	}
	s.put(user, cachedEntry{value: value})
	return value, true, nil
}

// set writes an entry; empty deletes it.
func (s *credentialStore) set(user string, payload any, empty bool) error {
	ring, err := s.open()
	if err != nil {
		return keyringError(err)
	}
	defer ring.Close()
	if empty {
		if err := ring.Delete(keyringService, user); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return keyringError(err)
		}
		s.put(user, cachedEntry{absent: true})
		return nil
	}
	text, err := encode(payload)
	if err != nil {
		return &storeError{message: err.Error()}
	}
	if err := ring.Set(keyringService, user, string(text)); err != nil {
		return keyringError(err)
	}
	s.put(user, cachedEntry{value: string(text)})
	return nil
}

// load decodes an entry, nil when there is none.
func (s *credentialStore) load(user string, t *jsonc.Type) (any, error) {
	text, present, err := s.get(user)
	if err != nil || !present {
		return nil, err
	}
	v, err := jsonc.Decode([]byte(text), t)
	if err != nil || !complete(v, t) {
		// Not the decoder's words: they can quote a stored token.
		return nil, &storeError{message: "the stored credentials are unreadable"}
	}
	return v, nil
}

func credentialsOf(v any) []credential {
	list, _ := v.([]any)
	out := []credential{}
	for _, e := range list {
		if o, ok := e.(*jsonc.Object); ok {
			out = append(out, credential{str(o, "id"), str(o, "name"), str(o, "token")})
		}
	}
	return out
}

func bindingsOf(v any) map[string]string {
	out := map[string]string{}
	if o, ok := v.(*jsonc.Object); ok {
		for source, id := range o.All() {
			out[source], _ = id.(string)
		}
	}
	return out
}

// readLocked reads the bundle, building it from the legacy entries the first
// time.
func (s *credentialStore) readLocked() (bundle, error) {
	var none bundle
	v, err := s.load(bundleEntry, bundleType)
	if err != nil {
		return none, err
	}
	if o, ok := v.(*jsonc.Object); ok {
		list, _ := o.Get("credentials")
		bindings, _ := o.Get("bindings")
		return bundle{credentialsOf(list), bindingsOf(bindings)}, nil
	}
	list, err := s.load(legacyCredentials, credentialList)
	if err != nil {
		return none, err
	}
	bindings, err := s.load(legacyBindings, bindingsType)
	if err != nil {
		return none, err
	}
	legacy := bundle{credentialsOf(list), bindingsOf(bindings)}
	// Nothing to carry over creates no keychain item.
	if len(legacy.Credentials) == 0 && len(legacy.Bindings) == 0 {
		return legacy, nil
	}
	if err := s.set(bundleEntry, legacy, false); err != nil {
		return none, err
	}
	// Best effort: once the bundle exists nothing reads these.
	first := s.set(legacyCredentials, nil, true)
	if second := s.set(legacyBindings, nil, true); first != nil || second != nil {
		s.log.Warnf("migrated credentials into the combined keychain entry, but could not clear the legacy entries")
	}
	return legacy, nil
}

func (s *credentialStore) read() (bundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked()
}

// update is the one way to change the store. Nothing is written when change
// refuses. The bundle is kept even when empty: without it the legacy entries
// would be read again and could bring a deleted credential back.
func (s *credentialStore) update(change func(*bundle) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.readLocked()
	if err != nil {
		return err
	}
	b.Credentials, b.Bindings = slices.Clone(b.Credentials), maps.Clone(b.Bindings)
	if err := change(&b); err != nil {
		return err
	}
	return s.set(bundleEntry, b, false)
}

// ── source bindings ─────────────────────────────────────────────────────────

// lookupKeys names a source in every spelling, each tied to its host so a
// binding for owner/repo on one host never answers for another. Two sources
// match when their keys meet.
func lookupKeys(source string) []string {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return nil
	}
	if r, err := git.ResolveRemoteSource(trimmed); err == nil && r.Host != "" {
		keys := []string{r.Source, r.SourceURL, r.CloneURL, r.LockSource()}
		for i := range keys {
			keys[i] = r.Host + "::" + keys[i]
		}
		return keys
	}
	return []string{"local::" + trimmed}
}

func sameSource(bound string, keys []string) bool {
	return slices.ContainsFunc(lookupKeys(bound), func(k string) bool { return slices.Contains(keys, k) })
}

var errEmptySource = fail(http.StatusBadRequest, "VALIDATION_FAILED", "source must not be empty")
var errNoCredential = fail(http.StatusNotFound, "CREDENTIAL_NOT_FOUND", "Credential not found")

// bind points source at the credential id, or unbinds it when id is nil.
func (b *bundle) bind(source string, id *string) error {
	if strings.TrimSpace(source) == "" {
		return errEmptySource
	}
	if id != nil && !slices.ContainsFunc(b.Credentials, func(c credential) bool { return c.ID == *id }) {
		return errNoCredential
	}
	keys := lookupKeys(source)
	maps.DeleteFunc(b.Bindings, func(bound, _ string) bool { return sameSource(bound, keys) })
	if id != nil {
		b.Bindings[strings.TrimSpace(source)] = *id
	}
	return nil
}

// token is the one to fetch source with: its binding, else the credential
// named after the host.
func (b bundle) token(source, host string) (string, bool) {
	byID := func(match func(credential) bool) (string, bool) {
		i := slices.IndexFunc(b.Credentials, match)
		if i < 0 {
			return "", false
		}
		return b.Credentials[i].Token, true
	}
	keys := lookupKeys(source)
	for _, bound := range slices.Sorted(maps.Keys(b.Bindings)) {
		if sameSource(bound, keys) {
			id := b.Bindings[bound]
			if token, ok := byID(func(c credential) bool { return c.ID == id }); ok {
				return token, true
			}
			break
		}
	}
	if host == "" {
		return "", false
	}
	return byID(func(c credential) bool { return c.Name == host })
}
