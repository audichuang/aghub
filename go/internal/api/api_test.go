package api

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/keyring"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// fakeRing is a keyring in memory.
type fakeRing struct {
	mu      sync.Mutex
	entries map[string]string
	fail    error
	reads   int
}

func (f *fakeRing) Get(_, user string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.fail != nil {
		return "", f.fail
	}
	v, ok := f.entries[user]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return v, nil
}

func (f *fakeRing) Set(_, user, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.entries[user] = secret
	return nil
}

func (f *fakeRing) Delete(_, user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.entries[user]; !ok {
		return keyring.ErrNotFound
	}
	delete(f.entries, user)
	return nil
}

func (f *fakeRing) Close() {}

// isolate points every directory the handlers resolve at a temp one.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "AGHUB_DATA_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, home)
	}
	return home
}

// testServer never reaches the machine's keyring, data or the network.
func testServer(t *testing.T, ring *fakeRing) (*server, *bytes.Buffer) {
	t.Helper()
	isolate(t)
	if ring == nil {
		ring = &fakeRing{entries: map[string]string{}}
	}
	log := &bytes.Buffer{}
	return newServer(Config{
		AppDataDir: t.TempDir(), Log: log, MarketBaseURL: "http://127.0.0.1:1/",
		Keyring: func() (keyring.Keyring, error) { return ring, nil },
	}), log
}

