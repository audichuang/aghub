package parity

// The HTTP half of parity: the same requests go to the released Rust aghub-api
// and to the Go server, each over its own copy of a seeded home, and the status,
// the headers, the body and the whole file tree must agree after every one.

import (
	"bufio"
	"context"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/server"
)

// asAPI makes the test binary behave as aghub-api, stamped with its value (see
// asCLI for why not a subprocess build).
const asAPI = "AGHUB_PARITY_AS_API"

func init() {
	// The fake claude a server runs inherits the variable.
	if version := os.Getenv(asAPI); version != "" && !strings.HasPrefix(filepath.Base(os.Args[0]), "claude") {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		fakeNetworkHooks()
		code := server.Main(ctx, os.Args[1:], os.Stdout, os.Stderr, version)
		stop()
		os.Exit(code)
	}
}

// apiOracle is the released server and its version, or skips (fails in CI).
func apiOracle(t *testing.T) (bin, version string) {
	t.Helper()
	bin = os.Getenv("AGHUB_API_ORACLE")
	if bin == "" {
		unavailable(t, "AGHUB_API_ORACLE is not set")
	}
	out, err := exec.Command(bin, "--version").Output()
	if err != nil {
		t.Fatal("AGHUB_API_ORACLE does not run: ", err)
	}
	return bin, strings.TrimPrefix(strings.TrimSpace(string(out)), "aghub-api ")
}

