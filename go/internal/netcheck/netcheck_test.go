package netcheck

import (
	"os"
	"strings"
	"testing"
)

// The window words the advice by code, so no line may come without one.
func TestEveryLineOfAdviceHasItsCode(t *testing.T) {
	for _, tc := range []struct {
		ok      [3]bool
		slow    bool
		schemes []string
		refused bool
		want    string
	}{
		{ok: [3]bool{true, true, true}, want: "useApiThenGit"},
		{ok: [3]bool{false, true, false}, want: "useGit"},
		{ok: [3]bool{true, false, true}, want: "useApiAndZip"},
		{ok: [3]bool{false, false, true}, want: "useZip"},
		{ok: [3]bool{true, false, true}, slow: true, want: "gitSlow"},
		{ok: [3]bool{true, false, false}, refused: true, want: "apiOnly importByHand proxyPassword"},
	} {
		r := Report{Proxy: Proxy{AuthSchemes: tc.schemes}}
		for _, ok := range tc.ok {
			r.Routes = append(r.Routes, Route{OK: ok})
		}
		r.Routes[1].slow = tc.slow
		r.networkAdvice(tc.refused)
		var codes []string
		for _, note := range r.Notes {
			codes = append(codes, note.Code)
		}
		if got := strings.Join(codes, " "); got != tc.want || len(r.Notes) != len(r.Advice) {
			t.Errorf("codes %q for %d lines, want %q", got, len(r.Advice), tc.want)
		}
	}
}

func TestShareableNamesNoOne(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	r := Report{
		Proxy:  Proxy{Source: "environment", URL: "http://alice:***@proxy.corp:8080", PACURL: "file://" + home + "/proxy.pac?token=s3cret"},
		Routes: []Route{{Route: "git-https", Detail: "fatal: unable to access 'https://bob:hunter2@host/': " + home + "/.gitconfig"}},
		Advice: []string{"could not be used (Get \"http://pac.corp/p.pac?token=s3cret\": timeout)"},
	}
	text := r.Shareable().Text()
	for _, secret := range []string{"alice", "hunter2", "bob:", "s3cret", home} {
		if strings.Contains(text, secret) {
			t.Errorf("%q in %s", secret, text)
		}
	}
	for _, kept := range []string{"proxy.corp:8080", "host/", "git-https", "~/.gitconfig", "http://pac.corp/p.pac\": timeout"} {
		if !strings.Contains(text, kept) {
			t.Errorf("%q missing in %s", kept, text)
		}
	}
	if r.Routes[0].Detail == r.Shareable().Routes[0].Detail {
		t.Error("the report itself must keep its detail")
	}
}
