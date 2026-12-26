package update

import (
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// gitHost serves /r.git over https and refuses /denied.git. down takes it off
// its port, up brings it back.
func gitHost(t *testing.T) (address string, down, up func()) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "work", "skills", "a", "SKILL.md"), manifestOf("a", "v1"))
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", "work"}, {"-C", "work", "add", "-A"},
		{"-C", "work", "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "x"},
		{"clone", "-q", "--bare", "work", "r.git"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	program, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: program, Args: []string{"http-backend"},
		Env:        []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1"},
		InheritEnv: []string{"SystemRoot", "TEMP", "TMP"}}
	port := "127.0.0.1:0"
	var srv *httptest.Server
	up = func() {
		srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/denied.git") {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			backend.ServeHTTP(w, r)
		}))
		listener, err := net.Listen("tcp", port)
		if err != nil {
			t.Fatal(err)
		}
		srv.Listener.Close()
		srv.Listener = listener
		port = listener.Addr().String()
		srv.StartTLS()
	}
	up()
	t.Cleanup(func() { srv.Close() })
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGHUB_DATA_DIR", t.TempDir())
	return srv.URL, func() { srv.Close() }, up
}

func resolveWith(t *testing.T, open func() *Repository, url string) error {
	t.Helper()
	repo := open()
	defer repo.Close()
	_, err := repo.Resolve(SourceRef{Source: url}, "")
	return err
}

// What a server answers for one repository says nothing about its others.
func TestARefusedRepositorySpeaksForItselfOnly(t *testing.T) {
	host, _, _ := gitHost(t)
	open := Repositories(t.TempDir(), output.Log{})
	for _, step := range []struct {
		repo string
		ok   bool
	}{{"/r.git", true}, {"/denied.git", false}, {"/r.git", true}} {
		if err := resolveWith(t, open, host+step.repo); (err == nil) != step.ok {
			t.Errorf("%s: %v", step.repo, err)
		}
	}
}

// A server outlives the outage: its next request asks git again. Within one run
// the host is not asked once per source.
func TestAnOutageEndsWithTheRun(t *testing.T) {
	host, down, up := gitHost(t)
	cache := t.TempDir()
	run := Repositories(cache, output.Log{})
	down()
	if err := resolveWith(t, run, host+"/r.git"); err == nil {
		t.Fatal("resolved without a server")
	}
	up()
	if err := resolveWith(t, run, host+"/r.git"); err == nil {
		t.Error("the run asked git again")
	}
	if err := resolveWith(t, Repositories(cache, output.Log{}), host+"/r.git"); err != nil {
		t.Error(err)
	}
}

// silentHost accepts and never answers. asked counts the connections.
func silentHost(t *testing.T) (url string, asked *atomic.Int32) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	asked = new(atomic.Int32)
	done := make(chan struct{})
	var held []net.Conn
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			asked.Add(1)
			held = append(held, c)
		}
	}()
	t.Cleanup(func() {
		l.Close()
		<-done
		for _, c := range held {
			c.Close()
		}
	})
	t.Setenv("AGHUB_DATA_DIR", t.TempDir())
	return "https://" + l.Addr().String(), asked
}

func TestARunWaitsOnceForASilentHost(t *testing.T) {
	was := FetchTimeout
	FetchTimeout = time.Second
	defer func() { FetchTimeout = was }()
	host, asked := silentHost(t)
	open := Repositories(t.TempDir(), output.Log{})
	if err := resolveWith(t, open, host+"/one.git"); err == nil {
		t.Fatal("resolved")
	}
	before := asked.Load()
	if err := resolveWith(t, open, host+"/two.git"); err == nil || before == 0 || asked.Load() != before {
		t.Errorf("%v, asked %d times and then %d", err, before, asked.Load())
	}
}

// A repository that hangs costs a check one full wait, not two, leaves time for the
// others, and ends with the way out.
func TestACheckAsksASilentHostOnce(t *testing.T) {
	stall, list, fetch := git.StallTimeout, git.LsRemoteTimeout, FetchTimeout
	git.StallTimeout, git.LsRemoteTimeout, FetchTimeout = time.Second, time.Second, time.Second
	defer func() { git.StallTimeout, git.LsRemoteTimeout, FetchTimeout = stall, list, fetch }()
	host, asked := silentHost(t)
	var said strings.Builder
	log := output.Log{W: &said}
	path, hash, commit := "skills/a/SKILL.md", "h", strings.Repeat("a", 40)
	d := Deps{Token: func(string) string { return "" }, NewRepository: Repositories(t.TempDir(), log), Log: log}
	started := time.Now()
	out := d.Check([]Entry{{Name: "a", Scope: "global", Source: SourceRef{Source: host + "/r.git"}, SourceType: "git",
		SkillPath: &path, StoredHash: &hash, LocalHash: hash, LocalComparison: hash, RefCommit: &commit}}, false)
	if len(out) != 1 || out[0].Reason != ReasonNetwork || time.Since(started) > perFetch/2 || asked.Load() > 2 {
		t.Errorf("%+v after %v, asked %d times", out, time.Since(started), asked.Load())
	}
	if !strings.Contains(said.String(), "--archive <file.zip> --update --skill a\n") {
		t.Error("no way out: ", said.String())
	}
}

// A check that runs out of time takes its git and temp folders along.
func TestALateCheckLeavesNothing(t *testing.T) {
	was := perFetch
	perFetch = time.Second
	defer func() { perFetch = was }()
	host, _ := silentHost(t)
	temp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	path := "skills/a/SKILL.md"
	var said strings.Builder
	d := Deps{Token: func(string) string { return "" }, NewRepository: Repositories(t.TempDir(), output.Log{}), Log: output.Log{W: &said}}
	out := d.Check([]Entry{{Name: "a", Scope: "global", Source: SourceRef{Source: host + "/r.git"}, SourceType: "git", SkillPath: &path}}, false)
	if len(out) != 1 || out[0].Reason != ReasonTimeout || !strings.Contains(said.String(), "--archive <file.zip>") {
		t.Errorf("%+v %s", out, said.String())
	}
	if left, _ := filepath.Glob(filepath.Join(temp, "*")); len(left) != 0 {
		t.Error(left)
	}
}

// Each group's failure names the import of its own skills, with what the user said
// yes to.
func TestAnUpdateNamesTheImportOfEachRef(t *testing.T) {
	host, down, _ := gitHost(t)
	scope := isolated(t)
	names := []string{"one", "two", "three"}
	for _, name := range names {
		lockRemote(t, scope, name, "skills/"+name+"/SKILL.md")
		writeFile(t, filepath.Join(scope.ProjectRoot, ".claude", "skills", name, "SKILL.md"), manifestOf(name, "old"))
	}
	if err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
		for name, e := range f.Skills {
			url, ref := host+"/r.git", map[bool]string{true: "stable", false: "main"}[name == "two"]
			e.SourceURL, e.Ref = &url, &ref
			f.Skills[name] = e
		}
	}); err != nil {
		t.Fatal(err)
	}
	down()
	m := mutation(scope)
	m.OverwriteEdits = true
	d := Deps{Token: func(string) string { return "" }, NewRepository: Repositories(t.TempDir(), output.Log{})}
	for i, row := range d.ApplyLocked(m, names, nil, scanner(scope, nil)) {
		want := []string{" --ref main --update --skill one --skill three --yes --overwrite-edits", " --ref stable --update --skill two --yes --overwrite-edits"}[i%2]
		if row.Err == nil || !strings.HasSuffix(row.Err.Error(), want) {
			t.Errorf("%s: %v, want %s", row.Name, row.Err, want)
		}
	}
}
