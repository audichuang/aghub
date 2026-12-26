package parity

// Networks that block git (#120): every one of them must leave the very files
// and lock git would.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type network struct {
	name   string
	policy policy
	git    string // "works" (through the proxy), "fails" or "403"
	login  string // in HTTPS_PROXY
	token  string // GITHUB_TOKEN
	stall  string // seconds
}

// sandbox builds one machine on n.
func (g *fakeGithub) sandbox(t *testing.T, base, name string, n network) *sandbox {
	t.Helper()
	g.set(n.policy)
	s := newSandbox(t, base, fmt.Sprintf("%s%d", name, g.sandboxes.Add(1)))
	at := g.proxy
	if n.login != "" {
		at = n.login + "@" + at
	}
	for key, value := range map[string]string{
		"HTTPS_PROXY": "http://" + at, "NO_PROXY": "", "AGHUB_TEST_CA": g.ca, "GODEBUG": "x509usefallbackroots=1",
		"GIT_SSL_CAINFO": g.ca, "GIT_CONFIG_NOSYSTEM": "1", "AGHUB_TEST_STALL": n.stall,
	} {
		s.Vars[key] = value
	}
	if n.policy.slowGit > 0 {
		s.Vars["AGHUB_TEST_REACH"] = "1"
	}
	if n.token != "" {
		s.Vars["GITHUB_TOKEN"] = n.token
	}
	if n.stall != "" { // for the git-remote-https a killed git leaves behind
		s.Vars["GIT_HTTP_LOW_SPEED_LIMIT"], s.Vars["GIT_HTTP_LOW_SPEED_TIME"] = "1", "5"
	}
	switch n.git {
	case "fails":
		stubGit(s, "git: blocked by policy")
	case "403": // as when the proxy lets nothing of git's through
		stubGit(s, "fatal: unable to access https://github.com/: The requested URL returned error: 403")
	case "works":
		path, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		s.Vars["PATH"] += string(os.PathListSeparator) + filepath.Dir(path)
		config := filepath.Join(s.Root, "gitconfig")
		// Git for Windows would otherwise ask the Windows store, not the file.
		if runtime.GOOS == "windows" {
			s.write(config, "[http]\n\tsslBackend = openssl\n")
		} else {
			s.write(config, "")
		}
		s.Vars["GIT_CONFIG_GLOBAL"] = config
	}
	return s
}

// stubGit puts a git first on PATH that only fails with message.
func stubGit(s *sandbox, message string) {
	bin := filepath.Join(s.Root, "bin")
	file, content := filepath.Join(bin, "git"), "#!/bin/sh\necho \""+message+"\" >&2\nexit 1\n"
	if runtime.GOOS == "windows" {
		file, content = file+".bat", "@echo off\r\necho "+message+" 1>&2\r\nexit /b 1\r\n"
		s.Vars["PATH"] = bin + string(os.PathListSeparator) + s.Vars["PATH"]
	}
	s.write(file, content)
	if err := os.Chmod(file, 0o755); err != nil {
		s.t.Fatal(err)
	}
}

// line splits args at spaces, but not at those in the sandbox's own path.
func (s *sandbox) line(args string) []string {
	out := line(strings.ReplaceAll(args, s.Root, "<ROOT>"))
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], "<ROOT>", s.Root)
	}
	return out
}

// succeed runs the Go build and expects success.
func succeed(s *sandbox, args string) result {
	s.t.Helper()
	started := time.Now()
	r := s.exec(goBin, s.line(args)...)
	s.t.Logf("%s: %v", args, time.Since(started).Round(time.Millisecond))
	if r.code != 0 {
		s.t.Fatalf("%s: exit %d\nstdout: %s\nstderr: %s", args, r.code, r.stdout, r.stderr)
	}
	return r
}

func expect(t *testing.T, r result, args string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(r.stdout+r.stderr, want) {
			t.Errorf("%s: no %q in\nstdout: %s\nstderr: %s", args, want, r.stdout, r.stderr)
		}
	}
}

