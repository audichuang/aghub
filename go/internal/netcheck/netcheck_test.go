package netcheck

import (
	"os"
	"strings"
	"testing"
)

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
