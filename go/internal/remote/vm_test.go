//go:build !windows

package remote

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/server"
)

func consoleWindow() uintptr { return 0 }

func runAPI() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	os.Exit(server.Main(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv("FAKE_API_VERSION")))
}

// vm is a machine: a real sshd on a port of its own, with keys of its own, that
// runs every command in a throwaway home, reached by the real ssh through a relay
// that can fail. Neither side reads anything of the user.
type vm struct {
	dir, home, bin string // bin is first on the machine's PATH
	Connection
	options []string // more lines of the ssh configuration

	mu      sync.Mutex
	links   []net.Conn
	silent  bool
	pending sync.WaitGroup
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func newVM(t *testing.T) *vm {
	t.Helper()
	// Under /tmp: the path of a ControlMaster's socket has to be short.
	dir, err := os.MkdirTemp("/tmp", "aghub vm")
	if err != nil {
		t.Fatal(err)
	}
	v := &vm{dir: dir, home: filepath.Join(dir, "home"), bin: filepath.Join(dir, "bin")}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, name := range []string{"host", "other", "user"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, name)).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	key, err := os.ReadFile(filepath.Join(dir, "user.pub"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "authorized"), string(key), 0o600)
	write(t, filepath.Join(v.bin, "README"), "", 0o600)
	// A home with a space and a profile that talks.
	write(t, filepath.Join(v.home, ".bash_profile"), "echo 'Welcome to the machine'\nstage=$HOME/keep tmp=$HOME/keep PATH='"+v.bin+"':$PATH\n", 0o600)
	write(t, filepath.Join(v.home, "keep"), "", 0o600)
	write(t, filepath.Join(dir, "login"), fmt.Sprintf(`#!/bin/sh
exec env -i HOME='%[1]s/home' XDG_RUNTIME_DIR='%[1]s/run' AGHUB_DATA_DIR='%[1]s/home/data' PATH='%[1]s/bin':/usr/bin:/bin \
	FAKE_API_VERSION=2.44.3 AGHUB_TEST_HOME='%[1]s/home' /bin/sh -c "$SSH_ORIGINAL_COMMAND"
`, dir), 0o700)

	sshd := "/usr/sbin/sshd"
	write(t, filepath.Join(dir, "sshd_config"), fmt.Sprintf(`HostKey "%[1]s/host"
AuthorizedKeysFile "%[1]s/authorized"
ForceCommand '%[1]s/login'
PidFile none
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
`, dir), 0o600)
	log, err := os.Create(filepath.Join(dir, "sshd.log"))
	if err != nil {
		t.Fatal(err)
	}
	// One sshd per connection: a daemon would need a port found free beforehand,
	// which another test can take in between.
	daemon, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := daemon.Accept()
			if err != nil {
				return
			}
			if f, err := c.(*net.TCPConn).File(); err == nil {
				session := exec.Command(sshd, "-i", "-e", "-f", filepath.Join(dir, "sshd_config"))
				session.Stdin, session.Stdout, session.Stderr = f, f, log
				if session.Start() == nil {
					go session.Wait()
				}
				f.Close()
			}
			c.Close()
		}
	}()
	relay, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go v.relay(relay, daemon.Addr().String())
	t.Cleanup(func() {
		relay.Close()
		daemon.Close()
		log.Close()
		if t.Failed() {
			said, _ := os.ReadFile(log.Name())
			t.Logf("sshd: %s", said)
		}
		v.noServers(t)
	})

	v.Connection = Connection{ID: "vm-1; rm -rf ~", SSHTarget: "vm"}
	v.configure(t, relay.Addr().(*net.TCPAddr).Port, "user")
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	client := filepath.Join(dir, "client")
	write(t, filepath.Join(client, "ssh"), fmt.Sprintf("#!/bin/sh\nexec '%s' -F '%s/ssh_config' \"$@\"\n", ssh, dir), 0o700)
	t.Setenv("PATH", client+":"+os.Getenv("PATH"))
	return v
}

func (v *vm) configure(t *testing.T, port int, key string, options ...string) {
	write(t, filepath.Join(v.dir, "ssh_config"), fmt.Sprintf(`Host *
	HostName 127.0.0.1
	Port %d
	IdentityFile "%[2]s/%[3]s"
	IdentitiesOnly yes
	IdentityAgent none
	UserKnownHostsFile "%[2]s/known_hosts"
	GlobalKnownHostsFile /dev/null
	%[4]s
`, port, v.dir, key, strings.Join(options, "\n\t")), 0o600)
	v.options = append([]string{strconv.Itoa(port)}, options...)
}

