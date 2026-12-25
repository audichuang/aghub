package parity

// A fake github.com behind a proxy, for the networks of #120: repositories are
// real git repositories, ZIPs are what `git archive` makes of them.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/cgi"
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
		git.StallTimeout, git.LsRemoteTimeout, update.FetchTimeout = stall, stall, stall
		git.PipeWait = time.Second
	}
}

// policy is what the proxy does.
type policy struct {
	block     map[string]bool // host: 403
	blackhole map[string]bool // host: accepted, never answered
	deadGit   bool            // git's own requests are never answered either
	login     string          // "user:password" the proxy asks for
	challenge string          // Proxy-Authenticate, "Basic" by default
	apiQuota  int             // x-ratelimit-remaining of tree answers, 0 = plenty
}

type fakeGithub struct {
	sandboxes atomic.Int64 // each gets its own folder

	t       *testing.T
	served  string // <served>/o/<name>.git
	ca      string // PEM file
	proxy   string // host:port
	mu      sync.Mutex
	policy  policy
	tunnels []string // hosts asked for
}

// renamedBranches are old names github.com still serves archives under.
var renamedBranches = map[string]map[string]string{"renamed": {"master": "v3"}}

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

func (g *fakeGithub) git(repo string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"--git-dir=" + filepath.Join(g.served, "o", repo+".git")}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	return cmd.Output()
}

func (g *fakeGithub) rev(repo, name string) (string, bool) {
	out, err := g.git(repo, "rev-parse", "--verify", "--quiet", name)
	return strings.TrimSpace(string(out)), err == nil
}

// zip is the archive of rev, with top as its folder.
func (g *fakeGithub) zip(repo, rev, top string) []byte {
	out, err := g.git(repo, "archive", "--format=zip", "--prefix="+top+"/", rev)
	if err != nil {
		g.t.Error("git archive:", err)
	}
	return out
}