func skillFiles(version string) map[string]string {
	files := map[string]string{
		"skills/alpha/SKILL.md":        skillMD("alpha", version),
		"skills/alpha/scripts/run.sh*": "#!/bin/sh\necho " + version + "\n",
		"skills/beta/SKILL.md":         skillMD("beta", "v1"),
		"skills/beta/data.bin":         strings.Repeat("\x00\r\n data", 40_000),
		"skills/beta/.gitignore":       "*.tmp\n",
		// Left out of the ZIP, but from nowhere a skill is.
		".gitattributes": ".gitattributes export-ignore\n/tests export-ignore\n*.sh text eol=lf\n",
		"tests/only.txt": "not downloaded\n",
	}
	// Both routes refuse a link on Windows.
	if runtime.GOOS != "windows" {
		files["skills/alpha/manual@"] = "SKILL.md"
	}
	return files
}

const (
	note    = "note: fetched o/r as a ZIP, because git did not get through: "
	install = "source sync o/r -g --install-missing --yes --json"
	check_  = "check skills --online --json -g"
	diff    = "source diff o/r --json -g"
	apply   = "apply-update skills --outdated --yes --json -g"
)

// lifecycle installs, checks, moves upstream and updates, returning what is on
// disk after the install and after the update.
func lifecycle(t *testing.T, g *fakeGithub, s *sandbox, first, second string) (string, string) {
	t.Helper()
	g.reset("r", first)
	succeed(s, install)
	before := installedTree(s)
	r := succeed(s, check_)
	if strings.Count(r.stdout, `"status": "upToDate"`) != 2 {
		t.Errorf("check after install: %s%s", r.stdout, r.stderr)
	}
	g.reset("r", second)
	expect(t, succeed(s, check_), check_, `"status": "updateAvailable"`, `"status": "upToDate"`)
	expect(t, succeed(s, diff), diff, `"state": "installedOutdated"`, `"state": "installedCurrent"`)
	expect(t, succeed(s, apply), apply, `"success": true`)
	expect(t, succeed(s, check_), check_, `"status": "upToDate"`)
	return before, installedTree(s)
}

