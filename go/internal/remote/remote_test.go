package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/testhome"
)

// The test binary is also the ssh of the tests that need no machine, the
// aghub-api of the machine in vm_test.go, and an app to kill.
func TestMain(m *testing.M) {
	switch name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); {
	case name == "ssh":
		fakeSSH(os.Args[1:])
	case strings.HasPrefix(name, "aghub-api"):
		runAPI()
	}
	if c := os.Getenv("REMOTE_TEST_APP"); c != "" {
		runApp(c)
	}
	testhome.Main(m)
}

// link puts this binary at path.
func link(t *testing.T, path string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Link(self, path) == nil {
		return
	}
	data, err := os.ReadFile(self)
	if err == nil {
		err = os.WriteFile(path, data, 0o755)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// reply is what fakeSSH answers a look at the machine with.
type reply struct {
	Code           int
	Stdout, Stderr string
}

// scriptOf is the script in an ssh command line.
func scriptOf(args []string) string {
	word, _ := strings.CutPrefix(args[len(args)-1], `bash -lc 'eval "$(printf %s `)
	word, _ = strings.CutSuffix(word, ` | base64 -d)"'`)
	script, err := base64.StdEncoding.DecodeString(word)
	if err != nil {
		panic(err)
	}
	return string(script)
}

// fakeSSH is a machine with a server, as far as the scripts can tell. A tunnel
// is the server itself, and notes in $FAKE_SSH/ended that its input closed.
func fakeSSH(args []string) {
	dir := os.Getenv("FAKE_SSH")
	if window := consoleWindow(); window != 0 {
		_ = os.WriteFile(filepath.Join(dir, "window"), nil, 0o644)
	}
	i := slices.Index(args, "-L")
	switch script := scriptOf(args); {
	case strings.Contains(script, "--capabilities"):
		for exists(filepath.Join(dir, "hold")) {
			time.Sleep(10 * time.Millisecond)
		}
		var r reply
		data, err := os.ReadFile(filepath.Join(dir, "reply"))
		if err == nil {
			err = json.Unmarshal(data, &r)
		}
		if err != nil {
			panic(err)
		}
		os.Stdout.WriteString(r.Stdout)
		os.Stderr.WriteString(r.Stderr)
		os.Exit(r.Code)
	case strings.Contains(script, "nohup"):
		fmt.Print("Welcome!\nPID=4242\nPORT=8123\n")
	case i >= 0:
		address := strings.TrimSuffix(args[i+1], ":127.0.0.1:8123")
		go http.ListenAndServe(address, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"agents":[],"configured":false}`)
		}))
		fmt.Println("Welcome!\nTUNNEL=up")
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = os.WriteFile(filepath.Join(dir, "ended"), nil, 0o644)
	}
	os.Exit(0)
}

// useFakeSSH makes fakeSSH the ssh, in a folder with a space, answering looks
// with r.
func useFakeSSH(t *testing.T, r reply) (dir string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "with a space")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "ssh"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	link(t, filepath.Join(dir, name))
	data, _ := json.Marshal(r)
	if err := os.WriteFile(filepath.Join(dir, "reply"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_SSH", dir)
	t.Setenv("PATH", dir)
	return dir
}

func looked(version, capabilities string) reply {
	return reply{Stdout: "banner\nPLATFORM=Linux x86_64\naghub-api " + version + "\n" + capabilities}
}

const forwarding = "AGHUB_API_CAPABILITIES=git-credential-forwarding\n"

// runApp connects, says so and waits to be killed.
func runApp(connection string) {
	var c Connection
	if err := json.Unmarshal([]byte(connection), &c); err != nil {
		panic(err)
	}
	r, err := New(Options{Version: "2.44.3"}).Connect(context.Background(), c)
	fmt.Println(r.Port, err)
	select {}
}

// killApp has another process connect to c, and kills it.
func killApp(t *testing.T, c Connection) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(c)
	app := exec.Command(self)
	app.Env = append(os.Environ(), "REMOTE_TEST_APP="+string(data))
	out, err := app.StdoutPipe()
	if err == nil {
		err = app.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	var port int
	var failure string
	_, err = fmt.Fscanln(out, &port, &failure)
	if err != nil || failure != "<nil>" || !answers(t.Context(), port) {
		t.Errorf("the app did not connect: %d %s %v", port, failure, err)
	}
	_ = app.Process.Kill()
	_ = app.Wait()
}

// eventually waits for ok.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("not within 10 s: %s", what)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func newManager(t *testing.T, o Options) *Manager {
	if o.Version == "" {
		o.Version = "2.44.3"
	}
	m := New(o)
	t.Cleanup(m.Close)
	return m
}

// kind is the Kind of err and what it says.
func kind(err error) (string, string) {
	var e *Error
	if !errors.As(err, &e) {
		return "", fmt.Sprint(err)
	}
	return e.Kind, e.Error()
}

func TestArgs(t *testing.T) {
	port := 2222
	c := Connection{SSHTarget: "-oProxyCommand=x; rm -rf /", User: "alice", Port: &port}
	args := c.args("echo 'hi' && echo $x", "-N")
	want := []string{"-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=accept-new",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "-N", "-p", "2222", "-l", "alice", "--", c.SSHTarget}
	if last := len(args) - 1; !slices.Equal(args[:last], want) {
		t.Errorf("%q", args)
	} else if strings.Contains(args[last], "hi") || scriptOf(args) != "echo 'hi' && echo $x" {
		t.Errorf("the login shell sees the script: %s", args[last])
	}
	if args := (Connection{SSHTarget: "vm"}).args("x"); slices.Contains(args, "-p") || slices.Contains(args, "-l") {
		t.Errorf("%q", args)
	}
}

func TestQuote(t *testing.T) {
	for path, want := range map[string]string{
		"/opt/aghub-api": "'/opt/aghub-api'", "it's": `'it'\''s'`, "'": `''\'''`, "a; rm -rf / #": "'a; rm -rf / #'",
		"~/bin/it's $x": `"$HOME"/'bin/it'\''s $x'`, "~other/x": "'~other/x'",
	} {
		if got := shellPath(path); got != want {
			t.Errorf("%s: %s", path, got)
		}
	}
}

// Look, install and start have to mean the same file.
func TestExplicitPathIsTheSameEverywhere(t *testing.T) {
	c := Connection{RemoteAghubPath: "~/a b/aghub-api"}
	if got := c.findAPI() + c.findTarget(); got != "bin=\"$HOME\"/'a b/aghub-api'\ntarget=\"$HOME\"/'a b/aghub-api'\n" {
		t.Error(got)
	}
}

func TestValues(t *testing.T) {
	out := "noise\nOLDPID=9\n  PID=4242 \r\nPID=7\nPORT=70000\nZERO=0\nBAD=1;rm\nPATHS=/a b/c\n"
	for key, want := range map[string]int{"PID=": 4242, "PORT=": 0, "ZERO=": 0, "BAD=": 0, "NONE=": 0} {
		if got := number(out, key, 16); got != want {
			t.Errorf("%s %d", key, got)
		}
	}
	if got := value(out, "PATHS="); got != "/a b/c" {
		t.Error(got)
	}
}

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		local, remote        string
		compatible, upToDate bool
	}{
		{"1.1.1", "1.1.1", true, true},
		{"1.1.1", "1.1.9", true, true}, // left alone: another desktop's
		{"1.1.9", "1.1.1", true, false},
		{"1.1.1", "1.2.0", false, true},
		{"1.1.1", "2.0.0", false, true},
		{"1.10.0", "1.9.9", false, false},
		{"2.7.2-3-gabc1234", "2.7.2", true, true},
		{"2.7.2-3-gabc1234-dev", "2.7.9", true, true},
		{"2.7.2-3-gabc1234", "2.8.0", false, true},
		{"1.1.1", "garbage", false, false},
		{"1.1.1", "", false, false},
		{"1.1.1", "1", false, false},
	} {
		if compatible(c.local, c.remote) != c.compatible || upToDate(c.local, c.remote) != c.upToDate {
			t.Errorf("%+v", c)
		}
	}
}