func call(s *server, method, path, body string, header ...string) (int, string) {
	r := httptest.NewRequest(method, "http://127.0.0.1/api/v1"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			r.Host = header[i+1]
		} else {
			r.Header.Set(header[i], header[i+1])
		}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

var parameter = regexp.MustCompile(`\{[a-z_]+\}`)

func concrete(pattern string) string {
	return parameter.ReplaceAllString(strings.ReplaceAll(pattern, "{agent}", "claude"), "x")
}

// Every route in the table, bound or not, refuses a foreign page before
// anything of it runs.
func TestEveryRouteIsGuarded(t *testing.T) {
	s, _ := testServer(t, nil)
	for _, r := range table {
		for _, header := range [][2]string{{"Host", "evil.example"}, {"Origin", "http://evil.example"}} {
			code, body := call(s, r.method, concrete(r.pattern), "{}", header[0], header[1])
			if code != http.StatusForbidden {
				t.Errorf("%s %s with a foreign %s: %d %s", r.method, r.pattern, header[0], code, body)
			}
		}
		if _, bound := handlers[match2(t, r)]; bound {
			continue // running it would reach the real home
		}
		code, body := call(s, r.method, concrete(r.pattern), "{}")
		if code != http.StatusNotImplemented || !strings.Contains(body, `"code":"NOT_IMPLEMENTED"`) {
			t.Errorf("%s %s without a handler: %d %s", r.method, r.pattern, code, body)
		}
	}
}

// match2 is the route a concrete request for r reaches: r itself.
func match2(t *testing.T, r route) route {
	t.Helper()
	found, _, ok := match(r.method, strings.Split(strings.Trim(concrete(r.pattern), "/"), "/"))
	if !ok || found.pattern != r.pattern {
		t.Errorf("%s %s is shadowed by %s", r.method, r.pattern, found.pattern)
	}
	return found
}

// However many mutations wait for the lock, whatever takes none still answers,
// and the waiting ones then run one after the other instead of timing out.
func TestOnlyLockedWorkWaits(t *testing.T) {
	s, _ := testServer(t, nil)
	s.cfg.Log = nil // a bytes.Buffer is not for concurrent use
	root := t.TempDir()
	writes := "/agents/cursor/mcps?scope=project&project_root=" + url.QueryEscape(root)
	held, err := lock.Acquire("test", lock.Project(root))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	const queued = 64
	codes := make(chan int, queued)
	for i := range queued {
		go func() {
			code, _ := call(s, "POST", writes, fmt.Sprintf(`{"name":"s%d","transport":{"type":"stdio","command":"x"}}`, i))
			codes <- code
		}()
	}
	time.Sleep(200 * time.Millisecond)
	for range 20 {
		for _, c := range []struct {
			method, path, body string
			code               int
		}{
			{"GET", writes, "", 200},
			{"POST", writes, "{", 400},
			{"PUT", "/agents/disabled", `{"agents":["pi"]}`, 200},
		} {
			start := time.Now()
			if code, body := call(s, c.method, c.path, c.body); code != c.code {
				t.Fatalf("%s %s: %d %s", c.method, c.path, code, body)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Fatalf("%s %s waited %v", c.method, c.path, took)
			}
		}
	}
	if len(codes) != 0 {
		t.Fatal("a mutation ran past the held lock")
	}
	held.Release()
	for range queued {
		if code := <-codes; code != http.StatusCreated {
			t.Fatal("a queued mutation: ", code)
		}
	}
	if _, body := call(s, "GET", writes, ""); strings.Count(body, `"command"`) != queued {
		t.Fatal("a write was lost: ", body)
	}
}

// Two selections at once share a temp file.
func TestConcurrentSelections(t *testing.T) {
	s, _ := testServer(t, nil)
	s.cfg.Log = nil
	codes := make(chan int, 32)
	for range cap(codes) {
		go func() {
			code, _ := call(s, "PUT", "/agents/disabled", `{"agents":[]}`)
			codes <- code
		}()
	}
	for range cap(codes) {
		if code := <-codes; code != 200 {
			t.Error(code)
		}
	}
}

func TestLogCarriesNoSecrets(t *testing.T) {
	ring := &fakeRing{entries: map[string]string{}}
	s, log := testServer(t, ring)
	header := base64.StdEncoding.EncodeToString([]byte(`{"o/r":{"token":"SECRET-header"}}`))
	call(s, "GET", "/agents/disabled?token=SECRET-query", "", gitTokensHeader, header)
	call(s, "POST", "/credentials", `{"name":"n","token":"SECRET-body"}`)
	call(s, "POST", "/credentials", `{"name":"n","token":SECRET-bad}`)
	ring.fail = &keyring.Error{Unavailable: true}
	s.creds.cache = nil
	code, body := call(s, "GET", "/credentials", "")
	if code != 503 {
		t.Errorf("unavailable keyring: %d %s", code, body)
	}
	if text := log.String(); strings.Contains(text, "SECRET") || strings.Contains(text, header) {
		t.Error("the log holds a secret:\n" + text)
	}
	if !strings.Contains(log.String(), "GET /api/v1/agents/disabled -> 200") {
		t.Error("no request line: " + log.String())
	}
}

func TestGitTokens(t *testing.T) {
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	got, ok := parseGitTokens(encode(`{"owner/repo":{"token":"T1","origin":{"scheme":"HTTPS","host":"GitHub.com","port":443}},"local/skill":{"token":"T2","origin":null}}`))
	if !ok || len(got) != 2 || got["owner/repo"].Token != "T1" || got["local/skill"].Origin != nil {
		t.Fatalf("%v %+v", ok, got)
	}
	if o := got["owner/repo"].Origin; o.Scheme != "https" || o.Host != "github.com" || *o.Port != 443 {
		t.Errorf("origin %+v", o)
	}
	for _, bad := range []string{"not!base64!", encode("[1,2,3]"), encode(`{"owner/repo":"T1"}`),
		encode(`{"a":{"origin":null}}`), encode(`{"a":{"token":"t","origin":{"scheme":"https"}}}`),
		encode(`{"a":{"token":"t","origin":{"scheme":"s","host":"h","port":65536}}}`)} {
		if got, ok := parseGitTokens(bad); ok || len(got) != 0 {
			t.Errorf("%q: %v %v", bad, ok, got)
		}
	}
}

// The wire behaviour of the credential routes, which parity cannot reach
// without a keychain.
func TestCredentialRoutes(t *testing.T) {
	ring := &fakeRing{entries: map[string]string{}}
	s, _ := testServer(t, ring)
	expect := func(method, path, body string, code int, want string) string {
		t.Helper()
		gotCode, got := call(s, method, path, body)
		if gotCode != code || want != "*" && got != want {
			t.Fatalf("%s %s %s: %d %s, want %d %s", method, path, body, gotCode, got, code, want)
		}
		return got
	}
	expect("GET", "/credentials", "", 200, "[]")
	if len(ring.entries) != 0 {
		t.Fatal("reading an empty store wrote an item")
	}
	made := expect("POST", "/credentials", `{"name":"github.com","token":"tok<&>"}`, 201, "*")
	id := regexp.MustCompile(`^\{"id":"([0-9a-f-]{36})","name":"github.com"\}$`).FindStringSubmatch(made)
	if id == nil {
		t.Fatal("created: ", made)
	}
	if want := `{"credentials":[{"id":"` + id[1] + `","name":"github.com","token":"tok<&>"}],"bindings":{}}`; ring.entries["credentials"] != want {
		t.Fatal("stored: ", ring.entries["credentials"])
	}
	expect("GET", "/credentials", "", 200, "["+made+"]")
	expect("POST", "/credentials", `{"name":"github.com","token":"other"}`, 409,
		`{"error":"A credential named 'github.com' already exists","code":"CREDENTIAL_NAME_EXISTS"}`)

	bound := `{"source":"Owner/Repo","credentialId":"` + id[1] + `","credentialName":"github.com"}`
	expect("PUT", "/credentials/source-bindings", `{"source":" Owner/Repo ","credentialId":"`+id[1]+`"}`, 200,
		strings.Replace(bound, "Owner/Repo", " Owner/Repo ", 1))
	expect("GET", "/credentials/source-bindings", "", 200, "["+bound+"]")
	before := ring.entries["credentials"]
	expect("PUT", "/credentials/source-bindings", `{"source":"o/r","credentialId":"missing"}`, 404,
		`{"error":"Credential not found","code":"CREDENTIAL_NOT_FOUND"}`)
	expect("PUT", "/credentials/source-bindings", `{"source":"  "}`, 400,
		`{"error":"source must not be empty","code":"VALIDATION_FAILED"}`)
	if ring.entries["credentials"] != before {
		t.Fatal("a refused binding was stored")
	}
	// Another spelling of the same source replaces the binding.
	expect("PUT", "/credentials/source-bindings", `{"source":"https://github.com/Owner/Repo.git","credentialId":"`+id[1]+`"}`, 200, "*")
	if list := expect("GET", "/credentials/source-bindings", "", 200, "*"); strings.Count(list, "credentialId") != 1 {
		t.Fatal("two bindings for one source: ", list)
	}
	expect("PUT", "/credentials/source-bindings", `{"source":"git@github.com:Owner/Repo.git"}`, 200,
		`{"source":"git@github.com:Owner/Repo.git","credentialId":null,"credentialName":null}`)
	expect("GET", "/credentials/source-bindings", "", 200, "[]")

	expect("PUT", "/credentials/source-bindings", `{"source":"a/b","credentialId":"`+id[1]+`"}`, 200, "*")
	expect("DELETE", "/credentials/"+id[1], "", 204, "")
	expect("GET", "/credentials", "", 200, "[]")
	expect("GET", "/credentials/source-bindings", "", 200, "[]")
	expect("DELETE", "/credentials/nope", "", 204, "")
}

func TestLegacyEntries(t *testing.T) {
	legacy := map[string]string{
		"github_credentials":    `[{"id":"1","name":"old","token":"t"}]`,
		"skill_source_bindings": `{"o/r":"1"}`,
	}
	ring := &fakeRing{entries: maps.Clone(legacy)}
	s, _ := testServer(t, ring)
	if _, got := call(s, "GET", "/credentials", ""); got != `[{"id":"1","name":"old"}]` {
		t.Fatal(got)
	}
	want := map[string]string{"credentials": `{"credentials":[{"id":"1","name":"old","token":"t"}],"bindings":{"o/r":"1"}}`}
	if !maps.Equal(ring.entries, want) {
		t.Fatalf("migrated: %v", ring.entries)
	}
	// Emptying the bundle keeps it, so a leftover entry is never read again.
	if code, body := call(s, "DELETE", "/credentials/1", ""); code != 204 {
		t.Fatal(code, body)
	}
	ring.entries["github_credentials"] = legacy["github_credentials"]
	s.creds.cache = nil
	if _, got := call(s, "GET", "/credentials", ""); got != "[]" {
		t.Fatal("a deleted credential came back: ", got)
	}
}

func TestAFailedReadIsReused(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
		body string
	}{
		{&keyring.Error{Unavailable: true}, 503,
			`{"error":"Credential storage is temporarily unavailable. Please try again.","code":"KEYCHAIN_UNAVAILABLE"}`},
		{errors.New("bad encoding"), 500, `{"error":"bad encoding","code":"KEYCHAIN_ERROR"}`},
	} {
		ring := &fakeRing{entries: map[string]string{}, fail: c.err}
		s, _ := testServer(t, ring)
		for range 3 {
			if code, body := call(s, "GET", "/credentials", ""); code != c.code || body != c.body {
				t.Fatalf("%d %s, want %d %s", code, body, c.code, c.body)
			}
		}
		if ring.reads != 1 {
			t.Error("reads: ", ring.reads)
		}
		// And not for as long as a success.
		ring.fail = nil
		e := s.creds.cache[bundleEntry]
		e.at = e.at.Add(-failureTTL - time.Second)
		s.creds.cache[bundleEntry] = e
		if code, _ := call(s, "GET", "/credentials", ""); code != 200 {
			t.Error("the failure was kept: ", code)
		}
	}
}

