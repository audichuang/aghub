package e2e_test

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/connections"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go/server"
)

// A private repository whose token only this machine holds is imported, checked
// and updated on a remote that has none.
func TestPrivateSourceOnARemote(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("serves git over CGI, which git for Windows was not tried with")
	}
	source := newGitSource(t)
	source.publish("private-skill", "first version")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{
		"GIT_PROJECT_ROOT=" + filepath.Dir(filepath.Dir(source.repo)), "GIT_HTTP_EXPORT_ALL=1",
	}}
	var refused atomic.Int32
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, password, _ := r.BasicAuth(); password != "only-here" {
			refused.Add(1)
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r.URL.Path = strings.Replace(r.URL.Path, "/o/r.git/", "/o/r/", 1)
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(site.Close)
	source.git("config", "--global", "http.sslVerify", "false") // until the next newGitSource
	u, _ := url.Parse(site.URL)
	port, _ := strconv.Atoi(u.Port())
	repo := site.URL + "/o/r"

	empty := func() (server.Keyring, error) { return &memoryKeyring{items: map[string]string{}}, nil }
	remote, _, err := platform.StartServer(server.Options{Keyring: empty})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remote.Close() })
	fake := &connections.Fake{Port: remote.Port(), Forwarding: true}
	was := connections.DefaultBackend
	connections.DefaultBackend = fake
	connections.GitToken = func(source string) (*logic.ForwardedToken, error) {
		if source != repo {
			return nil, nil
		}
		return &logic.ForwardedToken{Token: "only-here", Origin: &logic.ResolvedOrigin{Scheme: "https", Host: u.Hostname(), Port: &port}}, nil
	}
	t.Cleanup(func() { connections.DefaultBackend, connections.GitToken = was, nil })

	w := openWith(t, empty, logic.Connection{Label: "devbox", SSHTarget: "devbox"})
	scan := func() {
		w.go_("/skills")
		w.click(tr.T("addSkill"))
		w.click(tr.T("importFromGitRepository"))
		w.fill(tr.T("githubRepoUrl"), repo)
		w.button(tr.T("scanRepo"))
	}
	scan() // this machine's server is sent no token, and has none
	w.until("the refusal", func() bool { return refused.Load() > 0 && !w.has_(tr.T("installSelected")) && w.has_(tr.T("scanRepo")) })

	w.go_("/skills")
	w.click(tr.T("connSwitcherLabel"))
	w.click("devbox")
	w.until("the connection", func() bool { return len(fake.Calls()) > 0 })
	scan()
	w.pick("Claude Code")
	w.button(tr.T("installSelected"))
	installed := at(".claude", "skills", "private-skill", "SKILL.md")
	w.until("the skill installed", func() bool { return exists(installed) })
	w.button(tr.T("done"))

	source.publish("private-skill", "second version")
	w.go_("/skills?skill=private-skill")
	w.click(tr.T("refreshSkills"))
	w.sees(tr.T("apply"))
	w.Advance(time.Minute)
	w.button(tr.T("apply"))
	w.until("the new version", func() bool {
		b, _ := os.ReadFile(installed)
		return strings.Contains(string(b), "second version")
	})
	w.sees(tr.T("skillSyncedSuccessfully"))
	// The home is every test's, and this source is about to go.
	w.aghub(home, "-g", "delete", "skills", "private-skill", "--all-agents", "--yes")
}