func TestPlatform(t *testing.T) {
	for uname, want := range map[string]string{
		"Darwin arm64": "darwin/arm64", "Linux x86_64": "linux/amd64", "Linux aarch64": "linux/arm64",
		"Windows_NT x86_64": "", "Linux riscv64": "", "": "",
	} {
		if got := goPlatform(uname); got != want {
			t.Errorf("%q: %q", uname, got)
		}
	}
}

func TestProbe(t *testing.T) {
	version := func(v string) *string { return &v }
	for name, c := range map[string]struct {
		reply reply
		want  TestResult
	}{
		"compatible": {looked("2.44.1", forwarding), TestResult{Reachable: true, APIPresent: true, APIVersion: version("2.44.1"), Compatible: true,
			Message: "aghub-api 2.44.1 (compatible)", SupportsCredentialForwarding: true}},
		"older": {looked("2.30.0", ""), TestResult{Reachable: true, APIPresent: true, APIVersion: version("2.30.0"),
			Message: "aghub-api 2.30.0 (incompatible with 2.44.3)"}},
		"other capabilities": {looked("2.44.3", "AGHUB_API_CAPABILITIES=foo git-credential\nX_"+forwarding), TestResult{Reachable: true, APIPresent: true,
			APIVersion: version("2.44.3"), Compatible: true, Message: "aghub-api 2.44.3 (compatible)"}},
		"one of several capabilities": {looked("2.44.3", "AGHUB_API_CAPABILITIES=foo git-credential-forwarding bar\n"), TestResult{Reachable: true, APIPresent: true,
			APIVersion: version("2.44.3"), Compatible: true, Message: "aghub-api 2.44.3 (compatible)", SupportsCredentialForwarding: true}},
		"missing": {reply{Code: 127, Stderr: "bash: aghub-api: command not found\n"}, TestResult{Reachable: true,
			Message: "bash: aghub-api: command not found"}},
		"not executable": {reply{Code: 126, Stderr: "Permission denied"}, TestResult{Reachable: true, Message: "Permission denied"}},
		"silent failure": {reply{Code: 3}, TestResult{Reachable: true, Message: "aghub-api exited with status 3"}},
		"another program": {reply{Stdout: "some other tool 1.0\n"}, TestResult{Reachable: true,
			Message: "aghub-api responded without a parseable version"}},
		"ssh failed": {reply{Code: 255, Stderr: "Host key verification failed.\n"}, TestResult{Message: "Host key verification failed."}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := useFakeSSH(t, c.reply)
			got := newManager(t, Options{}).Test(t.Context(), Connection{SSHTarget: "vm"})
			a, _ := json.Marshal(got)
			b, _ := json.Marshal(c.want)
			if string(a) != string(b) {
				t.Errorf("%s\nwant %s", a, b)
			}
			if exists(filepath.Join(dir, "window")) {
				t.Error("ssh had a console window")
			}
		})
	}
}

