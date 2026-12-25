// Command macos-e2e drives the packaged macOS app, with the server inside it, on
// a throwaway home through the Accessibility API. It holds only what a real
// window shows; internal/e2e covers the pages headlessly. Run it with
// scripts/macos-e2e.sh.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	appPath = flag.String("app", "", "the packaged .app")
	drive   = flag.String("axdrive", "", "the built scripts/axdrive.swift")
	sysev   = flag.String("sysevents", "", "the built scripts/macos-sysevents.m")
	work    = flag.String("work", "", "directory the throwaway homes are made in")
	shots   = flag.String("shots", "", "directory the numbered screenshots go to")
	only    = flag.String("run", "", "regular expression of the scenarios to run")
	skip    = flag.String("skip", "^$", "regular expression of the scenarios to leave out")
)

const (
	// The bundle of scripts/macos-e2e/mygo.json, apart from every other build.
	process = "aghub-go-e2e"
)

type failure string

// open is a known defect outside this module: reported, not counted as failed.
type open string

// takeover ends the whole run: somebody else is using the Mac.
type takeover string

type scenario struct {
	name string
	// firstRun leaves the welcome dialog up for the scenario.
	firstRun bool
	// system loads scripts/macos-sysevents.m into the app (T.tell).
	system bool
	run    func(t *T)
}

// T is one scenario on its own home and its own copy of the app.
type T struct {
	name, dir, home string
	pid             int
	notes           []string
	system          bool
}

func (t *T) failf(format string, args ...any) { panic(failure(fmt.Sprintf(format, args...))) }
func (t *T) notef(format string, args ...any) {
	note := fmt.Sprintf(format, args...)
	fmt.Println("    " + note)
	t.notes = append(t.notes, note)
}

func output(env []string, dir string, name string, args ...string) (string, error) {
	ctx := exec.Command(name, args...)
	ctx.Dir = dir
	if env != nil {
		ctx.Env = env
	}
	b, err := ctx.CombinedOutput()
	return strings.TrimRight(string(b), "\n"), err
}

func (t *T) ax(command string, args ...string) (string, error) {
	return output(nil, "", *drive, append([]string{command, strconv.Itoa(t.pid)}, args...)...)
}

func (t *T) mustAX(command string, args ...string) string {
	out, err := t.ax(command, args...)
	if err != nil {
		t.failf("axdrive %s %q: %s\n%s", command, args, out, t.dump())
	}
	return out
}

// dump is the window's accessibility tree without the positions.
func (t *T) dump() string {
	out, _ := t.ax("dump")
	return positions.ReplaceAllString(out, "")
}

var positions = regexp.MustCompile(`(?m) @-?\d+,-?\d+,\d+x\d+$`)

