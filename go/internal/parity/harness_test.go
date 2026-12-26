// Package parity runs the Go build and the released Rust binary (the oracle)
// on identical fixtures and compares what they print.
package parity

import (
	"bytes"
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/cli"
	"github.com/audichuang/aghub/go/internal/testhome"
)

var (
	oracleBin = os.Getenv("AGHUB_ORACLE")
	goBin     string // this test binary, see TestMain
)

// asCLI makes the test binary behave as aghub-cli, stamped with its value.
// Running the CLI this way, not through a `go build` subprocess, puts its
// sources into go test's cache key; a subprocess build would leave a stale
// "ok (cached)" after a change.
const asCLI = "AGHUB_PARITY_AS_CLI"

func TestMain(m *testing.M) {
	if version := os.Getenv(asCLI); version != "" {
		cli.Version, cli.Program = version, filepath.Base(os.Args[0])
		fakeNetworkHooks()
		os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
	}
	if file := os.Getenv(filePeople); file != "" {
		os.Exit(rewriteForPeople(file, os.Args[1:]))
	}
	if oracleBin != "" {
		out, err := exec.Command(oracleBin, "--version").Output()
		if err != nil {
			panic("AGHUB_ORACLE does not run: " + err.Error())
		}
		oracleVersion = strings.TrimPrefix(strings.TrimSpace(string(out)), "aghub-cli ")
		if goBin, err = os.Executable(); err != nil {
			panic(err)
		}
	}
	check := testhome.Guard()
	os.Exit(check(m.Run())) // without an oracle every test skips, or fails under CI
}

var oracleVersion string

// unavailable skips locally but fails CI, which must never pass vacuously.
func unavailable(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatal(why)
	}
	t.Skip(why)
}

// sandbox is one isolated world for one binary run.
type sandbox struct {
	t       *testing.T
	Root    string // temp tree, replaced by <ROOT> in output
	Home    string
	Project string            // empty directory; add a marker to make it one
	Dir     string            // cwd of the run
	Vars    map[string]string // the complete child environment
	oracle  bool              // the last run was the oracle's
	Program string            // argv[0] of both binaries, "" = the oracle's path
	// flagged: what --from installs has warning signs (vendored code), so the Go
	// build is given --accept-findings, which Rust does not have.
	flagged bool
	wipe    func() // empties the real profile (Windows only)
}