// A broken item is reported without quoting what it holds.
func TestUnreadableStore(t *testing.T) {
	ring := &fakeRing{entries: map[string]string{"credentials": `{"credentials":"SECRET"}`}}
	s, log := testServer(t, ring)
	code, body := call(s, "GET", "/credentials", "")
	if code != 500 || body != `{"error":"the stored credentials are unreadable","code":"KEYCHAIN_ERROR"}` ||
		strings.Contains(log.String(), "SECRET") {
		t.Errorf("%d %s", code, body)
	}
}

func TestTokenForASource(t *testing.T) {
	store := bundle{
		Credentials: []credential{{"1", "work", "bound"}, {"2", "github.com", "by-host"}},
		Bindings:    map[string]string{"o/bound": "1", "o/gone": "9", "/tmp/local": "1", "https://GitHub.com/o/url": "1"},
	}
	for _, c := range []struct{ source, host, want string }{
		{"o/bound", "github.com", "bound"},
		{" o/bound ", "github.com", "bound"},
		{"https://github.com/o/bound.git", "github.com", "bound"},
		{"git@github.com:o/bound.git", "github.com", "bound"},
		{"o/url", "github.com", "bound"},
		{"o/other", "github.com", "by-host"},
		{"o/gone", "github.com", "by-host"},
		{"https://gitlab.com/o/bound", "gitlab.com", ""},
		{"/tmp/local", "", "bound"},
		{"/tmp/other", "", ""},
	} {
		got, ok := store.token(c.source, c.host)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%q at %q: %q %v", c.source, c.host, got, ok)
		}
	}
}

