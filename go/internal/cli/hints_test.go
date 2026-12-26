package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/settings"
)

var commandLine = regexp.MustCompile("`([^`]+)`")

// parse runs every command line of a hint through the parser.
func parse(t *testing.T, hint string) {
	t.Helper()
	lines := commandLine.FindAllStringSubmatch(hint, -1)
	if len(lines) == 0 || strings.ContainsAny(hint, "{}\n") {
		t.Errorf("no command, more than a line or an unfilled word: %q", hint)
	}
	for _, line := range lines {
		words := strings.Fields(line[1])
		a := &app{stdout: io.Discard, stderr: io.Discard}
		root := a.newRoot()
		args, _, err := a.precheck(root, words[1:])
		if words[0] != "aghub-cli" || err != nil {
			t.Errorf("%q: %v", line[1], err)
			continue
		}
		cmd, rest, err := root.Find(args)
		if err != nil || cmd.HasSubCommands() {
			t.Errorf("%q does not name a command: %v", line[1], err)
			continue
		}
		if err := cmd.ParseFlags(rest); err != nil {
			t.Errorf("%q: %v", line[1], err)
			continue
		}
		if err := cmd.ValidateArgs(cmd.Flags().Args()); err != nil {
			t.Errorf("%q: %v", line[1], err)
		}
		if _, err := a.preflight(cmd); err != nil && err.Error() != noProjectRoot {
			t.Errorf("%q: %v", line[1], err)
		}
	}
}

func TestEveryHintIsARealCommand(t *testing.T) {
	isolate(t)
	for kind := range hintLines {
		for _, resource := range []string{"skills", "mcps", "sub-agents"} {
			for _, scope := range []string{"-g", "-p"} {
				line := hintLine(kind, "scope", scope, "count", "2", "name", "pdf", "from", "claude", "to", "codex", "resource", resource)
				parse(t, line)
			}
		}
	}
	for _, bad := range []string{"a;b", "$(x)", "a b", "-x", "\x1b[2J", ""} {
		if line := hintLine("oneAgent", "scope", "-g", "from", "claude", "name", bad, "to", "codex"); line != "" {
			t.Errorf("%q can be pasted: %s", bad, line)
		}
	}
}

// onTerminal has every run of the test look like one at a terminal.
func onTerminal(t *testing.T) {
	t.Helper()
	was := isTerminal
	isTerminal = func(w io.Writer) bool { return w != io.Discard }
	t.Cleanup(func() { isTerminal = was })
	t.Setenv("CI", "")
	t.Setenv("AGHUB_NO_HINTS", "")
}

// hinted runs a command with and without hints: all but the one line is alike.
func hinted(t *testing.T, code int, args ...string) string {
	t.Helper()
	got, stdout, stderr := runCLI(args...)
	if got != code {
		t.Fatalf("%q: exit %d, want %d: %s%s", args, got, code, stdout, stderr)
	}
	head, hint, found := strings.Cut(stderr, "hint: ")
	if strings.Contains(head, "hint: ") || strings.Count(hint, "\n") > 1 {
		t.Errorf("%q: more than a line: %s", args, stderr)
	}
	if found {
		parse(t, hint[:len(hint)-1])
	}
	return hint
}

func TestHintsAfterCommands(t *testing.T) {
	home, _ := transferEnv(t)
	onTerminal(t)
	expect := func(want string, args ...string) {
		t.Helper()
		if got := hinted(t, 0, args...); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%q hints %q, want %q", args, got, want)
		}
	}
	expect("", "-g", "get", "skills")
	master := masterOf(t, home, "pdf")
	symlink(t, master, filepath.Join(home, ".claude", "skills", "pdf"))
	// Claude is the only agent of the machine: there is nobody to give it to.
	expect("", "-g", "get", "skills")
	mkdir(t, filepath.Join(home, ".codex"))
	expect("transfer skill --from-agent claude --name pdf --to codex", "-g", "get", "skills")
	expect("", "-g", "-a", "codex", "get", "skills")

	command := commandLine.FindStringSubmatch(hinted(t, 0, "-g", "get", "skills"))[1]
	expect("", strings.Fields(command)[1:]...)
	expect("", "-g", "get", "skills")

	expect("", "-g", "delete", "skills", "pdf")
	expect("have 'pdf'. List them: `aghub-cli --all -a all get skills`", "-g", "delete", "skills", "pdf", "--yes")
	expect("", "-g", "delete", "skills", "pdf", "--all-agents", "--yes")

	system := filepath.Join(home, ".codex", "skills", ".system", "imagegen")
	mkdir(t, system)
	put(t, filepath.Join(system, "SKILL.md"), "---\nname: imagegen\ndescription: d\n---\n")
	if _, stdout, _ := runCLI("-g", "-a", "codex", "get", "skills"); !strings.Contains(stdout, "imagegen") {
		t.Fatalf("the skill Codex ships is not listed: %s", stdout)
	}
	expect("", "-g", "-a", "codex", "get", "skills")
}