// apiSandbox is newSandbox plus what keeps a server away from this machine.
func apiSandbox(t *testing.T, base, name string) *sandbox {
	t.Helper()
	s := newSandbox(t, base, name)
	s.mkdir(s.Project + "/.git")
	s.mkdir(s.Project + "/.claude")
	s.Dir = s.Project
	// The Go build also takes the mutation lock for agents.json and for the
	// provider and plugin settings, so its files are there on both sides.
	s.write(filepath.Join(s.Vars["XDG_STATE_HOME"], "skills", ".aghub-mutation.lock"), "")
	s.write(filepath.Join(s.Home, ".agents", ".aghub-mutation.lock"), "")
	// No route may reach a real keychain, and no search the network.
	s.Vars["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=/nonexistent/aghub-parity-bus"
	s.Vars["HTTPS_PROXY"] = "http://127.0.0.1:1"
	return s
}

// startAPI runs a server in s and returns its base URL. It is killed when the
// test ends.
func startAPI(t *testing.T, s *sandbox, bin, version string) (string, *exec.Cmd) {
	t.Helper()
	s.oracle = version == ""
	cmd := exec.Command(bin, "--port", "0")
	cmd.Dir = s.Dir
	for _, key := range slices.Sorted(maps.Keys(s.Vars)) {
		cmd.Env = append(cmd.Env, key+"="+s.Vars[key])
	}
	if version != "" {
		cmd.Env = append(cmd.Env, asAPI+"="+version)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	port := make(chan string, 1)
	go func() {
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			if p, ok := strings.CutPrefix(lines.Text(), "AGHUB_API_PORT="); ok {
				port <- p
			}
		}
		close(port)
	}()
	select {
	case p, ok := <-port:
		if ok {
			return "http://127.0.0.1:" + p, cmd
		}
	case <-time.After(30 * time.Second):
	}
	cmd.Process.Kill()
	cmd.Wait()
	t.Fatalf("%s printed no port: %s", bin, stderr.String())
	return "", nil
}

type apiCall struct {
	// request is "METHOD /path"; a path not starting "//" is under /api/v1.
	// {HOME} and {PROJ} are the sandbox's directories, here and in body.
	request string
	body    string
	header  []string // "Name: value"; a body is sent as JSON unless one says else
	// asIs sends the whole path as the request target, unprefixed and unescaped.
	asIs bool
}

type apiCase struct {
	name     string
	seed     func(*sandbox)
	calls    []apiCall
	unixOnly bool
	// linuxOnly: only there is a keychain certainly out of reach.
	linuxOnly bool
}

func get(path string, header ...string) apiCall {
	return apiCall{request: "GET " + path, header: header}
}

func send(request, body string, header ...string) apiCall {
	return apiCall{request: request, body: body, header: header}
}

var comparedHeaders = []string{
	"Content-Type", "Content-Length", "Vary", "Location",
	"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials",
	"Access-Control-Allow-Headers", "Access-Control-Allow-Methods", "Access-Control-Max-Age",
	"X-Frame-Options", "X-Content-Type-Options", "Permissions-Policy",
}

var httpOnce = &http.Client{
	Timeout:       60 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type apiAnswer struct {
	status int
	header string
	body   string
}

func ask(t *testing.T, s *sandbox, base string, c apiCall) apiAnswer {
	t.Helper()
	// Forward slashes work everywhere and need no escaping in JSON.
	places := strings.NewReplacer("{HOME}", strings.ReplaceAll(s.Home, `\`, "/"),
		"{PROJ}", strings.ReplaceAll(s.Project, `\`, "/"))
	method, path, _ := strings.Cut(places.Replace(c.request), " ")
	if !c.asIs && !strings.HasPrefix(path, "//") {
		path = "/api/v1" + path
	}
	var body io.Reader
	if c.body != "" {
		body = strings.NewReader(places.Replace(c.body))
	}
	target := base + path
	if c.asIs {
		target = base
	}
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	if c.asIs {
		req.URL.Opaque = path
	}
	if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, line := range c.header {
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch {
		case name == "Host":
			req.Host = value
		case value == "-":
			req.Header.Del(name)
		default:
			req.Header.Set(name, value)
		}
	}
	res, err := httpOnce.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", c.request, err)
	}
	defer res.Body.Close()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("%s: %v", c.request, err)
	}
	var headers []string
	for _, name := range comparedHeaders {
		values := res.Header.Values(name)
		if len(values) == 0 {
			continue
		}
		value := strings.Join(values, " | ")
		if name == "Content-Length" && value == strconv.Itoa(len(text)) {
			value = strconv.Itoa(len(s.forPeople(string(text))))
		}
		if strings.HasPrefix(name, "Access-Control-Allow-") {
			// Rust joins hash sets.
			list := strings.Split(value, ", ")
			slices.Sort(list)
			value = strings.Join(list, ", ")
		}
		// The length of a body with sandbox paths differs only by them.
		// Nor one with a parse error, whose excerpt the Go build leaves out.
		if name == "Content-Length" && (strings.Contains(s.printed(string(text)), "<ROOT>") ||
			strings.Contains(string(text), "parse error") || strings.Contains(string(text), "invalid ") ||
			strings.Contains(string(text), "unknown transport")) {
			continue
		}
		headers = append(headers, name+": "+value)
	}
	return apiAnswer{res.StatusCode, strings.Join(headers, "\n"), uuidText.ReplaceAllString(waitStatus.ReplaceAllString(s.printed(string(text)), "$1)"), "<UUID>")}
}

var uuidText = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`)

// waitStatus drops what only some Rust toolchains add to a printed exit status.
var waitStatus = regexp.MustCompile(`(unix_wait_status\(\d+), "[^"]*"\)`)

func runAPICase(t *testing.T, c apiCase) {
	t.Helper()
	oracle, version := apiOracle(t)
	base := tempBase(t)
	type side struct {
		s   *sandbox
		url string
	}
	start := func(name, bin, as string) side {
		s := apiSandbox(t, base, name)
		if c.seed != nil {
			c.seed(s)
		}
		if runtime.GOOS != "windows" && !strings.HasPrefix(s.Vars["HOME"], base) {
			t.Fatal("HOME is not temporary: ", s.Vars["HOME"])
		}
		url, _ := startAPI(t, s, bin, as)
		return side{s, url}
	}
	// The Windows oracle shares one real profile, so there each side runs the
	// whole case before the other is seeded.
	type step struct {
		answer apiAnswer
		tree   trees
	}
	run := func(name, bin, as string) []step {
		x := start(name, bin, as)
		var out []step
		files := func() string { return timestamp.ReplaceAllString(x.s.writeTree(), "<TIME>") }
		before := files()
		for _, call := range c.calls {
			answer := ask(t, x.s, x.url, call)
			after := files()
			out = append(out, step{answer, trees{before, after}})
			before = after
		}
		x.s.wipe()
		return out
	}
	want := run("o", oracle, "")
	got := run("g", goBin, version)
	for i, call := range c.calls {
		w, g := want[i].answer, got[i].answer
		w.body = redacted(w.body)
		if g != w {
			t.Errorf("call %d %s %s %v:\n--- oracle %d\n%s\n%s\n--- go %d\n%s\n%s", i, call.request, clip(call.body), call.header,
				w.status, w.header, clip(w.body), g.status, g.header, clip(g.body))
		}
		if diff := treeDiff(call.request, want[i].tree, got[i].tree); diff != "" {
			t.Fatalf("call %d %s: files differ\n%s", i, call.request, diff)
		}
	}
	if os.Getenv("PDUMP") != "" {
		for i, call := range c.calls {
			t.Logf("DUMP %d %s -> %d %s", i, call.request, want[i].answer.status, clip(want[i].answer.body))
		}
	}
}

func clip(s string) string {
	if len(s) > 600 {
		return s[:600] + "... (" + strconv.Itoa(len(s)) + " bytes)"
	}
	return s
}

func TestAPI(t *testing.T) {
	for _, c := range apiCases() {
		t.Run(c.name, func(t *testing.T) {
			if c.unixOnly && runtime.GOOS == "windows" {
				t.Skip("unix only")
			}
			if c.linuxOnly && runtime.GOOS != "linux" {
				t.Skip("linux only")
			}
			runAPICase(t, c)
		})
	}
}

// The flags and the lines other programs read.
func TestAPIFlags(t *testing.T) {
	oracle, version := apiOracle(t)
	s := apiSandbox(t, tempBase(t), "f")
	run := func(bin, as string, args []string) result {
		cmd := exec.Command(bin, args...)
		cmd.Dir = s.Dir
		for _, key := range slices.Sorted(maps.Keys(s.Vars)) {
			cmd.Env = append(cmd.Env, key+"="+s.Vars[key])
		}
		if as != "" {
			cmd.Env = append(cmd.Env, asAPI+"="+as)
		}
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		cmd.Run()
		return result{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}
	}
	for _, args := range []string{
		"--version", "-V", "--capabilities", "--version --capabilities", "--capabilities -V",
		"--port 0 --version", "--port=1 -V", "--port +80 -V", "--port 65535 -V",
		"--port", "--port=", "--port abc", "--port -1", "--port 65536", "--port ++1", "--port +",
		"--bogus", "-p", "--help", "serve", "--version --bogus", "--bogus --version",
		"--port --version",
	} {
		w, g := run(oracle, "", strings.Fields(args)), run(goBin, version, strings.Fields(args))
		if g != w {
			t.Errorf("%q: oracle %+v, go %+v", args, w, g)
		}
	}
	s.wipe()
}

// A stop signal ends the server cleanly, and a taken port is reported.
func TestAPIShutdownAndBind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	oracle, version := apiOracle(t)
	s := apiSandbox(t, tempBase(t), "s")
	var codes []int
	for _, side := range [][2]string{{oracle, ""}, {goBin, version}} {
		url, cmd := startAPI(t, s, side[0], side[1])
		// Rocket prints the port before it listens for signals.
		ask(t, s, url, get("/agents/disabled"))
		time.Sleep(300 * time.Millisecond)
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
		codes = append(codes, cmd.ProcessState.ExitCode())

		url, _ = startAPI(t, s, side[0], side[1])
		second := exec.Command(side[0], "--port", url[strings.LastIndex(url, ":")+1:])
		second.Dir = s.Dir
		for _, key := range slices.Sorted(maps.Keys(s.Vars)) {
			second.Env = append(second.Env, key+"="+s.Vars[key])
		}
		if side[1] != "" {
			second.Env = append(second.Env, asAPI+"="+side[1])
		}
		var stderr strings.Builder
		second.Stderr = &stderr
		second.Run()
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		last := lines[len(lines)-1]
		if second.ProcessState.ExitCode() != 1 || !strings.HasPrefix(last, "server error: binding failed:") {
			t.Errorf("%s on a taken port: exit %d, %q", side[0], second.ProcessState.ExitCode(), last)
		}
		t.Log(last)
	}
	if codes[0] != codes[1] {
		t.Errorf("exit on SIGTERM: oracle %d, go %d", codes[0], codes[1])
	}
}
