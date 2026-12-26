package git

import (
	"strings"
	"testing"
)

func TestRedactURLUserinfo(t *testing.T) {
	for in, want := range map[string]string{
		"fatal: Authentication failed for 'https://user:ghp_SECRET@github.com/o/r.git'": "fatal: Authentication failed for 'https://***@github.com/o/r.git'",
		"https://github.com/o/r.git":                              "https://github.com/o/r.git",
		"a https://u:p@h/x b https://v:q@h/y":                     "a https://***@h/x b https://***@h/y",
		"https://user:p@ss@host/x":                                "https://***@host/x",
		"https://u:p/a?b#c@host/x":                                "https://***@host/x",
		"https://u:/secret@host/x":                                "https://***@host/x",
		"https://u:?secret@host/x":                                "https://***@host/x",
		"https://u:#secret@host/x":                                "https://***@host/x",
		"https://u:123/path@host/x":                               "https://***@host/x",
		"cloning https://github.com/o/r.git into /tmp/x?ref=main": "cloning https://github.com/o/r.git into /tmp/x?ref=main",
		"see https://h/x and a:b@c":                               "see https://h/x and a:b@c",
	} {
		if got := RedactURLUserinfo(in); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

func TestRedactSourceCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"alice:tok@host/o/r":                                     "***@host/o/r",
		"alice:tok@host":                                         "***@host",
		"git:ghp_SECRET@github.com:owner/repo.git":               "***@github.com:owner/repo.git",
		"git:tok/part@github.com:owner/repo.git":                 "***@github.com:owner/repo.git",
		"git:tok@part@github.com:owner/repo.git":                 "***@github.com:owner/repo.git",
		"https://alice:tok@host/o/r":                             "https://***@host/o/r",
		"git@github.com:owner/repo.git":                          "git@github.com:owner/repo.git",
		"owner/repo":                                             "owner/repo",
		"https://github.com/owner/repo":                          "https://github.com/owner/repo",
		"host/a:b@c":                                             "host/a:b@c",
		"https://user:SECRET TOKEN@git.example/acme/skills.git":  "https://***@git.example/acme/skills.git",
		"https://user:SECRET\tTOKEN@git.example/acme/skills.git": "https://***@git.example/acme/skills.git",
	} {
		if got := RedactSourceCredentials(in); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

func TestErrorsRedactUserinfo(t *testing.T) {
	const url = "https://user:ghp_SECRET@github.com/o/r.git"
	for _, err := range []error{
		cloneFailed("Fetch failed: could not read " + url),
		invalidURL(url),
		notHTTPS(url),
		destinationError("/tmp/x", "failed cloning "+url),
		restFallback("GET " + url),
	} {
		if s := err.Error(); strings.Contains(s, "ghp_SECRET") || strings.Contains(s, "user:") {
			t.Error(s)
		}
	}
}

func TestInjectCredentials(t *testing.T) {
	creds := Credentials{"myuser", "mytoken"}
	got := must(InjectCredentials("https://github.com/user/repo.git", creds))
	if got != "https://myuser:mytoken@github.com/user/repo.git" {
		t.Error(got)
	}
	if _, err := InjectCredentials("git@github.com:user/repo.git", creds); err == nil ||
		err.Error() != "URL parse error: relative URL without a base" {
		t.Error(err)
	}
	if _, err := InjectCredentials("ssh://git@github.com/user/repo", creds); err == nil ||
		err.Error() != "Not an HTTPS URL: ssh://***@github.com/user/repo" && err.Error() != "Not an HTTPS URL: ssh://git@github.com/user/repo" {
		t.Error(err)
	}
}

func TestReadCredentials(t *testing.T) {
	t.Setenv(UsernameEnv, "")
	t.Setenv(PasswordEnv, "")
	if ReadCredentials() != nil {
		t.Error("want nil")
	}
	t.Setenv(UsernameEnv, "testuser")
	t.Setenv(PasswordEnv, "testpass")
	if c := ReadCredentials(); c == nil || c.Username != "testuser" || c.Password != "testpass" {
		t.Errorf("%v", c)
	}
}