func (v *vm) port() int { n, _ := strconv.Atoi(v.options[0]); return n }

func (v *vm) relay(l net.Listener, to string) {
	for {
		from, err := l.Accept()
		if err != nil {
			return
		}
		out, err := net.Dial("tcp4", to)
		if err != nil {
			from.Close()
			continue
		}
		v.mu.Lock()
		v.links = append(v.links, from, out)
		v.mu.Unlock()
		pass := func(a, b net.Conn) {
			buffer := make([]byte, 32<<10)
			for {
				n, err := a.Read(buffer)
				v.mu.Lock()
				silent := v.silent
				v.mu.Unlock()
				if !silent {
					if n > 0 {
						_, _ = b.Write(buffer[:n])
					}
					if err != nil {
						b.Close()
					}
				}
				if err != nil {
					return
				}
			}
		}
		go pass(from, out)
		go pass(out, from)
	}
}

// drop cuts every link there is. Silently, nobody hears of it, and nothing gets
// through until heal.
func (v *vm) drop(silently bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.silent = silently
	if !silently {
		for _, c := range v.links {
			c.Close()
		}
		v.links = nil
	}
}

// servers are the aghub-api processes of the machine.
func (v *vm) servers() string {
	out, _ := exec.Command("ps", "-ww", "-A", "-o", "pid=,args=").Output()
	var found []string
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, v.dir) && strings.Contains(line, "--port 0") {
			found = append(found, strings.TrimSpace(line))
		}
	}
	return strings.Join(found, "\n")
}

func (v *vm) pid(t *testing.T) int {
	t.Helper()
	first, _, _ := strings.Cut(v.servers(), " ")
	pid, err := strconv.Atoi(first)
	if err != nil {
		t.Fatalf("no server: %q", v.servers())
	}
	return pid
}

// api writes an aghub-api of that version to path; run is the program behind it,
// the Go build unless given.
func (v *vm) api(t *testing.T, path, version, run string) string {
	t.Helper()
	if run == "" {
		if run = filepath.Join(v.dir, "aghub-api-go"); !exists(run) {
			link(t, run)
		}
	}
	write(t, path, fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'aghub-api %s'; exit; fi\nexec '%s' \"$@\"\n", version, run), 0o700)
	return path
}

func (v *vm) local() string { return filepath.Join(v.home, ".local/bin/aghub-api") }

// versionAt is the version the aghub-api at path says it is.
func versionAt(path string) string {
	out, err := exec.Command(path, "--version").CombinedOutput()
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(strings.TrimPrefix(string(out), "aghub-api "))
}

func (v *vm) noServers(t *testing.T) {
	t.Helper()
	eventually(t, "no server on the machine", func() bool { return v.servers() == "" })
}

// Both builds of the server, over a link of its own and under a ControlMaster of
// the user.
func TestConnect(t *testing.T) {
	builds := map[string]string{"go": ""}
	if rust := os.Getenv("AGHUB_API_ORACLE"); rust != "" {
		builds["rust"] = rust
	}
	for name, run := range builds {
		for _, master := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/master=%t", name, master), func(t *testing.T) {
				v := newVM(t)
				version := "2.44.3"
				if run != "" {
					version = versionAt(run)
				}
				v.api(t, v.local(), version, run)
				if master {
					v.configure(t, v.port(), "user", "ControlMaster auto", `ControlPath "`+v.dir+`/%%C"`, "ControlPersist 60")
					t.Cleanup(func() { _ = exec.Command("ssh", "-O", "exit", "vm").Run() })
				}
				m := newManager(t, Options{Version: version})
				r, err := m.Connect(t.Context(), v.Connection)
				if err != nil {
					t.Fatal(err)
				}
				if !r.SupportsCredentialForwarding || !m.Connected(v.ID) {
					t.Errorf("%+v", r)
				}
				base := "http://localhost:" + strconv.Itoa(r.Port) + "/api/v1/"
				res, err := http.Get(base + "agents")
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode != 200 || !strings.Contains(string(body), `"claude"`) {
					t.Errorf("%s %s", res.Status, body)
				}
				// Only the Go build has these. The app shows the 404 of the first
				// as the check's failure, and asks for the second only when a
				// server said it is blocked.
				for _, path := range []string{"doctor/network", "archives"} {
					if name == "rust" {
						res, err := http.Post(base+path, "", nil)
						if err != nil {
							t.Fatal(err)
						}
						body, _ := io.ReadAll(res.Body)
						res.Body.Close()
						if res.StatusCode != 404 || !strings.Contains(string(body), "' not found") {
							t.Errorf("%s: %s %s", path, res.Status, body)
						}
					}
				}
				if log, err := os.Stat(filepath.Join(v.dir, "run/aghub-api.vm-1rm-rf.log")); err != nil || log.Mode().Perm() != 0o600 {
					t.Error(log, err)
				}

				start := time.Now()
				m.Disconnect(v.ID)
				if took := time.Since(start); took > endTimeout-time.Second {
					t.Errorf("disconnecting took %s", took)
				}
				v.noServers(t)
				if answers(t.Context(), r.Port) || m.Connected(v.ID) {
					t.Error("the tunnel is still up")
				}
			})
		}
	}
}