func TestWriteRootAndAgentList(t *testing.T) {
	root := "relative/proj"
	if got, err := writeRoot("project", &root); err != nil || !filepath.IsAbs(got) {
		t.Errorf("%q %v", got, err)
	}
	for _, list := range []string{"claude,", "claude,,cursor", "", "  "} {
		if _, err := agentList(list); err == nil {
			t.Errorf("%q was accepted", list)
		}
	}
	got, err := agentList("copilot,claude,copilot,cursor")
	if err != nil || !slices.Equal(got, []model.AgentType{"copilot", "claude", "cursor"}) {
		t.Errorf("%v %v", got, err)
	}
}

// The registry is not reachable from the parity tests: the Rust server's URL is
// fixed.
func TestMarketSearch(t *testing.T) {
	answer, status := "", 200
	var asked string
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
	defer registry.Close()
	s, _ := testServer(t, nil)
	s.cfg.MarketBaseURL = registry.URL + "/api/"

	answer = `{"query":"q","skills":[{"id":"a","name":"A","installs":1,"source":"github/me/repo"},{"id":"b","skillId":"bee","name":"B","installs":7},{"id":"c","skillId":"","name":"C","installs":1}]}`
	code, body := call(s, "GET", "/skills-market/search?q=a+b%7E&limit=3", "")
	want := `[{"name":"B","slug":"bee","source":"","installs":7,"author":null},` +
		`{"name":"A","slug":"a","source":"github/me/repo","installs":1,"author":"me"},` +
		`{"name":"C","slug":"c","source":"","installs":1,"author":null}]`
	if code != 200 || body != want || asked != "/api/search?q=a+b%7E&limit=3" {
		t.Errorf("%d %s asked %s", code, body, asked)
	}
	for _, bad := range []string{"nonsense", `{}`, `{"skills":[{"id":"a"}]}`, `{"skills":[{"id":"a","name":"A","source":null}]}`} {
		answer = bad
		if code, body := call(s, "GET", "/skills-market/search?q=x", ""); code != 502 ||
			body != `{"error":"HTTP request failed: error decoding response body","code":"MARKET_SEARCH_ERROR"}` {
			t.Errorf("%q: %d %s", bad, code, body)
		}
	}
	answer, status = "nope", 404
	if code, body := call(s, "GET", "/skills-market/search?q=x", ""); code != 502 ||
		body != `{"error":"API error: 404 Not Found - nope","code":"MARKET_SEARCH_ERROR"}` {
		t.Errorf("%d %s", code, body)
	}
}

func TestExpandEnv(t *testing.T) {
	lookup := func(name string) (string, bool) { return "C:/base", name == "LOCALAPPDATA" }
	if got := expandEnv(`%LOCALAPPDATA%\a %APPDATA%\b`, lookup); got != `C:/base\a %APPDATA%\b` {
		t.Error(got)
	}
}

func TestShortFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sep := string(os.PathSeparator)
	want := map[string]string{
		filepath.Join(home+"ice", "a", "b"): "…" + sep + filepath.Join(filepath.Base(home)+"ice", "a", "b"),
		sep:                                 "…", "": "…", "a" + sep + "b": "…" + sep + "a" + sep + "b",
	}
	if profile := paths.Home(); profile != "" { // on Windows not $HOME
		want[paths.Join(profile, ".claude/plugins/x")] = filepath.FromSlash("~/.claude/plugins/x")
	}
	for path, short := range want {
		if got := shortFolder(path); got != short {
			t.Errorf("%q -> %q, want %q", path, got, short)
		}
	}
}
