package git

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// What a proxy's 407 leads to: a second try, a sign-in as the logged-in user where
// the system can, or an error that says what is missing.
func TestProxyRefusal(t *testing.T) {
	var asked atomic.Int32
	refusals, challenge := int32(1), ""
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) <= refusals {
			w.Header().Set("Proxy-Authenticate", challenge)
			w.WriteHeader(http.StatusProxyAuthRequired)
		} else if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer proxy.Close()
	real := systemSignIn
	defer func() { systemSignIn = real; signInAt.Clear() }()
	signed := 0
	signIn := func(req *http.Request, _ *url.URL) (*http.Response, error) {
		signed++
		return &http.Response{StatusCode: 299, Body: http.NoBody, Request: req}, nil
	}

	for _, c := range []struct {
		name, method, url, challenge string
		refusals, asked              int32
		canSignIn                    bool
		status, signed               int
		want                         string
	}{
		{"now and then", "GET", "http://x.example/", "Basic", 1, 2, false, 200, 0, ""},
		{"now and then, tunnel", "HEAD", "https://x.example/", "Basic", 1, 2, false, 0, 0, "Forbidden"},
		{"password", "GET", "https://x.example/", "Basic", 9, 2, true, 0, 0, "asks for a password"},
		{"sign-in not possible", "GET", "https://x.example/", "NTLM", 9, 2, false, 0, 0, "only supports on Windows"},
		{"sign-in, tunnel", "GET", "https://x.example/", "Negotiate", 9, 1, true, 299, 1, ""},
		{"sign-in", "GET", "http://x.example/", "NTLM", 9, 1, true, 299, 1, ""},
		{"not repeated", "POST", "http://x.example/", "NTLM", 1, 1, true, 407, 0, ""},
	} {
		asked.Store(0)
		signInAt.Clear()
		refusals, challenge, signed = c.refusals, c.challenge, 0
		if systemSignIn = nil; c.canSignIn {
			systemSignIn = signIn
		}
		transport := ThroughProxy(&http.Transport{}).(proxied)
		at, _ := url.Parse(proxy.URL)
		transport.Proxy = http.ProxyURL(at)
		req, _ := http.NewRequest(c.method, c.url, nil)
		res, err := transport.RoundTrip(req)
		status, text := 0, ""
		if err != nil {
			text = err.Error()
		} else {
			status = res.StatusCode
			res.Body.Close()
		}
		if status != c.status || (c.want == "") != (err == nil) || !strings.Contains(text, c.want) || asked.Load() != c.asked || signed != c.signed {
			t.Errorf("%s: status %d, %q, asked %d times, signed in %d times", c.name, status, text, asked.Load(), signed)
		}
		transport.CloseIdleConnections()
	}
}
