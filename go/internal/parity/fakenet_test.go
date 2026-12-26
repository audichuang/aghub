package parity

// A fake github.com behind a proxy, for the networks of #120: repositories are
// real git repositories, ZIPs are what `git archive` makes of them.

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/ci/fakegithub"
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/update"
)

// fakeNetworkHooks makes the CLI child trust the fake server's CA and, for the
// black hole, give up sooner than a user would.
func fakeNetworkHooks() {
	if file := os.Getenv("AGHUB_TEST_CA"); file != "" {
		pem, err := os.ReadFile(file)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			panic("AGHUB_TEST_CA holds no certificate")
		}
		x509.SetFallbackRoots(roots) // with GODEBUG=x509usefallbackroots=1
	}
	if seconds, err := strconv.Atoi(os.Getenv("AGHUB_TEST_STALL")); err == nil {
		stall := time.Duration(seconds) * time.Second
		git.StallTimeout, git.LsRemoteTimeout, git.DownloadTimeout, update.FetchTimeout = stall, stall, stall, stall
		git.PipeWait = time.Second
	}
	if seconds, err := strconv.Atoi(os.Getenv("AGHUB_TEST_DOWNLOAD")); err == nil {
		git.DownloadTimeout = time.Duration(seconds) * time.Second
	}
	if os.Getenv("AGHUB_TEST_REACH") != "" {
		git.ReachTimeout = time.Second
	}
}

// policy is what the proxy does.
type policy struct {
	block     map[string]bool // host: 403
	blackhole map[string]bool // host: accepted, never answered
	deadGit   bool            // git's own requests are never answered either
	pack      string          // how git's downloads fail, see fakegithub.Break
	slowGit   time.Duration   // before each answer to git; the web is as fast as ever
	login     string          // "user:password" the proxy asks for
	challenge string          // Proxy-Authenticate, "Basic" by default
	flaky     bool            // a tunnel is answered 407 every half second
	apiQuota  int             // x-ratelimit-remaining of tree answers, 0 = plenty
}

type fakeGithub struct {
	fakegithub.Server
	sandboxes atomic.Int64 // each gets its own folder
	broke     atomic.Int64 // downloads of git's that were broken

	t       *testing.T
	ca      string // PEM file
	proxy   string // host:port
	mu      sync.Mutex
	policy  policy
	tunnels []string // hosts asked for
	refused time.Time
}

func (g *fakeGithub) set(p policy) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.policy, g.tunnels = p, nil
}

func (g *fakeGithub) current() policy {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.policy
}

func (g *fakeGithub) asked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tunnels
}

func (g *fakeGithub) git(repo string, args ...string) ([]byte, error) { return g.Git(repo, args...) }

func (g *fakeGithub) rev(repo, name string) (string, bool) { return g.Rev(repo, name) }

// zip is the archive of rev, with top as its folder.
func (g *fakeGithub) zip(repo, rev, top string) []byte {
	out, err := g.Zip(repo, rev, top)
	if err != nil {
		g.t.Error("git archive:", err)
	}
	return out
}