func TestNoSSH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := newManager(t, Options{})
	if r := m.Test(t.Context(), Connection{SSHTarget: "vm"}); r.Reachable || !strings.Contains(r.Message, "executable file not found") {
		t.Errorf("%+v", r)
	}
	_, err := m.Connect(t.Context(), Connection{ID: "vm", SSHTarget: "vm"})
	if k, _ := kind(err); k != "unreachable" {
		t.Error(err)
	}
}

func TestSession(t *testing.T) {
	dir := useFakeSSH(t, looked("2.44.3", forwarding))
	ended := func() bool { return exists(filepath.Join(dir, "ended")) }
	m := newManager(t, Options{})
	lost := make(chan string, 1)
	defer m.OnDisconnected(func(id string) { lost <- id })()
	c := Connection{ID: "vm", Label: "VM", SSHTarget: "vm"}

	// Two at once are one.
	results := make(chan Result, 2)
	for range 2 {
		go func() {
			r, err := m.Connect(context.Background(), c)
			if err != nil {
				t.Error(err)
			}
			results <- r
		}()
	}
	first, second := <-results, <-results
	if first != second || !first.SupportsCredentialForwarding || !answers(t.Context(), first.Port) {
		t.Fatal(first, second)
	}
	c.Label = "renamed"
	if again, err := m.Connect(t.Context(), c); again != first || err != nil {
		t.Error("not reused", again, err)
	}
	for name, call := range map[string]func() error{
		"redeploy":  func() error { _, err := m.ForceRedeploy(t.Context(), c); return err },
		"reinstall": func() error { _, err := m.Reinstall(t.Context(), c); return err },
	} {
		if k, said := kind(call()); k != "alreadyConnecting" {
			t.Errorf("%s of a live connection: %s", name, said)
		}
	}
	if !m.Connected("vm") || m.Connected("other") || ended() {
		t.Error("not connected")
	}

	// The same connection leading elsewhere is another.
	c.SSHTarget = "vm2"
	moved, err := m.Connect(t.Context(), c)
	if err != nil || moved.Port == first.Port || !ended() {
		t.Error("still at the old host", moved, err)
	}
	m.Disconnect("vm")
	if m.Connected("vm") || answers(t.Context(), moved.Port) {
		t.Error("still connected")
	}
	m.Disconnect("vm")
	select {
	case id := <-lost:
		t.Errorf("a wanted end was reported: %s", id)
	default:
	}
}