// newSandbox creates <base>/<name>. Sandboxes compared with each other need
// names of equal length, or table widths differ.
//
// On Windows the oracle asks the Known Folder API and ignores HOME, so the real
// profile is the home; that is only allowed on a disposable runner.
func newSandbox(t *testing.T, base, name string) *sandbox {
	t.Helper()
	// Read again inside a test: only then does go test key its cache on it.
	if os.Getenv("AGHUB_ORACLE") == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	root := filepath.Join(base, name)
	s := &sandbox{t: t, Root: root, Home: filepath.Join(root, "home"), Project: filepath.Join(root, "proj"), wipe: func() {}}
	if runtime.GOOS == "windows" {
		s.Home, s.wipe = realProfile(t)
	}
	if runtime.GOOS == "windows" && os.Getenv(junctionVar) != "" {
		s.mkdir(s.Project + "-real")
		s.junction(s.Project+"-real", s.Project)
	}
	for _, dir := range []string{s.Home, s.Project, filepath.Join(root, "bin")} {
		s.mkdir(dir)
	}
	s.Dir = s.Home
	s.Vars = map[string]string{
		"HOME":              s.Home,
		"USERPROFILE":       s.Home,
		"APPDATA":           filepath.Join(s.Home, "AppData", "Roaming"),
		"LOCALAPPDATA":      filepath.Join(s.Home, "AppData", "Local"),
		"XDG_STATE_HOME":    filepath.Join(root, "state"),
		"XDG_DATA_HOME":     filepath.Join(root, "data"),
		"AGHUB_DATA_DIR":    filepath.Join(root, "app"),
		"PATH":              filepath.Join(root, "bin") + string(os.PathListSeparator) + "/usr/bin:/bin",
		"GIT_CONFIG_GLOBAL": os.DevNull,
	}
	if runtime.GOOS == "windows" {
		s.Vars["PATH"] = filepath.Join(os.Getenv("SystemRoot"), "System32")
		for _, key := range []string{"SystemRoot", "TEMP", "TMP"} {
			s.Vars[key] = os.Getenv(key)
		}
	} else {
		// Keep any real `claude` (network, writes under HOME) out of the run.
		s.write(filepath.Join(root, "bin", "claude"), "#!/bin/sh\necho '[]'\n")
		if err := os.Chmod(filepath.Join(root, "bin", "claude"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// go-windows-strict.yml moves the sandboxes: baseVar is a long, subst or UNC path
// to put them under, realVar where that path really leads, and with junctionVar
// the project root is a junction.
const (
	baseVar     = "AGHUB_PARITY_BASE"
	realVar     = "AGHUB_PARITY_BASE_REAL"
	junctionVar = "AGHUB_PARITY_PROJECT_JUNCTION"
)

func tempBase(t *testing.T) string {
	t.Helper()
	// Not t.TempDir: it puts the test name in the path, and cmd.exe's mklink
	// splits its arguments on the commas in it.
	parent := ""
	if runtime.GOOS == "windows" {
		// %TEMP% is inside the profile, where the project root search of a
		// sandbox would climb into the real home.
		parent = cmp.Or(os.Getenv(baseVar), os.Getenv("RUNNER_TEMP"))
	}
	dir, err := os.MkdirTemp(parent, "parity")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if os.Getenv(baseVar) != "" {
		return dir // resolving it would undo the scenario
	}
	// The binaries see the physical cwd, so fixtures must use it too.
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return base
}

// profileBefore is the top level of the real Windows profile before the first
// run, nil where no run uses it.
var profileBefore map[string]bool

// leftovers lists what runs have put into the real profile: agent state, and
// every new top-level entry (project files written at home, fixtures). It is
// empty where the home is inside the sandbox.
func leftovers() []string {
	if profileBefore == nil {
		return nil
	}
	home := os.Getenv("USERPROFILE")
	var out []string
	entries, _ := os.ReadDir(home)
	for _, e := range entries {
		if !profileBefore[e.Name()] {
			out = append(out, filepath.Join(home, e.Name()))
		}
	}
	for _, path := range testhome.AgentState(home) {
		if _, err := os.Lstat(path); err == nil {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// realProfile returns the Windows profile after checking that no agent state is
// in it, plus a func that removes what a run left there.
func realProfile(t *testing.T) (string, func()) {
	t.Helper()
	if os.Getenv("AGHUB_PARITY_REAL_HOME") != "1" {
		unavailable(t, "on Windows parity needs AGHUB_PARITY_REAL_HOME=1 (disposable runner only)")
	}
	for _, key := range agents.PathOverrideVars {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	home := os.Getenv("USERPROFILE")
	for _, path := range testhome.AgentState(home) {
		if _, err := os.Lstat(path); err == nil {
			t.Fatalf("refusing to use the real profile: %s already exists", path)
		}
	}
	if profileBefore == nil {
		entries, err := os.ReadDir(home)
		if err != nil {
			t.Fatal(err)
		}
		profileBefore = map[string]bool{}
		for _, e := range entries {
			profileBefore[e.Name()] = true
		}
	}
	wipe := func() {
		for _, path := range leftovers() {
			if os.RemoveAll(path) != nil { // what testhome.Restrict denied
				testhome.Unrestrict(path)
				os.RemoveAll(path)
			}
		}
	}
	t.Cleanup(wipe)
	return home, wipe
}

func (s *sandbox) mkdir(path string) {
	s.t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sandbox) write(path, content string) {
	s.t.Helper()
	s.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *sandbox) symlink(target, link string) {
	s.t.Helper()
	s.mkdir(filepath.Dir(link))
	err := os.Symlink(target, link)
	if err == nil {
		return
	}
	// A user without the privilege has junctions where others have directory
	// links, as aghub itself makes them; a file link cannot exist for them.
	if runtime.GOOS == "windows" {
		absolute := filepath.FromSlash(target)
		if !filepath.IsAbs(absolute) {
			absolute = filepath.Join(filepath.Dir(link), absolute)
		}
		info, statErr := os.Stat(absolute)
		if statErr == nil && info.IsDir() || errors.Is(statErr, fs.ErrNotExist) && filepath.Ext(absolute) == "" {
			s.junction(absolute, filepath.FromSlash(link))
			return
		}
	}
	s.t.Skip("symlinks unavailable: ", err)
}

// junction is `mklink /J`, which needs no privilege.
func (s *sandbox) junction(target, link string) {
	s.t.Helper()
	s.mkdir(filepath.Dir(link))
	// A junction needs local paths. Under a share they are made where the share
	// lives, which is what the server resolves.
	if share, local := os.Getenv(baseVar), os.Getenv(realVar); local != "" && strings.HasPrefix(share, `\\`) {
		link, target = strings.Replace(link, share, local, 1), strings.Replace(target, share, local, 1)
	}
	if len(link) >= 248 {
		link = `\\?\` + link // cmd refuses a long path without it
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		s.t.Fatalf("mklink: %v: %s", err, out)
	}
}

type result struct {
	code           int
	stdout, stderr string
}

func (s *sandbox) command(bin string, args ...string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.Dir = s.Dir
	for _, key := range slices.Sorted(maps.Keys(s.Vars)) {
		cmd.Env = append(cmd.Env, key+"="+s.Vars[key])
	}
	cmd.Args[0] = cmp.Or(s.Program, oracleBin) // usage lines print its file name
	if bin == goBin {
		cmd.Env = append(cmd.Env, asCLI+"="+oracleVersion)
	}
	return cmd
}

func (s *sandbox) exec(bin string, args ...string) result {
	s.t.Helper()
	s.oracle = bin == oracleBin
	if s.flagged && !s.oracle && !slices.Contains(args, oracleBin) && slices.Contains(args, "--from") {
		args = append(slices.Clone(args), "--accept-findings")
	}
	cmd := s.command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		s.t.Fatal(err)
	}
	return result{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}
}

// normalize replaces the sandbox root, plain and as JSON escapes it. A temp dir
// inside the home (Windows without RUNNER_TEMP) is also printed as ~/….
func (s *sandbox) normalize(out string) string {
	replace := func(path, with string) {
		out = strings.ReplaceAll(out, path, with)
		out = strings.ReplaceAll(out, strings.ReplaceAll(path, `\`, `\\`), with)
	}
	replace(s.Root, "<ROOT>")
	// git writes / on Windows. Its own marker, so that Go and the oracle
	// spelling the same root differently still fails.
	replace(filepath.ToSlash(s.Root), "<ROOT/>")
	if share, ok := strings.CutPrefix(s.Root, `\\`); ok {
		replace(`\\?\UNC\`+share, `\\?\UNC\<ROOT>`) // a canonical share path
	}
	// A tag of its own: printing the target where the oracle prints the path
	// the user typed must still differ.
	if base, resolved := os.Getenv(baseVar), os.Getenv(realVar); resolved != "" {
		if rest, ok := strings.CutPrefix(s.Root, base); ok {
			replace(resolved+rest, "<REAL>")
		}
	}
	if rel, ok := strings.CutPrefix(s.Root, s.Home+string(os.PathSeparator)); ok {
		replace("~"+string(os.PathSeparator)+rel, "~<ROOT>")
	}
	return out
}

var columns = regexp.MustCompile("(\\S) {2,}")

type parityCase struct {
	name     string
	args     []string
	fixture  func(*sandbox) // may be nil
	unixOnly bool           // needs to choose HOME, which the Windows oracle ignores
	added    []string       // exact text only this build prints on stdout, once each
	addedErr string         // the same for stderr
	widened  bool           // the added text makes the option column wider
}

// check runs the case against both binaries and compares exit code, stdout and
// stderr.
func check(t *testing.T, c parityCase) {
	t.Helper()
	if c.unixOnly && runtime.GOOS == "windows" {
		t.Skip("unix only")
	}
	base := tempBase(t)
	one := func(name, bin string) result {
		s := newSandbox(t, base, name)
		if c.fixture != nil {
			c.fixture(s)
		}
		r := s.exec(bin, c.args...)
		s.wipe() // the next run shares the profile
		r.stdout, r.stderr = s.printed(r.stdout), s.printed(r.stderr)
		return r
	}
	want := one("o", oracleBin)
	got := one("g", goBin)
	want.stdout, want.stderr = redacted(want.stdout), redacted(want.stderr)
	got.stdout, got.stderr = withoutGoOnly(t, want.stdout, got.stdout), withoutGoOnly(t, want.stderr, got.stderr)
	if c.widened {
		want.stdout, got.stdout = columns.ReplaceAllString(want.stdout, "$1  "), columns.ReplaceAllString(got.stdout, "$1  ")
	}
	for _, text := range c.added {
		if c.widened {
			text = columns.ReplaceAllString(text, "$1  ")
		}
		if n := strings.Count(got.stdout, text); n != 1 {
			t.Fatalf("%q: %d copies of the added text %q in\n%s", c.args, n, text, got.stdout)
		}
		got.stdout = strings.Replace(got.stdout, text, "", 1)
	}
	if c.addedErr != "" {
		if n := strings.Count(got.stderr, c.addedErr); n != 1 {
			t.Fatalf("%q: %d copies of the added text %q in\n%s", c.args, n, c.addedErr, got.stderr)
		}
		got.stderr = strings.Replace(got.stderr, c.addedErr, "", 1)
	}
	if got.code != want.code {
		t.Fatalf("%q: exit %d, oracle %d\ngo stderr: %s\noracle stderr: %s", c.args, got.code, want.code, got.stderr, want.stderr)
	}
	if got.stdout != want.stdout {
		t.Errorf("%q: stdout differs\n--- oracle\n%s\n--- go\n%s", c.args, want.stdout, got.stdout)
	}
	if got.stderr != want.stderr {
		t.Errorf("%q: stderr differs\n--- oracle\n%s--- go\n%s", c.args, want.stderr, got.stderr)
	}
}
