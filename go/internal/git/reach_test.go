package git

import (
	"context"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// reachServer has the repository /r.git. delay holds every answer back; a git
// request is never answered while dead reports so.
func reachServer(t *testing.T, delay time.Duration, dead func() bool) string {
	t.Helper()
	root := t.TempDir()
	writeT(t, root+"/work/skills/a/SKILL.md", skillBody)
	gitT(t, root, "init", "-q", "-b", "main", "work")
	gitT(t, root+"/work", "add", "-A")
	gitT(t, root+"/work", "commit", "-q", "-m", "init")
	gitT(t, root, "clone", "-q", "--bare", "work", "r.git")
	backend := &cgi.Handler{Path: must(exec.LookPath("git")), Args: []string{"http-backend"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1"}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		if strings.HasPrefix(r.URL.Path, "/r.git") {
			if dead() {
				<-r.Context().Done()
				return
			}
			backend.ServeHTTP(w, r)
		}
	}))
	// aghub's own client trusts it too.
	trusted := sharedClient.Transport
	sharedClient.Transport = srv.Client().Transport
	least, after, patience := ReachTimeout, WatchAfter, Patience
	ReachTimeout, WatchAfter, Patience = 1500*time.Millisecond, 200*time.Millisecond, 3*time.Second
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		sharedClient.Transport, ReachTimeout, WatchAfter, Patience = trusted, least, after, patience
	})
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	t.Setenv("AGHUB_DATA_DIR", t.TempDir())
	return srv.URL + "/r.git"
}

// A network where everything is slow is not one that blocks git.
func TestSlowIsNotBlocked(t *testing.T) {
	address := reachServer(t, 900*time.Millisecond, func() bool { return false })
	start := time.Now()
	if err := Reach(context.Background(), false, address); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < ReachTimeout {
		t.Skip("not slow enough to tell: ", took)
	}
	g := NewGitShallow(time.Minute)
	defer g.Close()
	if _, err := g.Resolve(SourceRef{URL: address}, nil); err != nil {
		t.Error(err)
	}
	if hang, _ := Hangs(address); hang.After != 0 {
		t.Error(hang)
	}
}

// A git that hangs while the web answers ends within seconds, once; the next
// process knows from the disk, and forgets when git answers again.
func TestHangingGit(t *testing.T) {
	dead := true
	address := reachServer(t, 0, func() bool { return dead })
	g := NewGitShallow(time.Minute)
	defer g.Close()
	for name, ask := range map[string]func() error{
		"fetch":    func() error { _, err := g.Resolve(SourceRef{URL: address}, nil); return err },
		"tip":      func() error { _, err := g.AdvertiseTip(SourceRef{URL: address}, nil); return err },
		"branches": func() error { _, err := g.ListBranches(SourceRef{URL: address}, nil); return err },
	} {
		ForgetHang(address)
		start := time.Now()
		err := ask()
		if err == nil || !strings.Contains(err.Error(), "no answer within 1.5s") || !Obstructed(address, err, nil) {
			t.Errorf("%s: %v", name, err)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("%s took %s", name, took)
		}
	}
	if err := Reach(context.Background(), false, address); !errors.As(err, new(Hang)) {
		t.Error(err)
	}
	hangs.hosts = nil // another process
	if hang, sure := Hangs(strings.Replace(address, "r.git", "other.git", 1)); sure || hang.After != ReachTimeout {
		t.Error(hang, sure)
	}
	if err := Reach(context.Background(), true, address); !errors.As(err, new(Hang)) {
		t.Error(err)
	}
	if hang, sure := Hangs(address); !sure || hang.After != ReachTimeout+Patience {
		t.Error(hang, sure)
	}
	if hang, _ := Hangs("https://elsewhere.example/r.git"); hang.After != 0 {
		t.Error("another host")
	}
	dead = false
	if err := Reach(context.Background(), false, address); err != nil {
		t.Error(err)
	}
	hangs.hosts = nil
	if hang, _ := Hangs(address); hang.After != 0 {
		t.Error("not forgotten")
	}
	// The file is only a hint.
	file := filepath.Join(os.Getenv("AGHUB_DATA_DIR"), "cache", "git-hangs.json")
	for _, content := range []string{"{", "null", `{"127.0.0.1":1}`, `{"x.example":{"after":1,"at":"2001-01-01T00:00:00Z"}}`} {
		writeT(t, file, content)
		if hang, _ := Hangs("https://x.example/r"); hang.After != 0 {
			t.Error(content)
		}
	}
	rememberHang("x.example", time.Second, false)
	hung := errors.New("Fetch failed: " + Hang{time.Second}.Error())
	if !CutShort("https://x.example/r", hung) || CutShort("https://x.example/r", errors.New("refused")) {
		t.Error("CutShort")
	}
	// Given all its time and still no answer: a hang after all.
	Unhurried("https://x.example/r", func() error { return errors.New("operation timed out") })
	if isSlow("https://x.example/r") || !CutShort("https://x.example/r", hung) {
		t.Error("the hang was lost")
	}
	if hang, _ := Hangs("https://x.example/other"); hang.After != time.Second {
		t.Error("not remembered over a broken file")
	}
	if Reach(func() context.Context { ctx, cancel := context.WithCancel(context.Background()); cancel(); return ctx }(), false, address) != nil {
		t.Error("an ended command is no answer")
	}
}