// The wait ends with its context, the attempt goes on for the next.
func TestGivingUpTheWait(t *testing.T) {
	useFakeSSH(t, looked("2.44.3", ""))
	m := newManager(t, Options{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := Connection{ID: "vm", SSHTarget: "vm"}
	if _, err := m.Connect(ctx, c); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	eventually(t, "connected", func() bool { return m.Connected("vm") })
}

func TestKillingTheAppEndsTheTunnel(t *testing.T) {
	dir := useFakeSSH(t, looked("2.44.3", ""))
	killApp(t, Connection{ID: "vm", SSHTarget: "vm"})
	eventually(t, "ssh saw its input close", func() bool { return exists(filepath.Join(dir, "ended")) })
}

func TestCloseEndsEverything(t *testing.T) {
	dir := useFakeSSH(t, looked("2.44.3", ""))
	m := New(Options{Version: "2.44.3"})
	if _, err := m.Connect(t.Context(), Connection{ID: "vm", SSHTarget: "vm"}); err != nil {
		t.Fatal(err)
	}
	m.Close()
	if !exists(filepath.Join(dir, "ended")) {
		t.Error("the tunnel is still up")
	}
	if _, err := m.Connect(t.Context(), Connection{ID: "vm", SSHTarget: "vm"}); err == nil {
		t.Error("connected after the end")
	}
}

// A reinstall holds the place of the connection, and ends with the app.
func TestReinstallKeepsOthersOut(t *testing.T) {
	dir := useFakeSSH(t, looked("2.44.3", ""))
	hold := filepath.Join(dir, "hold")
	if err := os.WriteFile(hold, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m := newManager(t, Options{})
	c := Connection{ID: "vm", SSHTarget: "vm"}
	ended := make(chan error, 1)
	go func() { _, err := m.Reinstall(context.Background(), c); ended <- err }()
	eventually(t, "the reinstall runs", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.sessions["vm"] != nil
	})
	if _, err := m.Connect(t.Context(), c); err == nil {
		t.Error("connected during the reinstall")
	} else if k, said := kind(err); k != "alreadyConnecting" {
		t.Error(said)
	}
	if m.Connected("vm") {
		t.Error("a reinstall counts as connected")
	}
	m.Close()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("the reinstall did not fail")
		}
	case <-time.After(time.Second):
		t.Error("the reinstall outlives the app")
	}
}

