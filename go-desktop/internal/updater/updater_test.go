package updater

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/netproxy"
	"golang.org/x/crypto/blake2b"
)

// Made by "tauri signer" 2.12.4, the bundler's own, over "hello update".
const (
	tauriKey       = "dW50cnVzdGVkIGNvbW1lbnQ6IG1pbmlzaWduIHB1YmxpYyBrZXk6IDFDMDVERkJBREY4Qjg4MDEKUldRQmlJdmZ1dDhGSEJlOGJHZ0FxdlQ2ZWlEQ0hjak1RT0FLaFdmdldERURzRHBSMGZ6S25WZG8K"
	tauriSignature = "dW50cnVzdGVkIGNvbW1lbnQ6IHNpZ25hdHVyZSBmcm9tIHRhdXJpIHNlY3JldCBrZXkKUlVRQmlJdmZ1dDhGSEVOTkFRVDhKblFWeTNIQmtZNVBqeVNrTEh3KzdrZVQyMFpYR3ZjdHhITVpETEsyTDhnRHRiWTM4b3hSTXptVG5OVUltU2ZhZ0ZSb21WOXMvRVNQWmdJPQp0cnVzdGVkIGNvbW1lbnQ6IHRpbWVzdGFtcDoxNzk4MjM4MTE3CWZpbGU6YWdodWIuYXBwLnRhci5negl2ZXJzaW9uOjIuNDUuMApodGdVWDhpOXJGekwydDMydStMM0trZUJ0cFcwN2NheFp6TGZWc09BWjlXejZ2bjVCSVJENXhLZVp0WG50Tk5mclRIcWcxN09razRKd1lzc2JwVUpBdz09Cg=="
)

// newKey is a minisign key pair whose signer signs as version.
func newKey(t *testing.T) (public string, sign func(file []byte, version string) string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	id := "\x01\x02\x03\x04\x05\x06\x07\x08"
	public = b64([]byte("untrusted comment: test\n" + b64([]byte("Ed"+id+string(pub))) + "\n"))
	return public, func(file []byte, version string) string {
		digest := blake2b.Sum512(file)
		sig := ed25519.Sign(priv, digest[:])
		comment := "timestamp:1\tfile:x\tversion:" + version
		global := ed25519.Sign(priv, append(bytes.Clone(sig), comment...))
		return b64([]byte("untrusted comment: test\n" + b64([]byte("ED"+id+string(sig))) +
			"\ntrusted comment: " + comment + "\n" + b64(global) + "\n"))
	}
}

// feed serves latest.json for one artifact, which serve answers.
func feed(t *testing.T, version, signature string, serve http.HandlerFunc) (endpoint string) {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version": version, "notes": "", "pub_date": "2026-12-26T00:00:00Z",
			"platforms": map[string]any{"test-app": map[string]string{"url": server.URL + "/file", "signature": signature}},
		})
	})
	mux.HandleFunc("/file", serve)
	return server.URL + "/latest.json"
}

func send(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
}

func fetch(t *testing.T, endpoint, key string) (body []byte, percents []int, err error) {
	t.Helper()
	u, err := check(context.Background(), endpoint, "2.44.3", []string{"test-app"})
	if err != nil {
		return nil, nil, err
	}
	path, err := u.download(context.Background(), t.TempDir(), key, func(p int) { percents = append(percents, p) })
	if err != nil {
		return nil, percents, err
	}
	body, err = os.ReadFile(path)
	return body, percents, err
}

func TestTakesWhatTauriSigned(t *testing.T) {
	body, percents, err := fetch(t, feed(t, "v2.45.0", tauriSignature, send([]byte("hello update"))), tauriKey)
	if err != nil || string(body) != "hello update" {
		t.Fatalf("%q %v", body, err)
	}
	if len(percents) == 0 || percents[len(percents)-1] != 100 {
		t.Errorf("progress %v", percents)
	}
}

func TestRefuses(t *testing.T) {
	file := bytes.Repeat([]byte("release "), 50_000)
	key, sign := newKey(t)
	other, _ := newKey(t)
	good := sign(file, "2.45.0")
	raw, _ := base64.StdEncoding.DecodeString(good)
	relabelled := base64.StdEncoding.EncodeToString(bytes.Replace(raw, []byte("version:2.45.0"), []byte("version:2.46.0"), 1))
	for name, c := range map[string]struct {
		version, signature, key string
		serve                   http.HandlerFunc
		want                    string
	}{
		"another key":       {"2.45.0", good, other, send(file), errSignature.Error()},
		"a changed file":    {"2.45.0", good, key, send(append(bytes.Clone(file), 'x')), errSignature.Error()},
		"an old release":    {"2.46.0", good, key, send(file), "not signed as version 2.46.0"},
		"a changed comment": {"2.46.0", relabelled, key, send(file), errSignature.Error()},
		"no signature":      {"2.45.0", "", key, send(file), errSignature.Error()},
		"a missing file":    {"2.45.0", good, key, http.NotFound, "404"},
		"a download cut short": {"2.45.0", good, key, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "400000")
			_, _ = w.Write(file[:100_000])
		}, "download interrupted"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := fetch(t, feed(t, c.version, c.signature, c.serve), c.key); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%v, want %q", err, c.want)
			}
		})
	}
}