func TestHintsForABrokenLink(t *testing.T) {
	home, _ := transferEnv(t)
	onTerminal(t)
	writeGlobalLock(t, "https://example.invalid/o/r.git")
	master := masterOf(t, home, "alpha")
	// A link through another link, which repair points straight again.
	symlink(t, master, filepath.Join(home, "elsewhere"))
	symlink(t, filepath.Join(home, "elsewhere"), filepath.Join(home, ".claude", "skills", "alpha"))
	for _, args := range [][]string{{"-g", "get", "skills"}, {"-g", "doctor"}} {
		if got := hinted(t, 0, args...); !strings.Contains(got, "`aghub-cli -g repair`") {
			t.Errorf("%q hints %q", args, got)
		}
	}
	if code, stdout, stderr := runCLI("-g", "repair", "--yes"); code != 0 || !strings.Contains(stdout, "relinked") {
		t.Fatalf("exit %d: %s%s", code, stdout, stderr)
	}
	if got := hinted(t, 0, "-g", "doctor"); got != "" {
		t.Errorf("repaired, and still hints %q", got)
	}
}

func TestHintsAreSilent(t *testing.T) {
	home, _ := transferEnv(t)
	symlink(t, masterOf(t, home, "pdf"), filepath.Join(home, ".claude", "skills", "pdf"))
	mkdir(t, filepath.Join(home, ".codex"))
	run := func() string {
		_, _, stderr := runCLI("-g", "get", "skills")
		return stderr
	}
	if got := run(); got != "" {
		t.Errorf("no terminal: %q", got)
	}
	onTerminal(t)
	if run() == "" {
		t.Fatal("no hint to switch off")
	}
	if _, _, stderr := runCLI("-g", "get", "skills", "--json"); stderr != "" {
		t.Errorf("--json: %q", stderr)
	}
	for _, name := range []string{"CI", "AGHUB_NO_HINTS"} {
		t.Setenv(name, "1")
		if got := run(); got != "" {
			t.Errorf("%s: %q", name, got)
		}
		t.Setenv(name, "")
	}

	put(t, filepath.Join(os.Getenv("AGHUB_DATA_DIR"), "agents.json"), `{"hints": false}`)
	if got := run(); got != "" {
		t.Errorf("switched off: %q", got)
	}
	// The switch is no choice of agents, and outlives one.
	if disabled, configured, err := settings.ReadDisabled(); len(disabled) > 0 || configured || err != nil {
		t.Errorf("%v %v %v", disabled, configured, err)
	}
	if err := settings.SetManaged([]model.AgentType{model.Claude}, true); err != nil || !settings.HintsOff() {
		t.Errorf("%v, off %v", err, settings.HintsOff())
	}
	if _, configured, _ := settings.ReadDisabled(); !configured {
		t.Error("a choice was made")
	}
}

func TestHintsForUpdatesAndABlockedNetwork(t *testing.T) {
	views := []checkView{{Name: "a", Scope: "global", Status: "upToDate"}, {Name: "b", Scope: "project", Status: "updateAvailable"}}
	if got := updatesHint(views); !strings.Contains(got, "`aghub-cli -p apply-update skills --outdated`") {
		t.Errorf("%q", got)
	}
	if got := updatesHint(views[:1]); got != "" {
		t.Errorf("%q", got)
	}

	isolate(t)
	onTerminal(t)
	t.Setenv("GIT_ALLOW_PROTOCOL", "https")
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(name, "http://127.0.0.1:1") // nobody listens there
	}
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"-g", "source", "diff", "https://github.com/o/r"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d", code)
	}
	_, hint, _ := strings.Cut(stderr.String(), "\nhint: ")
	if !strings.Contains(hint, "doctor --network") || !strings.Contains(stderr.String(), "aghub-cli -g source sync https://github.com/o/r --archive <file.zip>\n") {
		t.Errorf("%s", stderr.String())
	}
	parse(t, strings.TrimSpace(hint))
}

func TestOnlyATerminalIsOne(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) || isTerminal(&bytes.Buffer{}) {
		t.Error("a file passes for a terminal")
	}
}