func TestParseDirectories(t *testing.T) {
	entry := func(name, path string) DirectoryEntry { return DirectoryEntry{name, path} }
	for name, c := range map[string]struct {
		out  string
		want DirectoryListing
	}{
		"sorted, parent first": {"\x00PWD\t/home/alice\x00/home/alice/zebra\x00/home/alice/apple\x00",
			DirectoryListing{"/home/alice", []DirectoryEntry{entry("..", "/home"), entry("apple", "/home/alice/apple"), entry("zebra", "/home/alice/zebra")}}},
		"odd names": {"\x00PWD\t/h\x00/h/My Project\x00/h/tab\tname\x00/h/line\n\x00/h/目录\x00",
			DirectoryListing{"/h", []DirectoryEntry{entry("..", "/"), entry("My Project", "/h/My Project"), entry("line\n", "/h/line\n"),
				entry("tab\tname", "/h/tab\tname"), entry("目录", "/h/目录")}}},
		"the root":       {"\x00PWD\t/\x00/bin\x00", DirectoryListing{"/", []DirectoryEntry{entry("bin", "/bin")}}},
		"after a banner": {"/not/a/folder\x00PWD\t/h\x00", DirectoryListing{"/h", []DirectoryEntry{entry("..", "/")}}},
	} {
		got, ok := parseDirectories(c.out)
		if !ok || got.Path != c.want.Path || !slices.Equal(got.Entries, c.want.Entries) {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
	for _, out := range []string{"", "/home/a/src\x00", "\x00PWD\t\x00/x\x00"} {
		if got, ok := parseDirectories(out); ok {
			t.Errorf("%q: %q", out, got)
		}
	}
}

func TestHosts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if hosts, err := Hosts(); len(hosts) != 0 || err != nil {
		t.Error(hosts, err)
	}
	for name, text := range map[string]string{
		"config": `# mine
Host vm-dev # comment
	HostName 10.0.0.5
	User ubuntu
Host staging prod
	hostname app.example.com
	HostName ignored.example.com
Host * !blocked vm-* ?one -oProxyCommand=x good
	HostName good.example.com
Include "conf d/*" loop missing
Host "my host" 'other one' plain
Match host good
	HostName matched.example.com
Host good
	HostName second.example.com
Host bare
`,
		"conf d/b": "Host b\n",
		"conf d/a": "Host a\r\n\tHostName a.example.com\r\nInclude nested\r\n",
		"nested":   "Host nested\n",
		"loop":     "Include config\nHost looped\n",
	} {
		path := filepath.Join(home, ".ssh", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Hosts()
	want := []Host{{"vm-dev", "10.0.0.5"}, {"staging", "app.example.com"}, {"prod", "app.example.com"}, {"good", "good.example.com"},
		{"a", "a.example.com"}, {"nested", ""}, {"b", ""}, {"looped", ""}, {"my host", ""}, {"other one", ""}, {"plain", ""}, {"bare", ""}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%q %v", got, err)
	}
}

// reaches has the real client take the command line and get to target's port.
func reaches(t *testing.T, m *Manager, target string) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	said := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		hello := make([]byte, 8)
		_, _ = io.ReadFull(c, hello)
		said <- string(hello)
	}()
	port := l.Addr().(*net.TCPAddr).Port
	if r := m.Test(t.Context(), Connection{SSHTarget: target, User: "nobody", Port: &port}); r.Reachable {
		t.Errorf("%+v", r)
	} else {
		select {
		case hello := <-said:
			if hello != "SSH-2.0-" {
				t.Errorf("%q", hello)
			}
		default:
			t.Errorf("ssh did not get there: %+v", r)
		}
	}
}