func TestBlockedNetworks(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	g := newFakeGithub(t)
	first := g.commit("r", skillFiles("v1"))
	second := g.commit("r", map[string]string{
		"skills/alpha/SKILL.md": skillMD("alpha", "v2"), "skills/alpha/added.txt": "new\n",
	})
	base := tempBase(t)
	apiBlocked := map[string]bool{"api.github.com": true}
	rawBlocked := map[string]bool{"api.github.com": true, "raw.githubusercontent.com": true}

	// What git produces is the reference for every other network.
	s := g.sandbox(t, base, "o", network{policy: policy{block: apiBlocked}, git: "works"})
	wantBefore, wantAfter := lifecycle(t, g, s, first, second)
	if slices.Contains(g.asked(), "codeload.github.com") {
		t.Fatal("the reference was not fetched by git")
	}
	s.wipe()
	// And what `source sync --update` leaves, for the manual import.
	s = g.sandbox(t, base, "o", network{policy: policy{block: apiBlocked}, git: "works"})
	g.reset("r", first)
	succeed(s, install)
	g.reset("r", second)
	succeed(s, "source sync o/r -g --update --yes --json")
	wantSynced := installedTree(s)
	s.wipe()
	if !strings.Contains(wantBefore, "run.sh") || !strings.Contains(wantAfter, "added.txt") || wantBefore == wantAfter {
		t.Fatalf("the reference install is not what was expected:\n%s\n%s", wantBefore, wantAfter)
	}

	for _, n := range []network{
		// The reported case: REST resolves, then hands over to a git that fails.
		{name: "git blocked, API quota short", git: "fails", policy: policy{apiQuota: 1}},
		{name: "git and API blocked", git: "fails", policy: policy{block: apiBlocked}},
		{name: "black hole", git: "works", stall: "2", policy: policy{blackhole: apiBlocked, deadGit: true}},
		{name: "proxy required", git: "works"},
		// With a token the same words could mean that it was refused.
		{name: "git refused, with a token", git: "403", token: "ghp_x", policy: policy{block: apiBlocked}},
		{name: "407 now and then", git: "fails", policy: policy{block: apiBlocked, flaky: true}},
		{name: "proxy with a password", git: "fails", login: "bob:s3cret", policy: policy{login: "bob:s3cret", block: apiBlocked}},
	} {
		t.Run(n.name, func(t *testing.T) {
			s := g.sandbox(t, base, "g", n)
			defer s.wipe()
			before, after := lifecycle(t, g, s, first, second)
			if before != wantBefore {
				t.Errorf("install differs from git's\n--- git\n%s\n--- here\n%s", wantBefore, before)
			}
			if after != wantAfter {
				t.Errorf("update differs from git's\n--- git\n%s\n--- here\n%s", wantAfter, after)
			}
		})
	}

	// What doctor asks for: without it every download of its probe fails.
	if _, err := exec.Command("git", "clone", "-q", "--bare", filepath.Join(g.Root, "o", "r.git"),
		filepath.Join(g.Root, "audichuang", "aghub.git")).Output(); err != nil {
		t.Fatal(err)
	}
	t.Run("doctor, git works", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "works", policy: policy{block: apiBlocked}})
		defer s.wipe()
		expect(t, succeed(s, "doctor --network"), "doctor", "git downloads work")
	})

	// Only slow is not broken, and doctor says which.
	t.Run("doctor, git is slow", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "works", policy: policy{block: apiBlocked, pack: "trickle"}})
		defer s.wipe()
		s.Vars["AGHUB_TEST_DOWNLOAD"] = "3"
		r := succeed(s, "doctor --network")
		expect(t, r, "doctor", "git is too slow for the test download: not done in 3 s", "which works for small repositories")
		if strings.Contains(r.stdout, "downloads break") {
			t.Error(r.stdout)
		}
	})

	// A broken download is tried once per source, whatever it holds.
	t.Run("ten sources, downloads break", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "works", policy: policy{block: apiBlocked, pack: "cut"}})
		defer s.wipe()
		for i := range 10 {
			repo := fmt.Sprintf("s%d", i)
			g.commit(repo, map[string]string{
				"skills/" + repo + "a/SKILL.md": skillMD(repo+"a", "v1"),
				"skills/" + repo + "b/SKILL.md": skillMD(repo+"b", "v1"),
			})
			succeed(s, "source sync o/"+repo+" -g --install-missing --yes")
			g.commit(repo, map[string]string{"skills/" + repo + "a/SKILL.md": skillMD(repo+"a", "v2")})
		}
		g.broke.Store(0)
		r := succeed(s, check_)
		if got := strings.Count(r.stderr, "note: fetched o/s"); got != 10 || g.broke.Load() != 10 {
			t.Errorf("%d notes, %d broken downloads\n%s", got, g.broke.Load(), r.stderr)
		}
	})

	// git lists the refs and its downloads break, at each moment they can.
	for _, mode := range []string{"info/refs", "nofetch", "cut", "cutheader"} {
		for _, api := range []string{"blocked", "quota"} {
			for _, token := range []string{"", "ghp_x"} {
				n := network{git: "works", token: token, policy: policy{block: apiBlocked}}
				if api == "quota" { // REST resolves, then hands over to git
					n.policy = policy{apiQuota: 1}
				}
				if mode == "info/refs" {
					n.git = "403"
				} else {
					n.policy.pack = mode
				}
				name := fmt.Sprintf("git breaks at %s, API %s, token %q", mode, api, token)
				t.Run(name, func(t *testing.T) {
					s := g.sandbox(t, base, "g", n)
					defer s.wipe()
					g.reset("r", first)
					if mode != "info/refs" { // or this proves nothing
						if r := s.exec("git", "ls-remote", "https://github.com/o/r.git"); r.code != 0 {
							t.Fatalf("git cannot list the refs: %s", r.stderr)
						}
					}
					before, after := lifecycle(t, g, s, first, second)
					if before != wantBefore {
						t.Errorf("install differs from git's\n--- git\n%s\n--- here\n%s", wantBefore, before)
					}
					if after != wantAfter {
						t.Errorf("update differs from git's\n--- git\n%s\n--- here\n%s", wantAfter, after)
					}
				})
				t.Run("sync, "+name, func(t *testing.T) {
					s := g.sandbox(t, base, "g", n)
					defer s.wipe()
					g.reset("r", first)
					says := func(args, field string) {
						t.Helper()
						g.broke.Store(0)
						r := succeed(s, args)
						// apply-update fetches twice: to check, then to write.
						if got := g.broke.Load(); got > 1 && args != apply || got > 2 {
							t.Errorf("%s: %d downloads of one source", args, got)
						}
						// The quota only hands over to git where blobs are wanted.
						if got := strings.Count(r.stderr, note); got > 1 || got == 0 && api == "blocked" {
							t.Errorf("%s: %d notes\n%s", args, got, r.stderr)
						} else if got == 1 && !strings.Contains(r.stdout, field) {
							t.Errorf("%s: no %s in %s", args, field, r.stdout)
						}
						if token != "" && strings.Contains(r.stdout+r.stderr, token) {
							t.Errorf("%s shows the token", args)
						}
						t.Log(r.stderr)
					}
					says(install, `"zipBecause"`)
					g.reset("r", second)
					says(check_, `"zipBecause"`)
					says("source sync o/r -g --update --yes --json", `"zipBecause"`)
					// wantAfter: the check before it has moved the unchanged skill's commit.
					if got := installedTree(s); got != wantAfter {
						t.Errorf("update differs from git's\n--- git\n%s\n--- here\n%s", wantAfter, got)
					}
					g.reset("r", first)
					says(apply, `"zipBecause"`)
					if mode != "info/refs" {
						doctor := succeed(s, "doctor --network")
						advice := "aghub will use the ZIP download automatically"
						if api == "quota" { // which leaves the API answering
							advice = "where it would have used git"
						}
						expect(t, doctor, "doctor", "git-https", "downloads break", advice)
					}
				})
			}
		}
	}

	// A git that is slow by itself looks like one that hangs. Where the ZIP is no
	// help it is waited for, and the next command does so at once.
	t.Run("slow git, no ZIP", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "works", policy: policy{slowGit: 2 * time.Second,
			block: map[string]bool{"api.github.com": true, "codeload.github.com": true}}})
		defer s.wipe()
		g.reset("r", first)
		const again = "git was cut short"
		expect(t, succeed(s, "-v "+install), install, again)
		if got := installedTree(s); got != wantBefore {
			t.Errorf("install differs from git's\n--- git\n%s\n--- here\n%s", wantBefore, got)
		}
		g.reset("r", second)
		for _, args := range []string{"-v " + check_, "-v " + apply} {
			if r := succeed(s, args); strings.Contains(r.stderr, again) {
				t.Errorf("%s: %s", args, r.stderr)
			}
		}
		if got := installedTree(s); got != wantAfter {
			t.Errorf("update differs from git's\n--- git\n%s\n--- here\n%s", wantAfter, got)
		}
	})

	t.Run("proxy password missing", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "fails", policy: policy{login: "bob:s3cret"}})
		defer s.wipe()
		r := s.exec(goBin, s.line(install)...)
		if r.code != 1 {
			t.Fatal(r)
		}
		expect(t, r, install, "Routes tried:", "GitHub API:", "git: git: blocked by policy", "ZIP download:",
			"Proxy Authentication Required", "https://github.com/o/r/archive/HEAD.zip", "--archive <file.zip>")
		doctor := succeed(s, "doctor --network --json")
		expect(t, doctor, "doctor", "set HTTPS_PROXY=http://<user>:<password>@<host>:<port>", "--archive <file.zip>")
		if strings.Contains(installedTree(s), "alpha") {
			t.Error("something was installed")
		}
	})

	// The git that works asks for a password for the proxy, which is no answer of
	// the source's.
	t.Run("proxy password missing, real git", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "works", policy: policy{login: "bob:s3cret"}})
		defer s.wipe()
		r := s.exec(goBin, line(install)...)
		if r.code != 1 {
			t.Fatal(r)
		}
		expect(t, r, install, "Routes tried:", "ZIP download: Proxy Authentication Required: the proxy asks for a password")
	})

	t.Run("NTLM proxy", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "fails", policy: policy{login: "x:y", challenge: "NTLM"}})
		defer s.wipe()
		expect(t, succeed(s, "doctor --network"), "doctor", "NTLM or Kerberos")
	})

	t.Run("doctor reports the routes", func(t *testing.T) {
		s := g.sandbox(t, base, "g", network{git: "fails", login: "bob:s3cret", policy: policy{login: "bob:s3cret", block: apiBlocked}})
		defer s.wipe()
		r := succeed(s, "doctor --network --json")
		var report struct {
			Proxy  struct{ Source, URL string }
			Routes []struct {
				Route string
				OK    bool
			}
		}
		if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
			t.Fatal(err, r.stdout)
		}
		var got []string
		for _, route := range report.Routes {
			got = append(got, route.Route+"="+map[bool]string{true: "ok", false: "failed"}[route.OK])
		}
		if want := "github-api=failed git-https=failed zip-download=ok release-download=ok"; strings.Join(got, " ") != want {
			t.Errorf("routes %v, want %s\n%s", got, want, r.stdout)
		}
		if report.Proxy.Source != "environment" || report.Proxy.URL != "http://bob:***@"+g.proxy || strings.Contains(r.stdout, "s3cret") {
			t.Errorf("proxy %+v\n%s", report.Proxy, r.stdout)
		}
		expect(t, r, "doctor", "aghub will use the ZIP download automatically")
		if after := installedTree(s); strings.Contains(after, "alpha") {
			t.Error("doctor changed something", after)
		}
	})

	// Programs cannot connect at all: the user downloads the ZIP in a browser.
	t.Run("only a manual ZIP", func(t *testing.T) {
		everything := policy{block: map[string]bool{"github.com": true, "api.github.com": true,
			"codeload.github.com": true, "raw.githubusercontent.com": true}}
		s := g.sandbox(t, base, "g", network{git: "fails", policy: everything})
		defer s.wipe()
		download := func(commit, repo string) string {
			file := filepath.Join(s.Root, repo+"-main.zip")
			s.write(file, string(g.zip("r", commit, repo+"-main")))
			return file
		}
		sync := "source sync o/r -g --yes --json --archive "
		r := succeed(s, sync+download(first, "r")+" --install-missing")
		if before := installedTree(s); before != wantBefore {
			t.Errorf("import differs from git's\n--- git\n%s\n--- here\n%s", wantBefore, before)
		}
		if asked := g.asked(); len(asked) != 0 {
			t.Error("the import used the network:", asked)
		}
		expect(t, r, "import", "a ZIP does not show which files")
		expect(t, succeed(s, sync+download(first, "r")+" --update"), "same ZIP", "which is already installed")
		expect(t, succeed(s, check_), check_, `"reason": "network"`)
		succeed(s, sync+download(second, "r")+" --update")
		if after := installedTree(s); after != wantSynced {
			t.Errorf("update from a ZIP differs from git's\n--- git\n%s\n--- here\n%s", wantSynced, after)
		}
		for args, want := range map[string]string{
			sync + download(second, "other") + " --update":                     "this ZIP is of another repository",
			sync + download(second, "r") + " --update --ref " + first:          "the ZIP holds commit " + second,
			sync + download(second, "r-extra") + " --update --ref main":        "another ref or another repository",
			sync + filepath.Join(s.Root, "missing.zip") + " --update":          "does not exist",
			"source sync o/r -g --archive " + download(second, "r") + " --yes": "--yes needs an action",
		} {
			r := s.exec(goBin, s.line(args)...)
			if r.code != 1 {
				t.Errorf("%s: exit %d", args, r.code)
			}
			expect(t, r, args, want)
		}
	})

	// The command an error ends with does what was asked, and nothing else.
	t.Run("the import named by the error", func(t *testing.T) {
		everything := policy{block: map[string]bool{"github.com": true, "api.github.com": true,
			"codeload.github.com": true, "raw.githubusercontent.com": true}}
		for args, want := range map[string]string{
			"apply-update skills alpha --yes -g":                      "alpha v2",
			"check skills --online -g":                                "alpha v1", // it asked for no write
			"source sync o/r -g --update --yes":                       "alpha v2",
			"source sync o/r -g --install-missing --skill beta --yes": "alpha v1, beta v1",
		} {
			s := g.sandbox(t, base, "g", network{git: "fails", policy: everything})
			zip := func(commit string) string {
				file := filepath.Join(s.Root, "r-main.zip")
				s.write(file, string(g.zip("r", commit, "r-main")))
				return file
			}
			succeed(s, "source sync o/r -g --ref main --install-missing --skill alpha --yes --archive "+zip(first))
			r := s.exec(goBin, s.line(args)...)
			_, command, found := strings.Cut(r.stderr, "then run:\n  aghub-cli ")
			command, _, _ = strings.Cut(command, "\n")
			if !found || !strings.HasPrefix(command, "-g source sync https://github.com/o/r --archive <file.zip>") {
				t.Fatalf("%s: %s", args, r.stderr)
			}
			succeed(s, strings.Replace(command, "<file.zip>", zip(second), 1))
			var got []string
			for _, name := range []string{"alpha", "beta"} {
				text, err := os.ReadFile(filepath.Join(s.Home, ".aghub", name, "SKILL.md"))
				for _, version := range []string{"v1", "v2"} {
					if err == nil && strings.Contains(string(text), version) {
						got = append(got, name+" "+version)
					}
				}
			}
			if strings.Join(got, ", ") != want {
				t.Errorf("%s, then %s: %v, want %s", args, command, got, want)
			}
			s.wipe()
		}
	})

	// The default branch is v3, and master.zip still serves it: the lock must name
	// v3, as git does, or it could never be updated once git works again.
	t.Run("renamed default branch", func(t *testing.T) {
		g.commit("renamed", skillFiles("v1"))
		for _, args := range [][]string{{"branch", "-m", "main", "v3"}, {"symbolic-ref", "HEAD", "refs/heads/v3"}} {
			if _, err := g.git("renamed", args...); err != nil {
				t.Fatal(args, err)
			}
		}
		const sync = "source sync o/renamed -g --install-missing --yes --json"
		s := g.sandbox(t, base, "o", network{policy: policy{block: apiBlocked}, git: "works"})
		succeed(s, sync)
		want := installedTree(s)
		s.wipe()
		if !strings.Contains(want, `"ref": "v3"`) {
			t.Fatal("git recorded no v3:\n", want)
		}
		s = g.sandbox(t, base, "o", network{policy: policy{block: apiBlocked}, git: "fails"})
		succeed(s, sync)
		if got := installedTree(s); got != want {
			t.Errorf("install differs from git's\n--- git\n%s\n--- here\n%s", want, got)
		}
		s.wipe() // Windows has one real profile: never two sandboxes at once
		// The old name is a missing ref to git, so it is one here too.
		other := g.sandbox(t, base, "g", network{git: "fails", policy: policy{block: apiBlocked}})
		defer other.wipe()
		r := other.exec(goBin, line(sync+" --ref master")...)
		if r.code != 1 || strings.Contains(installedTree(other), "alpha") {
			t.Errorf("exit %d:\n%s", r.code, installedTree(other))
		}
		expect(t, r, "--ref master", "no branch or tag named 'master'")
	})

	// With no .gitattributes to read, github.com itself says so.
	t.Run("raw files blocked too", func(t *testing.T) {
		files := skillFiles("v1")
		delete(files, ".gitattributes")
		g.commit("plain", files)
		s := g.sandbox(t, base, "g", network{git: "fails", policy: policy{block: rawBlocked}})
		defer s.wipe()
		succeed(s, "source sync o/plain -g --install-missing --yes")
	})

	// A ZIP that would differ from git's files is refused, not installed.
	t.Run("export rules on a skill", func(t *testing.T) {
		files := skillFiles("v1")
		files[".gitattributes"] = ".gitattributes export-ignore\nskills/alpha/notes.txt export-ignore\n"
		files["skills/alpha/notes.txt"] = "git has this\n"
		g.commit("hidden", files)
		for _, n := range []struct {
			network
			want string
		}{
			{network{git: "fails", policy: policy{block: apiBlocked}}, "skills/alpha/notes.txt export-ignore"},
			{network{git: "fails", policy: policy{block: rawBlocked}}, "could not read '.gitattributes'"},
			{network{git: "fails", policy: policy{apiQuota: 1}}, "differs from the repository at 'skills/alpha/notes.txt'"},
		} {
			s := g.sandbox(t, base, "g", n.network)
			args := "-v source sync o/hidden -g --install-missing --yes"
			r := s.exec(goBin, s.line(args)...)
			if r.code != 1 || strings.Contains(installedTree(s), "alpha") {
				t.Errorf("exit %d:\n%s", r.code, installedTree(s))
			}
			expect(t, r, args, n.want, "nothing was written")
			s.wipe()
		}
	})

	// Such a ZIP is no help either, so a slow git is waited for.
	t.Run("export rules on a skill, slow git", func(t *testing.T) {
		for _, p := range []policy{{block: apiBlocked}, {apiQuota: 1}} {
			p.slowGit = 2 * time.Second
			s := g.sandbox(t, base, "g", network{git: "works", policy: p})
			succeed(s, "source sync o/hidden -g --install-missing --yes")
			if !strings.Contains(installedTree(s), "notes.txt") {
				t.Error(installedTree(s))
			}
			s.wipe()
		}
	})

	// The rule names a file git installs and the ZIP lacks: online and imported.
	t.Run("dropped files the ZIP cannot show", func(t *testing.T) {
		for repo, c := range map[string]struct {
			files      map[string]string
			want, file string // file: what an import says, "" when it cannot see the rule
		}{
			"dot": {map[string]string{".gitattributes": ".gitignore export-ignore\n"},
				"sets '.gitignore export-ignore'", "sets '.gitignore export-ignore'"},
			"below": {map[string]string{"skills/alpha/scripts/.gitattributes": ".gitattributes export-ignore\nrun.sh export-ignore\n",
				"skills/alpha/scripts/kept.sh": "\n"}, "leaves out 'skills/alpha/scripts/.gitattributes'", ""},
		} {
			files := skillFiles("v1")
			delete(files, ".gitattributes")
			for name, content := range c.files {
				files[name] = content
			}
			commit := g.commit(repo, files)
			s := g.sandbox(t, base, "g", network{git: "fails", policy: policy{block: apiBlocked}})
			refused := func(args, want string) {
				t.Helper()
				r := s.exec(goBin, s.line(args)...)
				if r.code != 1 || strings.Contains(installedTree(s), "alpha") {
					t.Errorf("%s: exit %d:\n%s", args, r.code, installedTree(s))
				}
				expect(t, r, args, want, "nothing was written")
			}
			sync := "source sync o/" + repo + " -g --install-missing --yes"
			refused(sync, c.want)
			zip := filepath.Join(s.Root, repo+"-main.zip")
			s.write(zip, string(g.zip(repo, commit, repo+"-main")))
			if sync += " --archive " + zip; c.file != "" {
				refused(sync, c.file)
			} else {
				// The one known hole: the ZIP holds no trace of the rule.
				expect(t, succeed(s, sync), sync, "check cannot tell")
			}
			s.wipe()
		}
	})
}
