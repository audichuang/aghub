package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// Windows' stack through a plain proxy; that it signs in is up to
// ci/windows-network.ps1, which has a proxy that asks for it.
func TestWinHTTP(t *testing.T) {
	var mu sync.Mutex
	var offered []string
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write(big)
		case "/moved":
			http.SetCookie(w, &http.Cookie{Name: "a", Value: "b"})
			http.Redirect(w, r, "/big", http.StatusFound)
		case "/sign-in":
			mu.Lock()
			offered = append(offered, r.Header.Get("Authorization"))
			mu.Unlock()
			w.Header()["Www-Authenticate"] = []string{"Negotiate", "NTLM"}
			w.WriteHeader(http.StatusUnauthorized)
		case "/hang":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			w.Header().Set("Seen", r.Method+" "+r.URL.String()+" "+r.Header.Get("Authorization")+" "+r.Header.Get("Cookie"))
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer proxy.Close()
	// A canceled request ends with these.
	stall := StallTimeout
	StallTimeout = 2 * time.Second
	defer func() { StallTimeout = stall }()
	at, _ := url.Parse(proxy.URL)
	send := func(ctx context.Context, method, path string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, method, "http://host.example"+path, nil)
		req.Header.Set("Authorization", "Basic abc")
		return systemSignIn(req, at)
	}

	res, err := send(t.Context(), "GET", "/big")
	if err != nil {
		t.Fatal(err)
	}
	got := sha256.New()
	n, err := io.Copy(got, res.Body)
	if err != nil || n != int64(len(big)) || !bytes.Equal(got.Sum(nil), func() []byte { s := sha256.Sum256(big); return s[:] }()) {
		t.Errorf("body: %d bytes, %v", n, err)
	}
	if res, err = send(t.Context(), "GET", "/moved"); err != nil || res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/big" {
		t.Errorf("redirect: %+v %v", res, err)
	}
	// A name without a dot is the intranet to Windows, which signs in there by itself.
	intranet, _ := http.NewRequest("GET", "http://intranet/sign-in", nil)
	if res, err = systemSignIn(intranet, at); err != nil || res.StatusCode != http.StatusUnauthorized || len(offered) != 1 || offered[0] != "" {
		t.Errorf("a web server was offered the user: %q %+v %v", offered, res, err)
	}
	if res, err = send(t.Context(), "HEAD", "/a%2Fb?c=d%20e"); err != nil || res.StatusCode != http.StatusTeapot ||
		res.Header.Get("Seen") != "HEAD http://host.example/a%2Fb?c=d%20e Basic abc" {
		t.Errorf("HEAD: %+v %v", res, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	if res, err = send(ctx, "GET", "/hang"); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := io.ReadAll(res.Body); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	req, _ := http.NewRequest("GET", "http://host.example/", nil)
	req.Header["X"] = []string{"a\r\nb: c"}
	if _, err := systemSignIn(req, at); err == nil || !strings.Contains(err.Error(), "invalid header") {
		t.Errorf("header with a line break: %v", err)
	}
	if _, err := send(t.Context(), "GET", "/"); err != nil {
		t.Error(err)
	}
}

func TestPACScript(t *testing.T) {
	served := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		io.WriteString(w, `function FindProxyForURL(url, host) {
			return dnsDomainIs(host, ".corp.example") ? "DIRECT" : "PROXY proxy.example:3128; PROXY other.example:8080"; }`)
	}))
	defer server.Close()
	settings := SystemProxy{PAC: server.URL + "/proxy.pac", HTTPS: "static.example:1"}
	for address, want := range map[string]string{
		"https://github.com/x":     "http://proxy.example:3128",
		"https://git.corp.example": "",
		"https://127.0.0.1":        "",
	} {
		target, _ := url.Parse(address)
		got, err := systemProxyFor(settings, target)
		if err != nil || (got == nil) != (want == "") || got != nil && got.String() != want {
			t.Errorf("%s: %v %v", address, got, err)
		}
	}
	if served == 0 {
		t.Error("the script was never read")
	}
	// With nothing to detect, the script that is named still counts.
	settings.Detect = true
	start := time.Now()
	target, _ := url.Parse("https://github.com")
	if got, err := systemProxyFor(settings, target); err != nil || got == nil || got.Host != "proxy.example:3128" {
		t.Errorf("detecting: %v %v", got, err)
	}
	t.Logf("detecting took %s", time.Since(start))
	settings.Detect = false
	// Without a script the other settings hold, and the reason can be told.
	settings.PAC = "http://127.0.0.1:1/none.pac"
	if got, err := systemProxyFor(settings, target); err != nil || got == nil || got.Host != "static.example:1" {
		t.Errorf("no script: %v %v", got, err)
	}
	if _, err := pacProxy(settings, target); err == nil {
		t.Error("no error for a script that is not there")
	}
}