// What ends a connection is told once, leaves nothing behind, and the next
// attempt works.
func TestLosingTheConnection(t *testing.T) {
	was := aliveSeconds
	t.Cleanup(func() { aliveSeconds = was })
	aliveSeconds = 1
	for name, end := range map[string]func(*testing.T, *vm){
		"server killed":         func(t *testing.T, v *vm) { _ = syscall.Kill(v.pid(t), syscall.SIGKILL) },
		"link closed":           func(_ *testing.T, v *vm) { v.drop(false) },
		"link silently dropped": func(_ *testing.T, v *vm) { v.drop(true) },
	} {
		t.Run(name, func(t *testing.T) {
			v := newVM(t)
			v.api(t, v.local(), "2.44.3", "")
			m := newManager(t, Options{})
			lost := make(chan string, 9)
			m.OnDisconnected(func(id string) { lost <- id })
			if _, err := m.Connect(t.Context(), v.Connection); err != nil {
				t.Fatal(err)
			}
			end(t, v)
			select {
			case id := <-lost:
				if id != v.ID || m.Connected(v.ID) {
					t.Error(id)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("not noticed")
			}
			v.drop(false) // a dropped link is back
			v.noServers(t)
			if _, err := m.Connect(t.Context(), v.Connection); err != nil {
				t.Error("reconnecting:", err)
			}
			m.Disconnect(v.ID)
			if len(lost) != 0 {
				t.Error("told twice")
			}
		})
	}
}

func TestKilledAppLeavesNothing(t *testing.T) {
	v := newVM(t)
	v.api(t, v.local(), "2.44.3", "")
	killApp(t, v.Connection)
	v.noServers(t)
	eventually(t, "no ssh here", func() bool {
		out, _ := exec.Command("ps", "-ww", "-A", "-o", "args=").Output()
		return !strings.Contains(string(out), v.dir+"/ssh_config")
	})
}

func TestCannotConnect(t *testing.T) {
	expect := func(t *testing.T, v *vm, o Options, wantKind string, says ...string) {
		t.Helper()
		_, err := newManager(t, o).Connect(t.Context(), v.Connection)
		k, said := kind(err)
		if k != wantKind {
			t.Errorf("%s, not %s", said, wantKind)
		}
		for _, w := range says {
			if !strings.Contains(said, w) {
				t.Errorf("%q does not say %q", said, w)
			}
		}
		v.noServers(t)
	}
	t.Run("wrong host key", func(t *testing.T) {
		v := newVM(t)
		key, _ := os.ReadFile(filepath.Join(v.dir, "other.pub"))
		write(t, filepath.Join(v.dir, "known_hosts"), fmt.Sprintf("[127.0.0.1]:%d %s", v.port(), key), 0o600)
		expect(t, v, Options{}, "unreachable", "HOST IDENTIFICATION HAS CHANGED", "Host key verification failed.")
	})
	t.Run("no permission", func(t *testing.T) {
		v := newVM(t)
		v.configure(t, v.port(), "other")
		expect(t, v, Options{}, "unreachable", "Permission denied (publickey)")
	})
	t.Run("nobody there", func(t *testing.T) {
		v := newVM(t)
		port, _ := freePort()
		v.configure(t, port, "user")
		expect(t, v, Options{}, "unreachable", "Connection refused")
		reaches(t, newManager(t, Options{}), "vm")
	})
	t.Run("an option for a host", func(t *testing.T) {
		v := newVM(t)
		v.SSHTarget = "-oProxyCommand=touch " + v.dir + "/hacked"
		expect(t, v, Options{}, "unreachable")
		if exists(v.dir + "/hacked") {
			t.Error("ssh took the host for an option")
		}
	})
	t.Run("aghub-api missing", func(t *testing.T) {
		v := newVM(t)
		write(t, filepath.Join(v.bin, "uname"), "#!/bin/sh\necho Darwin x86_64\n", 0o700)
		expect(t, v, Options{}, "deployFailed", "cargo not found")
		v.RemoteAghubPath = "/nowhere/aghub-api"
		expect(t, v, Options{}, "deployFailed", "custom path '/nowhere/aghub-api'")
	})
	t.Run("port taken here", func(t *testing.T) {
		v := newVM(t)
		v.api(t, v.local(), "2.44.3", "")
		// Something that even answers as aghub-api does.
		taken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"agents":[]}`) }))
		defer taken.Close()
		was := freePort
		defer func() { freePort = was }()
		freePort = func() (int, error) { return taken.Listener.Addr().(*net.TCPAddr).Port, nil }
		expect(t, v, Options{}, "tunnelFailed", "in use")
	})
	t.Run("the server does not start", func(t *testing.T) {
		v := newVM(t)
		write(t, v.local(), "#!/bin/sh\nif [ \"$1\" = --version ]; then echo aghub-api 2.44.3; exit; fi\necho 'server error: boom' >&2; exit 1\n", 0o700)
		expect(t, v, Options{}, "deployFailed", "did not report a port", "boom")
	})
	t.Run("a newer aghub-api", func(t *testing.T) {
		v := newVM(t)
		v.api(t, v.local(), "2.45.0", "")
		expect(t, v, Options{Binary: v.api(t, filepath.Join(v.dir, "new"), "2.44.3", "")}, "incompatible", "2.45.0")
		if got := versionAt(v.local()); got != "2.45.0" {
			t.Errorf("replaced by %s unasked", got)
		}
	})
}

func TestDisconnectWhileConnecting(t *testing.T) {
	v := newVM(t)
	write(t, v.local(), "#!/bin/sh\ntouch \"$HOME/started\"\nsleep 60\n", 0o700)
	m := newManager(t, Options{})
	failed := make(chan error, 1)
	go func() { _, err := m.Connect(context.Background(), v.Connection); failed <- err }()
	eventually(t, "asked for the version", func() bool { return exists(v.home + "/started") })
	start := time.Now()
	m.Disconnect(v.ID)
	if err := <-failed; err == nil || time.Since(start) > 5*time.Second {
		t.Error(err, time.Since(start))
	}
	if m.Connected(v.ID) {
		t.Error("connected")
	}
}

// Nothing of an install is left beside the binary, whatever came of it.
func (v *vm) clean(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".aghub-api") {
			t.Errorf("left: %s", e.Name())
		}
	}
	if !exists(v.home + "/keep") {
		t.Error("removed a file the login profile names")
	}
}

func TestInstall(t *testing.T) {
	// A binary at hand goes where the look finds one, in place.
	for name, c := range map[string]struct{ path, custom, old string }{
		"none there":       {".local/bin/aghub-api", "", ""},
		"older patch":      {".cargo/bin/aghub-api", "", "2.44.1"},
		"incompatible":     {".cargo/bin/aghub-api", "", "2.30.0"},
		"at a custom path": {"my tools/it's/aghub-api", "~/my tools/it's/aghub-api", ""},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVM(t)
			target := filepath.Join(v.home, c.path)
			if c.old != "" {
				v.api(t, target, c.old, "")
			}
			v.RemoteAghubPath = c.custom
			m := newManager(t, Options{Binary: v.api(t, filepath.Join(v.dir, "new one"), "2.44.3", "")})
			if _, err := m.Connect(t.Context(), v.Connection); err != nil {
				t.Fatal(err)
			}
			if got := versionAt(target); got != "2.44.3" {
				t.Error(got)
			}
			v.clean(t, filepath.Dir(target))
			m.Disconnect(v.ID)
		})
	}

	t.Run("up to date", func(t *testing.T) {
		v := newVM(t)
		v.api(t, v.local(), "2.44.9", "")
		m := newManager(t, Options{Binary: "/nowhere"})
		if _, err := m.Connect(t.Context(), v.Connection); err != nil || versionAt(v.local()) != "2.44.9" {
			t.Error(err, versionAt(v.local()))
		}
		m.Disconnect(v.ID)

		// Unless asked for.
		m = newManager(t, Options{Binary: v.api(t, filepath.Join(v.dir, "new"), "2.44.3", "")})
		r, err := m.Reinstall(t.Context(), v.Connection)
		if err != nil || !r.InstallSucceeded || !r.Compatible || *r.APIVersion != "2.44.3" || *r.InstallMessage != "aghub-api reinstalled" {
			t.Errorf("%+v %v", r, err)
		}
	})

	// A new binary that does not run there never replaces the old one: a
	// compatible one goes on being used, another fails.
	for old, works := range map[string]bool{"2.44.1": true, "2.30.0": false, "": false} {
		t.Run("broken binary over "+old, func(t *testing.T) {
			v := newVM(t)
			if old != "" {
				v.api(t, v.local(), old, "")
			}
			broken := filepath.Join(v.dir, "broken")
			write(t, broken, "#!/bin/sh\necho 'wrong libc' >&2\nexit 1\n", 0o700)
			m := newManager(t, Options{Binary: broken})
			_, err := m.Connect(t.Context(), v.Connection)
			if k, said := kind(err); works != (err == nil) || !works && (k != "deployFailed" || !strings.Contains(said, "wrong libc")) {
				t.Error(err)
			}
			if old != "" && versionAt(v.local()) != old {
				t.Errorf("replaced by %s", versionAt(v.local()))
			}
			v.clean(t, filepath.Dir(v.local()))
			m.Disconnect(v.ID)
		})
	}

	t.Run("a cut upload", func(t *testing.T) {
		v := newVM(t)
		v.api(t, v.local(), "2.44.1", "")
		script := v.replaceAPI("", `cat >"$stage"
if [ "$(wc -c <"$stage")" -ne 99 ]; then echo 'the upload was cut short' >&2; exit 1; fi`)
		if _, err := v.run(t.Context(), "remote install", script, []byte("#!/bin/sh\n")); err == nil || !strings.Contains(err.Error(), "cut short") {
			t.Error(err)
		}
		if got := versionAt(v.local()); got != "2.44.1" {
			t.Error(got)
		}
		v.clean(t, filepath.Dir(v.local()))
	})

	t.Run("redeploy over a newer one", func(t *testing.T) {
		v := newVM(t)
		v.api(t, v.local(), "2.45.0", "")
		m := newManager(t, Options{Binary: v.api(t, filepath.Join(v.dir, "new"), "2.44.3", "")})
		if _, err := m.ForceRedeploy(t.Context(), v.Connection); err != nil {
			t.Error(err)
		}
		m.Disconnect(v.ID)
	})

	for uname, triple := range map[string]string{
		"Linux x86_64": "x86_64-unknown-linux-gnu", "Linux aarch64": "aarch64-unknown-linux-gnu", "Darwin arm64": "aarch64-apple-darwin",
	} {
		t.Run("the release's, "+uname, func(t *testing.T) {
			v := newVM(t)
			write(t, filepath.Join(v.bin, "uname"), "#!/bin/sh\necho "+uname+"\n", 0o700)
			archive := filepath.Join(v.dir, "archive")
			v.api(t, filepath.Join(v.dir, "new/aghub-api"), "2.44.3", "")
			if out, err := exec.Command("tar", "-czf", archive, "-C", filepath.Join(v.dir, "new"), "aghub-api").CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
			var asked []string
			answer := http.NotFound
			site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.URL.Path)
				answer(w, r)
			}))
			defer site.Close()
			was := releases
			defer func() { releases = was }()
			releases = site.URL
			t.Setenv("AGHUB_REMOTE_API_BINARY", "") // it would go first on a machine like this one
			m := newManager(t, Options{})
			if _, err := m.Connect(t.Context(), v.Connection); err == nil || !strings.Contains(err.Error(), "404") {
				t.Error(err)
			}
			answer = func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>a login page</html>") }
			if _, err := m.Connect(t.Context(), v.Connection); err == nil || exists(v.local()) {
				t.Error("installed what is no archive", err)
			}
			answer = func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, archive) }
			if _, err := m.Connect(t.Context(), v.Connection); err != nil {
				t.Error(err)
			}
			if want := "/v2.44.3/aghub-api-" + triple + ".tar.gz"; !slices.Equal(asked, []string{want, want, want}) {
				t.Errorf("%q", asked)
			}
			v.clean(t, filepath.Dir(v.local()))
			m.Disconnect(v.ID)
		})
	}

	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"this version":  {nil, "2.44.3 install --git=https://github.com/audichuang/aghub.git --tag=v2.44.3"},
		"a tag":         {map[string]string{"TAG": "v2.44.1"}, "2.44.1 install --git=https://github.com/audichuang/aghub.git --tag=v2.44.1"},
		"a branch wins": {map[string]string{"TAG": "v9.9.9", "BRANCH": "it's", "URL": "/a b"}, "2.44.3 install --git=/a b --branch=it's"},
	} {
		t.Run("cargo, "+name, func(t *testing.T) {
			v := newVM(t)
			for key, value := range c.env {
				t.Setenv("AGHUB_REMOTE_INSTALL_GIT_"+key, value)
			}
			write(t, filepath.Join(v.bin, "uname"), "#!/bin/sh\necho Darwin x86_64\n", 0o700)
			built := v.api(t, filepath.Join(v.dir, "built"), "2.44.3", "")
			write(t, filepath.Join(v.home, ".cargo/bin/cargo"), fmt.Sprintf(`#!/bin/sh
echo "$AGHUB_RELEASE_VERSION $*" >"$HOME/asked"
cp '%s' "$HOME/.cargo/bin/aghub-api"
`, built), 0o700)
			m := newManager(t, Options{})
			if _, err := m.Connect(t.Context(), v.Connection); err != nil {
				t.Error(err)
			}
			asked, _ := os.ReadFile(v.home + "/asked")
			if got := string(asked); got != c.want+" aghub-api --bin aghub-api --force\n" {
				t.Error(got)
			}
			m.Disconnect(v.ID)
		})
	}
}

func TestListDirectories(t *testing.T) {
	v := newVM(t)
	odd := []string{"a b", "it's; touch hacked", "line\n", "目錄"}
	for _, name := range append(odd, "src/deeper", ".hidden") {
		if err := os.MkdirAll(filepath.Join(v.home, "projects", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home, err := filepath.EvalSymlinks(v.home)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"~/projects", home + "/projects", "projects/../projects"} {
		if dir[0] == 'p' {
			dir = "~/" + dir
		}
		l, err := ListDirectories(t.Context(), v.Connection, dir)
		var names []string
		for _, e := range l.Entries {
			names = append(names, e.Name)
		}
		if want := append([]string{"..", ".hidden"}, "a b", "it's; touch hacked", "line\n", "src", "目錄"); err != nil || l.Path != home+"/projects" ||
			l.Entries[0].Path != home || !slices.Equal(names, want) {
			t.Errorf("%s: %q %v", dir, l, err)
		}
	}
	for _, name := range odd {
		if l, err := ListDirectories(t.Context(), v.Connection, home+"/projects/"+name); err != nil || l.Path != home+"/projects/"+name {
			t.Errorf("%q %v", l, err)
		}
	}
	for _, dir := range []string{"", "~", "~/"} {
		if l, err := ListDirectories(t.Context(), v.Connection, dir); err != nil || l.Path != home {
			t.Errorf("%q: %q %v", dir, l, err)
		}
	}
	_, err = ListDirectories(t.Context(), v.Connection, "/nope")
	if k, said := kind(err); k != "remoteDirectoryFailed" || !strings.HasSuffix(said, "not a directory: /nope") {
		t.Error(err)
	}
	v.configure(t, v.port(), "other")
	_, err = ListDirectories(t.Context(), v.Connection, "~")
	if k, _ := kind(err); k != "unreachable" {
		t.Error(err)
	}
}