func TestADownloadThatStopsIsGivenUp(t *testing.T) {
	old := stall
	stall = 100 * time.Millisecond
	t.Cleanup(func() { stall = old })
	file := []byte("release")
	key, sign := newKey(t)
	_, _, err := fetch(t, feed(t, "2.45.0", sign(file, "2.45.0"), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "7")
		_, _ = w.Write(file[:3])
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}), key)
	if err == nil || !strings.Contains(err.Error(), "stopped answering") {
		t.Error(err)
	}
}

func TestOffersOnlyNewerVersions(t *testing.T) {
	for _, c := range []struct {
		remote, current string
		offered         bool
	}{
		{"2.45.0", "2.44.3", true}, {"v2.44.10", "2.44.9", true}, {"2.45.0", "2.45.0-rc.1", true},
		{"2.45.0-rc.10", "2.45.0-rc.9", true}, {"2.45.0-rc.1", "2.45.0-1", true}, {"2.45.0-rc.1.1", "2.45.0-rc.1", true},
		{"2.44.3", "2.44.3", false}, {"2.44.2", "2.44.3", false}, {"1.99.99", "2.0.0", false},
		{"2.45.0-rc.1", "2.45.0", false}, {"2.45.0+build", "2.45.0", false},
	} {
		u, err := check(context.Background(), feed(t, c.remote, tauriSignature, nil2), c.current, []string{"test-app"})
		if err != nil || (u != nil) != c.offered {
			t.Errorf("%s over %s: offered %v, %v", c.remote, c.current, u != nil, err)
		}
	}
	if _, err := check(context.Background(), feed(t, "2.45", tauriSignature, nil2), "2.44.3", nil); err == nil {
		t.Error("2.45 is taken for a version")
	}
	if _, err := check(context.Background(), feed(t, "2.45.0", tauriSignature, nil2), "2.44.3", []string{"plan9-x"}); err == nil || !strings.Contains(err.Error(), "plan9-x") {
		t.Errorf("no artifact for this system: %v", err)
	}
}

func nil2(http.ResponseWriter, *http.Request) {}

func TestPlainHTTPIsRefused(t *testing.T) {
	if _, err := check(context.Background(), "http://example.com/latest.json", "1.0.0", nil); err == nil || !strings.Contains(err.Error(), "https") {
		t.Error(err)
	}
	server := httptest.NewServer(http.RedirectHandler("http://example.com/latest.json", http.StatusFound))
	defer server.Close()
	if _, err := check(context.Background(), server.URL, "1.0.0", nil); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("a redirect to plain HTTP: %v", err)
	}
}

func TestAProxyThatAsksOnceIsAskedAgain(t *testing.T) {
	asked := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if asked++; asked == 1 {
			w.Header().Set("Proxy-Authenticate", "Basic")
			w.WriteHeader(http.StatusProxyAuthRequired)
		}
	}))
	defer proxy.Close()
	at, _ := url.Parse(proxy.URL)
	res, err := (&http.Client{Transport: throughProxy(http.ProxyURL(at))}).Get("http://x.example/")
	if err != nil || res.StatusCode != 200 || asked != 2 {
		t.Errorf("%v %v, asked %d times", res, err, asked)
	}
}

// ci/upgrade/proxy.ps1 runs this behind a proxy that wants the Windows user's
// sign-in: the published release is found, downloaded and verified.
func TestThroughASignInProxy(t *testing.T) {
	if os.Getenv("AGHUB_SIGN_IN_PROXY") == "" {
		t.Skip("needs the proxy of ci/upgrade/proxy.ps1")
	}
	endpoint, key := shipped(t)
	if res, err := (&http.Client{Transport: netproxy.Transport()}).Get(endpoint); err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
		t.Fatalf("the proxy asks for no sign-in: %v %v", res, err)
	}
	u, err := check(t.Context(), endpoint, "0.0.1", platformKeys("windows", "amd64"))
	if err != nil {
		t.Fatal(err)
	}
	last := 0
	path, err := u.download(t.Context(), t.TempDir(), key, func(percent int) { last = percent })
	if err != nil || last != 100 {
		t.Fatalf("%d%%, %v", last, err)
	}
	t.Logf("version %s verified: %s", u.Version, filepath.Base(path))
}

// shipped is the endpoint and key of the Tauri configuration.
func shipped(t *testing.T) (endpoint, key string) {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash("../../../crates/desktop/src-tauri/tauri.conf.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Plugins struct {
			Updater struct {
				Pubkey    string
				Endpoints []string
			}
		}
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c.Plugins.Updater.Endpoints[0], c.Plugins.Updater.Pubkey
}

// The app is only updated by a build that names a key the updater can read.
func TestReadsTheShippedKey(t *testing.T) {
	_, key := shipped(t)
	lines, err := decodeLines(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := decodeKey(lines[len(lines)-1], ed25519.PublicKeySize); err != nil {
		t.Error(err)
	}
}