func (g *fakeGithub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch r.Host {
	case "api.github.com":
		g.api(w, r, parts)
		return
	case "codeload.github.com": // /o/<repo>/zip/<sha or refs/heads/name>
		if len(parts) < 4 || parts[2] != "zip" {
			break
		}
		repo, ref := parts[1], strings.Join(parts[3:], "/")
		commit, ok := g.rev(repo, ref+"^{commit}")
		if !ok {
			break
		}
		tag := `"zip-` + commit + `"`
		w.Header().Set("Etag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		if r.Method != http.MethodHead {
			w.Write(g.zip(repo, commit, repo+"-"+ref[strings.LastIndex(ref, "/")+1:]))
		}
		return
	case "raw.githubusercontent.com": // /o/<repo>/<sha>/<path>
		if len(parts) < 4 {
			break
		}
		if content, err := g.git(parts[1], "cat-file", "blob", parts[2]+":"+strings.Join(parts[3:], "/")); err == nil {
			w.Write(content)
			return
		}
	case "github.com":
		if r.URL.Path == "/audichuang/aghub/archive/HEAD.zip" { // doctor's probe
			return
		}
		if strings.Contains(r.URL.Path, ".git/") { // smart HTTP, for a git that works
			if g.current().deadGit {
				<-r.Context().Done()
				return
			}
			gitPath, err := exec.LookPath("git")
			if err != nil {
				break
			}
			backend := &cgi.Handler{Path: gitPath, Args: []string{"http-backend"},
				Env:        []string{"GIT_PROJECT_ROOT=" + g.served, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1"},
				InheritEnv: []string{"PATH", "SystemRoot", "HOME", "TEMP", "TMP"}}
			backend.ServeHTTP(w, r)
			return
		}
		if len(parts) >= 5 && parts[2] == "raw" {
			if _, ok := g.rev(parts[1], parts[3]+":"+strings.Join(parts[4:], "/")); !ok {
				break // github.com answers this itself
			}
			http.Redirect(w, r, "https://raw.githubusercontent.com/o/"+parts[1]+"/"+strings.Join(parts[3:], "/"), http.StatusFound)
			return
		}
		if len(parts) == 3 && parts[2] == "commits.atom" {
			out, err := g.git(parts[1], "symbolic-ref", "--short", "HEAD")
			if err != nil {
				break
			}
			fmt.Fprintf(w, `<feed xmlns="http://www.w3.org/2005/Atom"><link type="application/atom+xml" rel="self" `+
				`href="https://github.com/o/%s/commits/%s.atom"/><entry><link rel="self" href="x"/></entry></feed>`,
				parts[1], strings.TrimSpace(string(out)))
			return
		}
		if len(parts) >= 4 && parts[2] == "archive" {
			repo, ref := parts[1], strings.TrimSuffix(strings.Join(parts[3:], "/"), ".zip")
			to := ""
			if name := renamedBranches[repo][ref]; name != "" {
				to = name // as github.com does: no "refs/heads/"
			} else if _, ok := g.rev(repo, "refs/heads/"+ref); ok {
				to = "refs/heads/" + ref
			} else if _, ok := g.rev(repo, "refs/tags/"+ref); ok {
				to = "refs/tags/" + ref
			} else if commit, ok := g.rev(repo, ref+"^{commit}"); ok {
				to = commit
			} else {
				break
			}
			http.Redirect(w, r, "https://codeload.github.com/o/"+repo+"/zip/"+to, http.StatusFound)
			return
		}
		if len(parts) >= 6 && parts[2] == "releases" {
			return
		}
	}
	http.NotFound(w, r)
}

// api is as much of the REST API as aghub asks: commits, trees and blobs.
func (g *fakeGithub) api(w http.ResponseWriter, r *http.Request, parts []string) {
	if r.URL.Path == "/rate_limit" {
		return
	}
	if len(parts) < 5 || parts[0] != "repos" {
		http.NotFound(w, r)
		return
	}
	repo, last := parts[2], parts[len(parts)-1]
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	switch {
	case parts[3] == "commits":
		commit, ok := g.rev(repo, strings.Join(parts[4:], "/")+"^{commit}")
		tree, _ := g.rev(repo, commit+"^{tree}")
		if ok {
			reply(map[string]any{"sha": commit, "commit": map[string]any{"tree": map[string]any{"sha": tree},
				"committer": map[string]any{"date": "2026-03-03T21:06:07Z"}}})
			return
		}
	case parts[3] == "git" && parts[4] == "trees":
		out, err := g.git(repo, "ls-tree", "-r", "-t", "-l", "--full-tree", last)
		if err != nil {
			break
		}
		var entries []map[string]any
		for line := range strings.Lines(string(out)) {
			meta, path, _ := strings.Cut(strings.TrimRight(line, "\n"), "\t")
			f := strings.Fields(meta) // mode type oid size
			e := map[string]any{"path": path, "mode": f[0], "type": f[1], "sha": f[2]}
			if size, err := strconv.Atoi(f[3]); err == nil {
				e["size"] = size
			}
			entries = append(entries, e)
		}
		if quota := g.current().apiQuota; quota > 0 {
			w.Header().Set("x-ratelimit-remaining", strconv.Itoa(quota))
			w.Header().Set("x-ratelimit-reset", "4000000000")
		}
		reply(map[string]any{"tree": entries, "truncated": false})
		return
	case parts[3] == "git" && parts[4] == "blobs":
		if content, err := g.git(repo, "cat-file", "blob", last); err == nil {
			w.Write(content)
			return
		}
	}
	http.NotFound(w, r)
}

func newFakeGithub(t *testing.T) *fakeGithub {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal(err)
	}
	g := &fakeGithub{t: t, served: t.TempDir()}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "aghub fake network"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2),
		DNSNames:  []string{"github.com", "api.github.com", "codeload.github.com", "raw.githubusercontent.com"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	g.ca = filepath.Join(t.TempDir(), "ca.pem")
	// git's TLS wants the leaf to chain to this file too.
	if err := os.WriteFile(g.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o644); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(g)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)

	var held []net.Conn
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := g.current()
		host, _, _ := net.SplitHostPort(r.Host)
		g.mu.Lock()
		g.tunnels = append(g.tunnels, host)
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
	bare := filepath.Join(g.served, "o", repo+".git")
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
