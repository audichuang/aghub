package git

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "s3cr3t-tok:@/%x"

// gitServer serves repos/r.git over HTTPS through git http-backend. With token
// non-empty it wants basic auth u:token.
func gitServer(t *testing.T, token string) (url, origin string, authed *atomic.Int64) {
	t.Helper()
	root := t.TempDir()
	origin = filepath.Join(root, "work")
	writeT(t, origin+"/skills/a/SKILL.md", skillBody)
	gitT(t, root, "init", "-q", "-b", "main", "work")
	gitT(t, origin, "add", "-A")
	gitT(t, origin, "commit", "-q", "-m", "init")
	gitT(t, origin, "branch", "dev")
	gitT(t, origin, "tag", "-a", "v1", "-m", "v1")
	gitT(t, root, "clone", "-q", "--bare", "work", "repos/r.git")

	authed = new(atomic.Int64)
	backend := &cgi.Handler{
		Path: must(exec.LookPath("git")),
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + filepath.Join(root, "repos"), "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1"},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			if u, p, ok := r.BasicAuth(); !ok || u != "u" || p != token {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			authed.Add(1)
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	return srv.URL + "/r.git", origin, authed
}

// spyGit puts a logging git first on PATH and returns the log of every argv.
// The stub is a shell script, so on Windows the log is empty.
func spyGit(t *testing.T) func() string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return func() string { return "" }
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.log")
	writeT(t, dir+"/git", "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+log+"'\nPATH=\"$REAL_PATH\" exec git \"$@\"\n")
	check(t, os.Chmod(dir+"/git", 0o755))
	t.Setenv("REAL_PATH", os.Getenv("PATH"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string { return string(must(os.ReadFile(log))) }
}

func TestAuthenticatedRemoteNeverPutsTheTokenInArgvOrConfig(t *testing.T) {
	url, origin, authed := gitServer(t, testToken)
	argv := spyGit(t)
	creds := &Credentials{"u", testToken}
	tip := gitT(t, origin, "rev-parse", "HEAD")

	if got := must(ListRemoteBranches(url, creds)); !slices.Equal(got, []string{"dev", "main"}) {
		t.Error(got)
	}
	if got := must(ResolveRefOID(url, creds, nil)); got != tip {
		t.Error(got)
	}
	for wanted, want := range map[string]string{"": "", "dev": tip, "v1": tip, "nope": ""} {
		if got := must(ResolveRefOID(url, creds, &wanted)); got != want {
			t.Errorf("%q = %q", wanted, got)
		}
	}
	if got := must(ResolveDefaultBranch(url, creds)); got != "main" {
		t.Error(got)
	}
	for _, o := range []CloneOptions{{URL: url, Creds: creds}, {URL: url, Creds: creds, Branch: new("dev")}} {
		dir := must(CloneToTemp(o))
		defer os.RemoveAll(dir)
		if config := string(must(os.ReadFile(dir + "/.git/config"))); strings.Contains(config, "s3cr3t") || !strings.Contains(config, url) {
			t.Error(config)
		}
		want := "main"
		if o.Branch != nil {
			want = *o.Branch
		}
		if got, _ := CurrentBranchAtPath(dir); got != want {
			t.Error(got)
		}
	}
	dir, oid, err := FetchRefToTemp(url, nil, creds, 0)
	check(t, err)
	defer os.RemoveAll(dir)
	if config := string(must(os.ReadFile(dir + "/config"))); oid != tip || strings.Contains(config, "s3cr3t") {
		t.Error(oid, config)
	}
	// A ref that is not a branch takes its own fetch.
	tag, oid, err := FetchRefToTemp(url, new("refs/tags/v1"), creds, 0)
	check(t, err)
	defer os.RemoveAll(tag)
	clone := must(CloneToTemp(CloneOptions{URL: url, Creds: creds, Branch: new("refs/tags/v1")}))
	defer os.RemoveAll(clone)
	for _, f := range []string{tag + "/config", tag + "/FETCH_HEAD", clone + "/.git/config", clone + "/.git/FETCH_HEAD"} {
		if data := string(must(os.ReadFile(f))); oid != tip || strings.Contains(data, "s3cr3t") {
			t.Error(f, oid, data)
		}
	}
	// Environment credentials reach clone.
	t.Setenv(UsernameEnv, "u")
	t.Setenv(PasswordEnv, testToken)
	check(t, CloneToPath(filepath.Join(t.TempDir(), "d"), CloneOptions{URL: url}))

	if authed.Load() == 0 {
		t.Fatal("never authenticated")
	}
	if log := argv(); strings.Contains(log, "s3cr3t") {
		t.Errorf("token in argv:\n%s", log)
	}
}

// Without a token nothing may prompt or consult a helper, and the failure has
// to read as an auth failure.
func TestMissingAndWrongCredentials(t *testing.T) {
	url, _, _ := gitServer(t, testToken)
	// A configured helper must be ignored on the gix-equivalent path.
	helperConfig(t, "echo username=u; echo 'password="+testToken+"'")
	_, _, err := FetchRefToTemp(url, nil, nil, 0)
	if err == nil || !strings.Contains(err.Error(), "Fetch failed: could not obtain credentials") {
		t.Error(err)
	}
	_, err = ListRemoteBranches(url, &Credentials{"u", "wrong"})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "auth") || strings.Contains(err.Error(), "wrong@") {
		t.Error(err)
	}
}

// helperConfig points GIT_CONFIG_GLOBAL at a credential helper running body.
func helperConfig(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	// ';' starts a comment in gitconfig values, so the helper is a script.
	writeT(t, dir+"/helper.sh", "#!/bin/sh\n"+body+"\n")
	// git strips double quotes from a config value; the shell needs these for a
	// temp directory with a space.
	writeT(t, dir+"/gitconfig", "[credential]\n\thelper = !sh '"+filepath.ToSlash(dir)+"/helper.sh'\n")
	t.Setenv("GIT_CONFIG_GLOBAL", dir+"/gitconfig")
}

func TestShallowFallsBackToSystemGitHelpers(t *testing.T) {
	url, origin, _ := gitServer(t, testToken)
	g := NewGitShallow(0)
	defer g.Close()
	source := SourceRef{URL: url}
	_, err := g.Resolve(source, nil)
	if err == nil || !strings.Contains(err.Error(), "credential") {
		t.Fatal("the primary error is the one reported:", err)
	}
	_, err = g.ListBranches(source, nil)
	if err == nil || !strings.Contains(err.Error(), "credential") {
		t.Fatal(err)
	}

	helperConfig(t, "echo username=u; echo 'password="+testToken+"'")
	snap := must(g.Resolve(source, nil))
	if snap.CommitOID != gitT(t, origin, "rev-parse", "HEAD") {
		t.Fatal(snap)
	}
	if tree := must(g.ReadTree(snap)); len(tree.Entries) != 1 {
		t.Fatal(tree)
	}
	if got := must(g.ListBranches(source, nil)); !slices.Equal(got, []string{"dev", "main"}) {
		t.Error(got)
	}
}

func TestSystemGitURLUserinfoStaysOutOfArgv(t *testing.T) {
	url, _, _ := gitServer(t, testToken)
	argv := spyGit(t)
	full := must(InjectCredentials(url, Credentials{"u", testToken}))
	full = strings.ReplaceAll(full, "%x@", "%25x@") // as a caller would spell a literal '%'
	got := must(ListRemoteBranchesSystemGit(t.Context(), full))
	if !slices.Equal(got, []string{"dev", "main"}) {
		t.Error(got)
	}
	dir := must(CloneToTempSystemGit(full, new("dev")))
	defer os.RemoveAll(dir)
	// A username-only URL still picks up the helper's password.
	helperConfig(t, "echo 'password="+testToken+"'")
	must(ListRemoteBranchesSystemGit(t.Context(), strings.Replace(url, "https://", "https://u@", 1)))
	if log := argv(); strings.Contains(log, "s3cr3t") || strings.Contains(log, "u@127") {
		t.Errorf("userinfo in argv:\n%s", log)
	}
}

func TestCredentialFill(t *testing.T) {
	const url = "https://example.test/o/r.git"
	helperConfig(t, "echo username=u; echo password=tok")
	if got, ok := CredentialFillPassword(url); !ok || got != "tok" || !ProbeCredential(url) {
		t.Error(got)
	}
	helperConfig(t, "echo username=u")
	if _, ok := CredentialFillPassword(url); ok {
		t.Error("no password")
	}
	if _, ok := CredentialFillPassword("https://h/\nhost=evil"); ok {
		t.Error("control characters")
	}
}

// A helper that hangs, with a child holding the pipes, is given up on and then
// not asked again. The next process gives it little time, but enough for one that
// works again.
func TestCredentialFillGivesUp(t *testing.T) {
	old, short := HelperTimeout, HungHelperTimeout
	t.Setenv("AGHUB_DATA_DIR", t.TempDir())
	t.Cleanup(func() {
		HelperTimeout, HungHelperTimeout = old, short
		helpersHung.Store(nil)
		hangs.hosts = nil
	})
	helperConfig(t, "sleep 60")
	HelperTimeout, HungHelperTimeout = 4*time.Second, time.Second
	start := time.Now()
	for range 3 {
		if _, ok := CredentialFillPassword("https://example.test/o/r.git"); ok {
			t.Error("a password from a hung helper")
		}
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Error(took)
	}
	anotherProcess := func() { hangs.hosts = nil; helpersHung.Store(nil) }
	anotherProcess()
	start = time.Now()
	CredentialFillPassword("https://example.test/o/r.git")
	if took := time.Since(start); took > 3500*time.Millisecond {
		t.Error("the full time again: ", took)
	}
	anotherProcess()
	HungHelperTimeout = 4 * time.Second // for a busy test machine
	helperConfig(t, "echo username=u; echo password=tok")
	if _, ok := CredentialFillPassword("https://example.test/o/r.git"); !ok {
		t.Error("not asked again")
	}
	if hang, _ := hangOf(helpersKey); hang.After != 0 {
		t.Error("not forgotten")
	}
}

func TestCloneDestinationErrors(t *testing.T) {
	dest := t.TempDir()
	writeT(t, dest+"/f", "")
	err := CloneToPath(dest, CloneOptions{URL: "https://127.0.0.1:1/r"})
	if err == nil || !strings.HasPrefix(err.Error(), "Clone destination error at "+dest+": Git clone failed: ") {
		t.Error(err)
	}
	err = CloneToPath(t.TempDir(), CloneOptions{URL: "https://127.0.0.1:1/r", Branch: new("a..b")})
	if err == nil || !strings.Contains(err.Error(), "Invalid branch name 'a..b'") {
		t.Error(err)
	}
	if _, err := CloneToTemp(CloneOptions{URL: "git@host:o/r"}); err == nil || err.Error() != "URL parse error: relative URL without a base" {
		t.Error(err)
	}
}

func TestRemoteForKeepsSecretsOutOfArgv(t *testing.T) {
	for _, in := range []string{
		"https://u:SECRET@host:8443/o/r", "http://u:SECRET@host/o/r", "ssh://git:SECRET@host/o/r",
		"git://u:SECRET@host/o/r", "u:SECRET@host:o/r", "https://SECRET@host/o/r",
		"https://u:SECRET@999.999.999.999/o/r", "codecommit::https://u:SECRET@host/r",
	} {
		r := remoteFor(in)
		if argv := r.url + " " + strings.Join(r.config, " "); strings.Contains(argv, "SECRET") {
			t.Errorf("%q leaks into argv: %s", in, argv)
		}
	}
	for _, in := range []string{"https://host/o/r", "ssh://git@host/o/r", "git@host:o/r", "file:///tmp/r", "/tmp/a@b:c"} {
		want := in
		if runtime.GOOS == "windows" && strings.HasPrefix(in, "/") {
			// Rooted but drive-relative there; ls-remote runs in another directory.
			want = filepath.VolumeName(must(os.Getwd())) + in
		}
		if r := remoteFor(in); r.url != want || r.env != nil {
			t.Errorf("%q rewritten to %q", in, r.url)
		}
	}
}