func newFakeGithub(t *testing.T) *fakeGithub {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal(err)
	}
	g := &fakeGithub{t: t}
	g.Root = t.TempDir()
	g.Quota = func() int { return g.current().apiQuota }
	g.DeadGit = func() bool {
		p := g.current()
		time.Sleep(p.slowGit)
		return p.deadGit
	}

	ca, leaf, err := fakegithub.Certificate("aghub fake network", fakegithub.Hosts)
	if err != nil {
		t.Fatal(err)
	}
	g.ca = filepath.Join(t.TempDir(), "ca.pem")
	// git's TLS wants the leaf to chain to this file too.
	if err := os.WriteFile(g.ca, ca, 0o644); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		broke := true // and stays so when Break ends in a panic
		defer func() {
			if broke {
				g.broke.Add(1)
			}
		}()
		if broke = fakegithub.Break(w, r, g.current().pack, g); !broke {
			g.ServeHTTP(w, r)
		}
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{leaf}}
	server.StartTLS()
	t.Cleanup(server.Close)

	var held []net.Conn
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := g.current()
		host, _, _ := net.SplitHostPort(r.Host)
		g.mu.Lock()
		g.tunnels = append(g.tunnels, host)
		refuse := p.flaky && time.Since(g.refused) > time.Second/2
		if refuse {
			g.refused = time.Now()
		}
		g.mu.Unlock()
		if p.login != "" && r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(p.login)) {
			challenge := p.challenge
			if challenge == "" {
				challenge = `Basic realm="proxy"`
			}
			w.Header().Set("Proxy-Authenticate", challenge)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if refuse {
			w.Header().Set("Proxy-Authenticate", `Basic realm="proxy"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect || p.block[host] {
			http.Error(w, "blocked by policy", http.StatusForbidden)
			return
		}
		down, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		if p.blackhole[host] {
			g.mu.Lock()
			held = append(held, down)
			g.mu.Unlock()
			return
		}
		up, err := net.Dial("tcp", server.Listener.Addr().String())
		if err != nil {
			down.Close()
			return
		}
		io.WriteString(down, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { io.Copy(up, down); up.Close() }()
		io.Copy(down, up)
		down.Close()
	}))
	t.Cleanup(func() {
		g.mu.Lock()
		for _, c := range held {
			c.Close()
		}
		g.mu.Unlock()
		proxy.Close()
	})
	g.proxy = strings.TrimPrefix(proxy.URL, "http://")
	return g
}

// commit adds a commit to o/<repo>'s main branch, the same for the same files.
// A name ending in "*" is executable, one ending in "@" a link to its content.
func (g *fakeGithub) commit(repo string, files map[string]string) string {
	g.t.Helper()
	bare := filepath.Join(g.Root, "o", repo+".git")
	index := filepath.Join(g.t.TempDir(), "index")
	run := func(stdin string, args ...string) string {
		cmd := exec.Command("git", append([]string{"--git-dir=" + bare, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.autocrlf=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_INDEX_FILE="+index,
			"GIT_AUTHOR_DATE=2026-03-04T05:06:07+08:00", "GIT_COMMITTER_DATE=2026-03-04T05:06:07+08:00")
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		if err != nil {
			g.t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	if _, err := os.Stat(bare); err != nil {
		if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", bare).CombinedOutput(); err != nil {
			g.t.Fatal(string(out))
		}
	}
	parent, hasParent := g.rev(repo, "refs/heads/main")
	if hasParent {
		run("", "read-tree", parent)
	}
	for name, content := range files {
		mode := "100644"
		if rest, ok := strings.CutSuffix(name, "*"); ok {
			name, mode = rest, "100755"
		} else if rest, ok := strings.CutSuffix(name, "@"); ok {
			name, mode = rest, "120000"
		}
		run("", "update-index", "--add", "--cacheinfo", mode+","+run(content, "hash-object", "-w", "--stdin")+","+name)
	}
	args := []string{"commit-tree", run("", "write-tree"), "-m", "commit"}
	if hasParent {
		args = append(args, "-p", parent)
	}
	commit := run("", args...)
	run("", "update-ref", "refs/heads/main", commit)
	return commit
}

// reset points main back at commit, so every network sees the same history.
func (g *fakeGithub) reset(repo, commit string) {
	if _, err := g.git(repo, "update-ref", "refs/heads/main", commit); err != nil {
		g.t.Fatal(err)
	}
}

// installedTree is everything an install leaves: the files with their mode and
// content, the links, and the lock without its timestamps.
func installedTree(s *sandbox) string {
	var b strings.Builder
	for _, dir := range []string{".aghub", ".agents", filepath.Join(".claude", "skills")} {
		filepath.WalkDir(filepath.Join(s.Home, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(s.Home, path)
			info, err := os.Lstat(path)
			switch {
			case err != nil:
				fmt.Fprintln(&b, rel, err)
			case info.Mode().IsRegular():
				content, _ := os.ReadFile(path)
				exec := runtime.GOOS != "windows" && info.Mode()&0o111 != 0
				fmt.Fprintf(&b, "%s exec=%t %x\n", rel, exec, sha256.Sum256(content))
			case info.IsDir():
				fmt.Fprintf(&b, "%s/\n", rel)
			default: // a symlink or a junction
				target, _ := os.Readlink(path)
				fmt.Fprintf(&b, "%s -> %s\n", rel, s.normalize(target))
			}
			return nil
		})
	}
	lock, _ := os.ReadFile(filepath.Join(s.Vars["XDG_STATE_HOME"], "skills", ".skill-lock.json"))
	var parsed struct {
		Skills map[string]map[string]any `json:"skills"`
	}
	json.Unmarshal(lock, &parsed)
	for _, e := range parsed.Skills {
		delete(e, "installedAt")
		delete(e, "updatedAt")
	}
	out, _ := json.MarshalIndent(parsed, "", " ")
	b.Write(bytes.TrimSpace(out))
	return b.String()
}