func eventually(within time.Duration, ok func() bool) bool {
	for end := time.Now().Add(within); ; {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (t *T) until(what string, ok func() bool) {
	if !eventually(15*time.Second, ok) {
		// Covered, MyGo draws nothing: say whether the run lost the front.
		if t.pid != 0 && alive(t.pid) {
			t.front()
		}
		t.failf("never: %s\n%s", what, t.dump())
	}
}

// wait waits until the window's tree holds every string.
func (t *T) wait(want ...string) {
	t.until("shows "+strings.Join(want, " and "), func() bool {
		d := t.dump()
		return !slices.ContainsFunc(want, func(s string) bool { return !strings.Contains(d, s) })
	})
}

func (t *T) gone(unwanted string) {
	t.until("no longer shows "+unwanted, func() bool { return !strings.Contains(t.dump(), unwanted) })
}

// act retries while the element is not there yet, then lets the window settle.
func (t *T) act(command string, args ...string) {
	var out string
	var err error
	t.front()
	if !eventually(10*time.Second, func() bool { out, err = t.ax(command, args...); return err == nil }) {
		t.failf("%s %q: %s\n%s", command, args, out, t.dump())
	}
	time.Sleep(400 * time.Millisecond)
}

func (t *T) press(role, name string, nth ...int) {
	args := []string{role, name}
	if len(nth) > 0 {
		args = append(args, strconv.Itoa(nth[0]))
	}
	t.act("press", args...)
}

func (t *T) set(role, name, value string) { t.act("set", role, name, value) }

// key sends a chord to the app, which must be in front for it.
func (t *T) key(chord string) {
	t.front()
	t.mustAX("key", chord)
	time.Sleep(300 * time.Millisecond)
}

func (t *T) typeText(text string) {
	t.front()
	t.mustAX("type", text)
	time.Sleep(500 * time.Millisecond)
}

// front never takes the focus back: an app that lost it means the user is at
// the Mac, and nothing more is typed, clicked or pressed.
func (t *T) front() {
	out, err := output(nil, "", *drive, "front")
	if err != nil || out != strconv.Itoa(t.pid) {
		panic(takeover(fmt.Sprintf("pid %s is frontmost, not the app under test (%d)", out, t.pid)))
	}
}

// raise brings the app forward once, right after this run opened or reopened it.
func (t *T) raise() { t.mustAX("activate") }

func (t *T) path(rel string) string { return filepath.Join(t.home, rel) }

func (t *T) read(rel string) string {
	b, _ := os.ReadFile(t.path(rel))
	return string(b)
}

func (t *T) exists(rel string) bool { _, err := os.Lstat(t.path(rel)); return err == nil }

func (t *T) onDisk(rel string) {
	t.until("on disk: "+rel, func() bool { return t.exists(rel) })
}

func (t *T) offDisk(rel string) {
	t.until("gone from disk: "+rel, func() bool { return !t.exists(rel) })
}

func (t *T) holds(rel, want string) {
	t.until(rel+" holds "+want, func() bool { return strings.Contains(t.read(rel), want) })
}

// env is what the app is opened with. PATH is launchd's, as for an app opened
// from Finder.
func (t *T) env() []string {
	return []string{
		"HOME=" + t.home, "CFFIXED_USER_HOME=" + t.home, "SHELL=/bin/zsh", "ZDOTDIR=" + t.home,
		"XDG_STATE_HOME=" + t.home + "/state", "XDG_CONFIG_HOME=" + t.home + "/config",
		"XDG_DATA_HOME=" + t.home + "/data", "XDG_CACHE_HOME=" + t.home + "/cache",
		"AGHUB_DATA_DIR=" + t.home + "/aghub", "TMPDIR=" + t.dir + "/tmp",
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=en_US.UTF-8",
	}
}

var shotNumber int

// shot saves the app's window alone, numbered in the order of the run.
func (t *T) shot(name string) {
	if *shots == "" {
		return
	}
	time.Sleep(400 * time.Millisecond) // a dialog may still be opening
	out, err := t.ax("window")
	if err != nil || out == "" {
		t.failf("no window to shoot: %s", out)
	}
	shotNumber++
	file := filepath.Join(*shots, fmt.Sprintf("%02d-%s.png", shotNumber, name))
	if out, err := output(nil, "", "screencapture", "-x", "-o", "-l", strings.Fields(out)[0], file); err != nil {
		t.failf("screencapture: %s", out)
	}
}

func pids() []int {
	out, _ := output(nil, "", "pgrep", "-x", process)
	var ids []int
	for _, f := range strings.Fields(out) {
		if id, err := strconv.Atoi(f); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// openApp is what Finder or a browser does: LaunchServices, with the throwaway
// home's environment and nothing of the caller's.
func (t *T) openApp(open []string, app []string) {
	args := []string{}
	for _, e := range t.env() {
		args = append(args, "--env", e)
	}
	if t.system {
		args = append(args, "--env", "DYLD_INSERT_LIBRARIES="+*sysev)
	}
	log := filepath.Join(t.dir, "app.log")
	args = append(args, "--stderr", log, "--stdout", log)
	args = append(args, open...)
	if app != nil {
		args = append(append(args, "--args"), app...)
	}
	if out, err := output([]string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME")}, "", "/usr/bin/open", args...); err != nil {
		t.failf("open: %s", out)
	}
}

func appArgs() []string { return []string{"-no-keyring", "-lang", "en"} }

// launch starts the app as LaunchServices does and waits for its window.
func (t *T) launch() time.Duration {
	if len(pids()) != 0 {
		t.failf("an %s is already running: this run owns only the one it starts", process)
	}
	start := time.Now()
	t.openApp([]string{"-n", *appPath}, appArgs())
	shown := eventually(15*time.Second, func() bool {
		ids := pids()
		if len(ids) != 1 {
			return false
		}
		t.pid = ids[0]
		out, err := t.ax("window")
		return err == nil && out != ""
	})
	took := time.Since(start)
	if !shown {
		t.failf("no window within 15s")
	}
	t.ownHome()
	t.raise()
	t.until("the window has content", func() bool { return strings.Count(t.dump(), "\n") > 8 })
	return took
}

// ownHome fails unless the running app has the throwaway home and no file of
// the developer's open.
func (t *T) ownHome() {
	out, _ := output(nil, "", "ps", "eww", "-p", strconv.Itoa(t.pid), "-o", "command=")
	if !slices.Contains(strings.Fields(out), "HOME="+t.home) {
		t.kill()
		t.failf("the app does not have the throwaway home: stopped before it wrote")
	}
	real, _ := os.UserHomeDir()
	files, _ := output(nil, "", "lsof", "-p", strconv.Itoa(t.pid), "-Fn")
	for _, line := range strings.Split(files, "\n") {
		if strings.HasPrefix(line, "n"+real+"/") {
			t.kill()
			t.failf("the app has a file of the real home open: %s", strings.TrimPrefix(line, "n"+real))
		}
	}
}

func alive(pid int) bool { return exec.Command("kill", "-0", strconv.Itoa(pid)).Run() == nil }

func (t *T) signal(sig string) {
	if t.pid != 0 {
		_ = exec.Command("kill", "-"+sig, strconv.Itoa(t.pid)).Run()
	}
}

func (t *T) exited() {
	if !eventually(10*time.Second, func() bool { return !alive(t.pid) }) {
		t.failf("the app is still running")
	}
	t.pid = 0
}

func (t *T) kill() {
	t.signal("TERM")
	if t.pid != 0 && !eventually(5*time.Second, func() bool { return !alive(t.pid) }) {
		t.signal("KILL")
	}
	t.pid = 0
}

// closeWelcome shuts the first run's dialog, which covers everything.
func (t *T) closeWelcome() {
	t.wait("Welcome to Aghub")
	t.press("Button", "Close")
	t.gone("Welcome to Aghub")
}

// page shows a page of the sidebar.
func (t *T) page(name string) { t.press("Button", name) }

// start seeds a fresh home. Nothing outside its directory is written.
func start(name string) (*T, error) {
	dir := filepath.Join(*work, name)
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "tmp"), 0o755); err != nil {
		return nil, err
	}
	// The app's own HOME and lsof answer with real paths.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	t := &T{name: name, dir: dir, home: filepath.Join(dir, "home")}
	return t, seed(t)
}

// skill is the SKILL.md of a sample skill.
func skill(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n\n# " + name + "\n\nBody of " + name + ".\n"
}

func seed(t *T) error {
	plugin := t.path(".claude/plugins/cache/market/sample/1.0.0")
	files := map[string]string{
		// The canary: a name no real home has, so seeing it proves whose home is read.
		t.path(".claude/skills/ms2-canary/SKILL.md"):        skill("ms2-canary", "Only the throwaway home of this run has this."),
		t.path(".claude/skills/my-notes/SKILL.md"):          skill("my-notes", "A local skill with no recorded source."),
		t.path(".claude/skills/release-checklist/SKILL.md"): skill("release-checklist", "Steps to run before tagging a release."),
		t.path(".claude.json"):                              `{"mcpServers":{"stdio-server":{"type":"stdio","command":"npx","args":["-y","example-mcp"]}}}`,
		t.path(".claude/agents/reviewer.md"):                "---\nname: reviewer\ndescription: Reviews a change.\n---\n\nYou review changes.\n",
		// Only the login shell knows where claude is.
		t.path(".zprofile"):                                  "export PATH=" + t.dir + "/bin:$PATH\n",
		plugin + "/.claude-plugin/plugin.json":               `{"name":"sample","version":"1.0.0","description":"from the fake claude"}`,
		filepath.Join(t.dir, "import/folder-skill/SKILL.md"): skill("folder-skill", "Waiting in a folder to be imported."),
		filepath.Join(t.dir, "bin/claude"): `#!/bin/sh
case "$*" in
--version) echo '2.0.0 (fake)' ;;
'plugin list --json') echo '[{"id":"sample@market","version":"1.0.0","scope":"user","enabled":true,"installPath":"` + plugin + `"}]' ;;
*'marketplace list'*) echo '[]' ;;
*) echo '{}' ;;
esac
`,
	}
	for path, text := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func runOne(sc scenario) (result, detail string) {
	t, err := start(sc.name)
	if err != nil {
		return "FAIL", err.Error()
	}
	defer func() {
		r := recover()
		if v, ok := r.(failure); ok {
			result, detail = "FAIL", string(v)
			if t.pid != 0 {
				func() { defer func() { _ = recover() }(); t.shot("FAIL-" + sc.name) }()
			}
		} else if v, ok := r.(open); ok {
			result, detail = "OPEN", string(v)+"; "+strings.Join(t.notes, "; ")
		} else if v, ok := r.(takeover); ok {
			result, detail = "STOP", string(v)
		} else if r != nil {
			t.kill()
			panic(r)
		}
		t.kill()
	}()
	t.system = sc.system
	t.launch()
	if t.system && !strings.Contains(t.read("../app.log"), "ms2: ready\n") {
		t.failf("scripts/macos-sysevents.m is not in the app")
	}
	if !sc.firstRun {
		t.closeWelcome()
	}
	// The proof that the server inside the app reads this home, before anything
	// is written.
	if !sc.firstRun {
		t.page("Skills")
		t.wait("ms2-canary")
	}
	sc.run(t)
	if strings.Contains(t.read("../app.log"), "panic:") {
		t.failf("the app logged a panic:\n%s", t.read("../app.log"))
	}
	return "ok", strings.Join(t.notes, "; ")
}

func main() {
	flag.Parse()
	if *appPath == "" || *drive == "" || *sysev == "" || *work == "" {
		fmt.Fprintln(os.Stderr, "run scripts/macos-e2e.sh")
		os.Exit(2)
	}
	if out, err := output(nil, "", *drive, "trusted"); err != nil {
		fmt.Fprintln(os.Stderr, out)
		os.Exit(4)
	}
	if *shots != "" {
		if err := os.MkdirAll(*shots, 0o755); err != nil {
			panic(err)
		}
	}
	match, leave := regexp.MustCompile(*only), regexp.MustCompile(*skip)
	source, _ := output(nil, "", *drive, "inputsource")
	failed := 0
	var table []string
	for _, sc := range scenarios {
		if !match.MatchString(sc.name) || leave.MatchString(sc.name) {
			continue
		}
		fmt.Println("== " + sc.name)
		began := time.Now()
		result, detail := runOne(sc)
		fmt.Printf("%-4s %s (%.0fs) %s\n", result, sc.name, time.Since(began).Seconds(), detail)
		if result == "FAIL" {
			failed++
		}
		first, _, _ := strings.Cut(detail, "\n")
		table = append(table, fmt.Sprintf("%-4s %-24s %s", result, sc.name, first))
		if result == "STOP" {
			failed++
			break
		}
	}
	if now, _ := output(nil, "", *drive, "inputsource"); now != source {
		_, _ = output(nil, "", *drive, "inputsource", source)
		fmt.Println("input source restored to " + source)
	}
	fmt.Println("\n" + strings.Join(table, "\n"))
	if failed > 0 {
		os.Exit(1)
	}
}
