package git

import (
	"runtime"
	"strings"
	"testing"
)

func TestNormalizeRepoSourceFromURL(t *testing.T) {
	for _, in := range []string{
		"https://github.com/vercel-labs/agent-skills.git",
		"git@github.com:vercel-labs/agent-skills.git",
	} {
		if got, _ := NormalizeRepoSourceFromURL(in); got != "vercel-labs/agent-skills" {
			t.Errorf("%s -> %q", in, got)
		}
	}
}

func TestResolveRemoteSource(t *testing.T) {
	const skills = "https://github.com/vercel-labs/agent-skills.git"
	for _, c := range []struct {
		in, source, url string
		kind            RemoteSourceType
	}{
		{"vercel-labs/agent-skills", "vercel-labs/agent-skills", skills, SourceGithub},
		{"github:vercel-labs/agent-skills", "vercel-labs/agent-skills", skills, SourceGithub},
		{"git://github.com/vercel-labs/agent-skills.git", "vercel-labs/agent-skills", "git://github.com/vercel-labs/agent-skills.git", SourceGithub},
		{"git://user:SECRET@github.com/o/r.git", "o/r", "git://github.com/o/r.git", SourceGithub},
		{"ssh://git:SECRET@github.com/vercel-labs/agent-skills.git", "vercel-labs/agent-skills", "ssh://git@github.com/vercel-labs/agent-skills.git", SourceGithub},
		{"git:SECRET@github.com:vercel-labs/agent-skills.git", "vercel-labs/agent-skills", "git@github.com:vercel-labs/agent-skills.git", SourceGithub},
		{"ssh://u:SECRET@host/repo", "ssh://u@host/repo", "ssh://u@host/repo", SourceGit},
		{"ssh://u@host/repo", "ssh://u@host/repo", "ssh://u@host/repo", SourceGit},
		{"HTTPS://GitHub.com:443/O/R/../R2.git", "O/R2", "https://github.com/O/R2.git", SourceGithub},
		{"https://gitlab.com/g/sub/r", "g/sub/r", "https://gitlab.com/g/sub/r", SourceGitlab},
		{"https:o/r", "https://o/r", "https://o/r", SourceGit},
		{"https://h", "https://h/", "https://h/", SourceGit},
		{"a b/c d", "a b/c d", "https://github.com/a%20b/c%20d.git", SourceGithub},
		{"o/r@v1", "o/r@v1", "https://github.com/o/r@v1.git", SourceGithub},
		{"a/b.git.git", "a/b", "https://github.com/a/b.git", SourceGithub},
		{"a/./b", "a/b", "https://github.com/a/b.git", SourceGithub},
		// Recorded from aghub-cli 2.44.3 (locks written through a fake ssh).
		{"bob@GitHub.com:o/r.git", "o/r", "bob@github.com:o/r.git", SourceGithub},
		{"github.com:o/r", "o/r", "github.com:o/r", SourceGithub},
		{"bob@Host.COM:/abs/x/y", "abs/x/y", "bob@host.com:/abs/x/y", SourceGit},
		{"bob@host.com:/~u/o/r", "~u/o/r", "bob@host.com:~u/o/r", SourceGit},
		{"bob@host.com:solo", "bob@host.com:solo", "bob@host.com:solo", SourceGit},
		{"bob@host.com:a b/c%20d", "a b/c%20d", "bob@host.com:a b/c%20d", SourceGit},
		{"gitlab.com:g/sub/r.git/", "g/sub/r", "gitlab.com:g/sub/r.git/", SourceGitlab},
		{"c:o/r", "o/r", "c:o/r", SourceGit},
		{"bob@host:22:o/r", "22:o/r", "bob@host:22:o/r", SourceGit},
		{"@host:o/r", "o/r", "@host:o/r", SourceGit},
		{"u:@host:o/r", "@host:o/r", "u:@host:o/r", SourceGit},
		{"bob@host?q:o/r", "o/r", "bob@host?q:o/r", SourceGit},
		{"Bücher.de:o/r", "o/r", "Bücher.de:o/r", SourceGit},
		{"bob@[host]:o/r", "o/r", "bob@host:o/r", SourceGit},
		{"a@b@host.com:o/r", "o/r", "a@b@host.com:o/r", SourceGit},
		{"git::SECRET@host:o/r", "o/r", "git@host:o/r", SourceGit},
		{" bob@host:o/r ", "o/r", "bob@host:o/r", SourceGit},
		{"HOST:/", "HOST:/", "host:/", SourceGit},
	} {
		r, err := ResolveRemoteSource(c.in)
		// Both start with a drive there, so they are local paths.
		if runtime.GOOS == "windows" && (c.in == "c:o/r" || c.in == "u:@host:o/r") {
			if err == nil || !strings.HasPrefix(err.Error(), "Invalid GitHub shorthand '") {
				t.Errorf("%q: %v", c.in, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if r.Source != c.source || r.SourceURL != c.url || r.CloneURL != c.url || r.SourceType != c.kind {
			t.Errorf("%q = %q %q %q, want %q %q %q", c.in, r.Source, r.SourceURL, r.SourceType, c.source, c.url, c.kind)
		}
	}
}

// gix calls "1:" a drive on Windows and std::path does not, so this is shorthand
// there and nowhere else.
func TestNonLetterDrive(t *testing.T) {
	r, err := ResolveRemoteSource("1:o/r")
	if windows := runtime.GOOS == "windows"; err != nil || (r.Source == "1:o/r" && r.SourceType == SourceGithub) != windows {
		t.Error(r, err)
	}
}

// Every one of these is "Invalid GitHub shorthand" in aghub-cli 2.44.3.
func TestResolveRejects(t *testing.T) {
	for _, in := range []string{
		"./vercel-labs/agent-skills", "a/b/c", "./a/b", "/abs/path", "a", "a/../b", "a/.git",
		"https://ho st/o/r", "::", "a:", "host:", "https://github.com:99999/o/r", "https://[::1/o/r",
		"https://exa%mple/o/r", "https://", "github:o", "github:o/r/x", "my host:o/r/x", "bob@:o/r/x",
		"bob@host.com/x:o/r", "bob@[::1]:o/r/x", "a\\b:o/r/x", "bob@:o", "bob@h st:o/r/x", "bob@ho\tst:o/r/x",
	} {
		_, err := ResolveRemoteSource(in)
		if err == nil || err.Error() != "Invalid GitHub shorthand '"+in+"'" {
			t.Errorf("%q: %v", in, err)
		}
	}
	for _, in := range []string{"ssh://u:SECRET TOKEN@host/repo", "https://u:SECRET\tTOKEN@ho st/o/r", "https://u:SECRET@/o/r"} {
		if _, err := ResolveRemoteSource(in); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// WHATWG acceptance that the oracle showed: these fail or pass as URLs.
func TestParseWebURLErrors(t *testing.T) {
	for in, want := range map[string]error{
		"git@github.com:o/r":           errRelativeURL,
		"https://ho st/o":              errIDNA,
		"https://exa%mple/o":           errIDNA,
		"foo://ho st/o":                errDomain,
		"https://999.999.999.999/o/r":  errIPv4,
		"https://u:p@/o/r":             errEmptyHost,
		"https://":                     errEmptyHost,
		"https://github.com:99999/o/r": errPort,
		"https://[::1/o/r":             errIPv6,
		"ssh://git@host:org/repo":      errPort,
		"https://CORP\\alice:PW@tfs/x": nil,
		"ssh://u:p/w@host/x":           errPort,
		"github.com:o/r":               nil,
		// Punycode that decodes to a control, and a private-use code point.
		"https://a.xn--a/v1":   errIDNA,
		"https://\ue000.com":   errIDNA,
		"https://xn--ls8h.com": nil,
		// Not NFC, a mapped code point, and no code point at all.
		"https://xn--cafe-yvc.com": errIDNA,
		"https://xn--wba.com":      errIDNA,
		"https://xn---9ca.com":     errIDNA,
		"https://xn--a-.com":       errIDNA,
		"https://\uff58n--é.com":   errIDNA,
		// A leading mark, joiners in and out of context, bidi rules.
		"https://\u0301a.com":             errIDNA,
		"https://a\u200db.com":            errIDNA,
		"https://\u0915\u094d\u200d.com":  nil,
		"https://\u0628\u200c\u0628.com":  nil,
		"https://a\u200c\u0628.com":       errIDNA,
		"https://\u05d0a.com":             errIDNA,
		"https://1a.\u05d0":               errIDNA,
		"https://a1.\u05d0":               nil,
		"https://\u05d01\u0660\u05d0.com": errIDNA,
		"https://xn--" + punycodeEncode([]rune(strings.Repeat("é", 1000))): nil,
		"https://xn--" + punycodeEncode([]rune(strings.Repeat("é", 1001))): errIDNA,
	} {
		if _, err := parseWebURL(in); err != want {
			t.Errorf("%q: %v, want %v", in, err, want)
		}
	}
}

func TestSourceHasCredentials(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"ssh://git@gitlab.corp/group/repo.git", false},
		{"ssh://git@host:org/repo", false},
		{"git@github.com:o/r.git", false},
		{"git://host:9418/o/r@v1", false},
		{"https://host:8443/o/r@v1", false},
		{"https://github.com/o/r.git", false},
		{"o/r", false},
		{"github:o/r", false},
		{"gitlab:group/repo", false},
		{"C:\\Users\\a@b\\skills", false},
		{"/home/a@b/skills", false},
		{"https://u:TOK@h/o/r", true},
		{"https://TOK@github.com/o/r.git", true},
		{"git://u:S@h/o/r", true},
		{"ssh://git:PW@h/o/r", true},
		{"u:TOK@git.example.com:o/r.git", true},
		{"git:tok/part@github.com:o/r.git", true},
		{"git:tok@part@github.com:o/r.git", true},
		{"alice:TOK@host/o/r", true},
		{"alice:tok@host", true},
		{":TOK@host:o/r", true},
		{"codecommit::https://u:TOK@host/r", true},
		{"https://u:p/a?b#c@host/x", true},
		{"ssh://git:SEC/RET@gitlab.corp/group/repo.git", true},
		{"ssh://git:p?w@h/o/r", true},
		{"ssh://u:p/w@host/x", true},
		{"u:/TOK@host:o/r", true},
		{"me@corp.com:TOK@host:o/r", true},
		{"me@corp.com:TOK@host/o/r", true},
		{"me@corp.com:TOK@host", true},
		{"u:tok/part@host", true},
		{"u:tok\\part@host", true},
		{"u:/TOK@host", true},
		{"u:tok/a@b@host", true},
		{"git@github.com:o/r@v1", true},
		{"git.example.com:o/r@v1", true},
		{"C:/Users/a@b/skills", true},
		{"https://CORP\\alice:PW@tfs.corp/tfs/coll/_git/repo", true},
		{"HTTPS://SEK\\RT@host/o/r", true},
		{"ssh://me@corp.com:PW/SECRET@host/o/r", true},
		{"ssh://me@corp.com:PW#SECRET@host/o/r", true},
		{"https://u:/PW@host/o/r", true},
		{"git://u:/PW@host/o/r", true},
		{"file://u:/PW@host/o/r", true},
		{"a:\\PW@host:o/r.git", true},
		{"C:\\x:PW@host:o/r.git", true},
		{"codecommit::ssh://u:S@h/r", true},
		{"git://u:12/PW@host/o/r", true},
		{"u:\\PW@host/o/r", true},
		{"https://user:SECRET TOKEN@git.example/acme/skills.git", true},
		{"https://user:SECRET\tTOKEN@git.example/acme/skills.git", true},
		{"ssh://git:SECRET TOKEN@host/o/r", true},
	} {
		if got := SourceHasCredentials(c.in); got != c.want {
			t.Errorf("SourceHasCredentials(%q) = %v", c.in, got)
		}
	}
}

func TestStripSourceCredentials(t *testing.T) {
	for _, in := range []string{
		"git://host:9418/o/r@v1", "https://host:8443/o/r@v1", "C:\\Users\\a@b\\skills", "ssh://git@gitlab.corp/group/repo.git",
	} {
		if got := StripSourceCredentials(in); got != in {
			t.Errorf("clean source rewritten: %q -> %q", in, got)
		}
	}
	if got := StripSourceCredentials(":TOK@host:o/r"); got != "***@host:o/r" {
		t.Errorf("got %q", got)
	}
	for in, secret := range map[string]string{
		":TOK@host:o/r": "TOK", "https://u:TOK@h/o/r": "TOK", "ssh://git:PW@h/o/r": "PW",
		"u:TOK@git.example.com:o/r.git": "TOK", "alice:TOK@host/o/r": "TOK", "codecommit::https://u:TOK@host/r": "TOK",
		"me@corp.com:TOK@host/o/r": "TOK", "me@corp.com:TOK@host": "TOK", "u:tok/part@host": "tok/part", "u:/TOK@host": "TOK",
		"https://user:SECRET TOKEN@git.example/acme/skills.git":  "SECRET",
		"https://user:SECRET\tTOKEN@git.example/acme/skills.git": "SECRET",
		"git:TOK@part@github.com:o/r.git":                        "part",
	} {
		if got := StripSourceCredentials(in); strings.Contains(got, secret) {
			t.Errorf("%q -> %q", in, got)
		}
	}
	for in, want := range map[string]string{
		"https://u:TOK@git.example.com/o/r.git": "https://git.example.com/o/r.git",
		"https://TOK@github.com/o/r.git":        "https://github.com/o/r.git",
		"ssh://git@github.com/o/r.git":          "ssh://git@github.com/o/r.git",
		"ssh://git:TOK@github.com/o/r.git":      "ssh://git@github.com/o/r.git",
		"o/r":                                   "o/r",
		"https://u:TOK@host:8443/o/r@v1":        "https://host:8443/o/r@v1",
	} {
		if got := StripSourceCredentials(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	if got := StripSourceCredentials("u:TOK@git.example.com:o/r.git"); strings.Contains(got, "TOK") || !strings.Contains(got, "u@git.example.com") {
		t.Errorf("got %q", got)
	}
	if _, ok := stripSCPLikePassword("git@host:o/r@ref:sub"); ok {
		t.Error("a path '@' and ':' is not a password")
	}
}

func TestResolvedSourcesCarryNoPassword(t *testing.T) {
	for _, in := range []string{
		"https://user:SECRET@github.com/o/r.git", "https://u:SECRET@git.corp/skills.git", "https://u:SECRET@git.corp",
		"https://u:SECRET@git.corp/o/.git", "https://SECRET@git.corp/skills.git", "ssh://u:SECRET@host/repo", "git://u:SECRET@host/repo",
	} {
		r, err := ResolveRemoteSource(in)
		check(t, err)
		for _, out := range []string{r.Source, r.SourceURL, r.CloneURL, r.LockSource()} {
			if strings.Contains(out, "SECRET") || strings.Contains(out, "user:") {
				t.Errorf("%q -> %q", in, out)
			}
		}
	}
	for in, want := range map[string]string{
		"git:TOK@part@github.com:o/r.git": "git@github.com:o/r.git",
		"u:TOK@git.example.com:o/r@v1":    "u@git.example.com:o/r@v1",
	} {
		r, err := ResolveRemoteSource(in)
		check(t, err)
		if r.SourceURL != want {
			t.Errorf("%q -> %q", in, r.SourceURL)
		}
	}
}

func TestNormalizeTFSCloneURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://pialm01/tfs/DefaultCollection/IVTLXITP01-ITP/_git/ops-tools.git": "https://pialm01/tfs/DefaultCollection/IVTLXITP01-ITP/_git/ops-tools",
		"https://host/col/_git/repo.git/":                                         "https://host/col/_git/repo",
		"https://host/col/_git/repo.git//":                                        "https://host/col/_git/repo",
		"https://host/col/_git/repo":                                              "https://host/col/_git/repo",
		"https://github.com/owner/repo.git":                                       "https://github.com/owner/repo.git",
		"":                                                                        "",
	} {
		if got := NormalizeTFSCloneURL(in); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
}
