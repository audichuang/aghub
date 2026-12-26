// Package e2e_test drives the whole app over the API server inside it, and
// holds what its pages did against the files on disk and the Go CLI.
package e2e_test

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	projectpage "github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/page/settings"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go/server"
	"github.com/audichuang/aghub/go/server/servertest"
)

var (
	cli, home string // the Go CLI, and the temporary home
	tr        = i18n.Load("zh-Hant")
	explore   = flag.Bool("explore", false, "log every screen")
)

// The test binary under this name stands for VS Code.
const editedMark = "edited in the editor"

func actAsEditor() {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != "code" || len(os.Args) != 2 {
		return
	}
	at := os.Args[1]
	if info, err := os.Stat(at); err == nil && info.IsDir() {
		at = filepath.Join(at, "SKILL.md")
	}
	f, err := os.OpenFile(at, os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = f.WriteString("\n" + editedMark + "\n")
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestMain(m *testing.M) {
	actAsEditor()
	actAsClaude()
	// The test binary under this name is the Go CLI.
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "aghub-cli" {
		servertest.RunCLI()
	}
	flag.Parse()
	settings.Default = noLoginItems{settings.Default}
	servertest.Main(m, machine)
}

// machine fills the temporary home: nothing of the system's git configuration
// or the installed claude reaches a test.
func machine(temp string) {
	check := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	var err error
	home, err = filepath.EvalSymlinks(temp)
	check(err)
	self, err := os.Executable()
	check(err)
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	bin := filepath.Join(home, "bin")
	cli = filepath.Join(bin, "aghub-cli"+exe)
	for _, dir := range []string{bin, filepath.Join(home, ".claude"), filepath.Join(home, ".codex")} {
		check(os.MkdirAll(dir, 0o755))
	}
	check(linkOrCopy(self, filepath.Join(bin, "code"+exe)))
	check(linkOrCopy(self, cli))
	// The system's folders only, with no claude: the agents are found by their
	// directories alone, and the plugins page has to say the CLI is missing.
	search := []string{bin, "/usr/bin", "/bin"}
	if runtime.GOOS == "windows" {
		search = []string{bin, filepath.Join(os.Getenv("SystemRoot"), "System32")}
		// git runs a file:// remote's upload-pack through sh, which may sit
		// in another folder of Git for Windows.
		for _, name := range []string{"git", "sh"} {
			path, err := exec.LookPath(name)
			check(err)
			search = append(search, filepath.Dir(path))
		}
	}
	for name, value := range map[string]string{
		"HOME": home, "USERPROFILE": home,
		"APPDATA": filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME": filepath.Join(home, ".local", "state"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"AGHUB_DATA_DIR":      filepath.Join(home, "aghub-data"),
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": filepath.Join(home, "gitconfig"),
		"PATH": strings.Join(search, string(os.PathListSeparator)),
	} {
		check(os.Setenv(name, value))
	}
}

// noLoginItems is the settings' host without the start-at-login switch: reading
// it on Windows asks the running app, and no app runs under a Tester, so the
// page would wait for good.
type noLoginItems struct{ settings.Host }

func (noLoginItems) Autostart() (bool, bool) { return false, false }

func linkOrCopy(from, to string) error {
	if os.Link(from, to) == nil {
		return nil
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o755)
}

// window is the app on its embedded server.
type window struct {
	t *testing.T
	m *app.Model
	*ui.Tester
	prefs *store.Store
}

// memoryKeyring stands for the system's, which a test must not reach.
type memoryKeyring struct {
	mu    sync.Mutex
	items map[string]string
}

func (k *memoryKeyring) Get(service, user string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if v, ok := k.items[service+"\x00"+user]; ok {
		return v, nil
	}
	return "", server.ErrNoCredential
}

func (k *memoryKeyring) Set(service, user, secret string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.items[service+"\x00"+user] = secret
	return nil
}

func (k *memoryKeyring) Delete(service, user string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.items, service+"\x00"+user)
	return nil
}

func (k *memoryKeyring) Close() {}

func open(t *testing.T) *window {
	t.Helper()
	ring := &memoryKeyring{items: map[string]string{}}
	return openWith(t, func() (server.Keyring, error) { return ring, nil })
}

func openWith(t *testing.T, keyring func() (server.Keyring, error), remotes ...logic.Connection) *window {
	t.Helper()
	s, base, err := platform.StartServer(server.Options{Keyring: keyring})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	prefs := store.Open(filepath.Join(t.TempDir(), "store.json"))
	if err := prefs.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := prefs.SaveOnboardingProgress(logic.OnboardingProgress{HasSeenWelcome: true}); err != nil {
		t.Fatal(err)
	}
	for _, c := range remotes {
		if _, err := prefs.AddConnection(c); err != nil {
			t.Fatal(err)
		}
	}
	m := app.New(api.New(base), tr, "", prefs)
	tt := ui.NewTester(m.View, 1200, 800)
	t.Cleanup(tt.Close)
	w := &window{t, m, tt, prefs}
	w.settle()
	return w
}

func (w *window) settle() {
	w.t.Helper()
	if err := w.m.Settle(w.Tester, nil); err != nil {
		w.t.Fatal(err, w.Texts())
	}
}

// go shows a page anew, and lets the toasts of what went before leave.
func (w *window) go_(path string) {
	w.t.Helper()
	w.m.Navigate("/settings")
	w.Advance(time.Minute)
	w.settle()
	w.m.Navigate(path)
	w.settle()
	w.dump(path)
}

func (w *window) dump(what string) {
	if !*explore {
		return
	}
	var b strings.Builder
	for _, a := range w.AccessAll() {
		if a.Name != "" {
			fmt.Fprintf(&b, "%v %q %v,%v%s; ", a.Role, a.Name, int(a.Bounds.X), int(a.Bounds.Y), map[bool]string{true: " off"}[a.Disabled])
		}
	}
	w.t.Logf("== %s\n%q\n%s", what, w.Texts(), b.String())
}

// find is the last element of that name a role takes: a dialog draws over
// what has the same name.
func (w *window) find(name string, roles ...ui.AccessRole) (ui.AccessInfo, bool) {
	all := w.AccessAll()
	for i := len(all) - 1; i >= 0; i-- {
		if a := all[i]; a.Name == name && !a.Disabled && (len(roles) == 0 || slices.Contains(roles, a.Role)) {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

// wait is the element of that name once it can be used: what brings it, as a
// scan or a write, may still be running.
func (w *window) wait(name string, roles ...ui.AccessRole) (a ui.AccessInfo) {
	w.t.Helper()
	w.until(fmt.Sprintf("%q", name), func() (ok bool) {
		a, ok = w.find(name, roles...)
		return ok
	})
	return a
}

func (w *window) click(name string, roles ...ui.AccessRole) {
	w.t.Helper()
	a := w.wait(name, roles...)
	w.ClickAt(a.Bounds.Center())
	w.settle()
	w.dump("after " + name)
}

// has_ reports that something of that name can be pressed.
func (w *window) has_(name string) bool {
	_, ok := w.find(name, ui.RoleButton)
	return ok
}

// The role of a tag of an agent selector.
const roleTag = ui.AccessRole(27)

func (w *window) button(name string) { w.t.Helper(); w.click(name, ui.RoleButton) }

// pick selects exactly names in the agent selector shown.
func (w *window) pick(names ...string) {
	w.t.Helper()
	for _, name := range names {
		w.wait(name, roleTag)
	}
	for _, a := range w.AccessAll() {
		if a.Role == roleTag && a.Selected != slices.Contains(names, a.Name) {
			w.ClickAt(a.Bounds.Center())
			w.settle()
		}
	}
}

// fill replaces what the text field named label holds.
func (w *window) fill(label, text string) {
	w.t.Helper()
	w.ClickAt(w.wait(label, ui.RoleTextField).Bounds.Center())
	pagetest.SelectAll(w.Tester)
	w.Key(0, ui.KeyBackspace)
	w.Type(text)
	w.settle()
}

// sees waits until each of want shows.
func (w *window) sees(want ...string) {
	w.t.Helper()
	for _, s := range want {
		w.until("to see "+s, func() bool { return strings.Contains(strings.Join(w.Texts(), "\n"), s) })
	}
}

func (w *window) until(what string, done func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); {
		if time.Now().After(deadline) {
			w.dump(what)
			w.t.Fatalf("waited for %s: %q", what, w.Texts())
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
}

// ── what is on disk, and what the CLI says ──────────────────────────────────

func at(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func (w *window) read(path string) string {
	w.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

// aghub runs the Go CLI in dir and returns its JSON.
func (w *window) aghub(dir string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command(cli, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%w: %s", err, exit.Stderr)
		}
		w.t.Fatalf("aghub-cli %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// listed are the names "get <kind>" gives an agent.
func (w *window) listed(kind, agent string, scope ...string) []string {
	w.t.Helper()
	dir, flags := home, []string{"-g"}
	if len(scope) > 0 {
		dir, flags = scope[0], []string{"-p"}
	}
	out := w.aghub(dir, append(flags, "-a", agent, "get", kind, "--json")...)
	var rows []struct{ Name string }
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		w.t.Fatal(err, out)
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.Name)
	}
	slices.Sort(names)
	return names
}

func (w *window) has(kind, agent, name string, want bool, scope ...string) {
	w.t.Helper()
	if got := w.listed(kind, agent, scope...); slices.Contains(got, name) != want {
		w.t.Errorf("aghub-cli get %s -a %s = %q; has %s: want %v", kind, agent, got, name, want)
	}
}

func TestSkills(t *testing.T) {
	w := open(t)
	if err := w.prefs.SaveIntegrationPreferences(logic.IntegrationPreferences{CodeEditor: "vs_code"}); err != nil {
		t.Fatal(err)
	}
	w.go_("/skills")
	create := func(content string) {
		w.click(tr.T("addSkill"))
		w.click(tr.T("createCustomSkill"))
		w.fill(tr.T("skillName"), "release-notes")
		w.fill(tr.T("description"), "Writes the release notes.")
		w.fill(tr.T("content"), content)
		w.pick("Claude Code")
		w.button(tr.T("create"))
	}
	create("# Release notes")
	master := at(".aghub", "release-notes", "SKILL.md")
	w.until("the skill in the store", func() bool { return exists(master) })
	if got := w.read(master); !strings.Contains(got, "# Release notes") {
		t.Errorf("created %q", got)
	}
	granted := func(agent string, want bool) {
		t.Helper()
		if got := exists(at("."+agent, "skills", "release-notes", "SKILL.md")); got != want {
			t.Errorf("%s reads the skill: %v, want %v", agent, got, want)
		}
		w.has("skills", agent, "release-notes", want)
	}
	granted("claude", true)
	granted("codex", false)
	w.sees("release-notes", "Writes the release notes.")

	// The name is taken by other content: the form keeps what was typed.
	create("# Something else")
	w.sees("already exists")
	for label, want := range map[string]string{
		tr.T("skillName"): "release-notes", tr.T("description"): "Writes the release notes.", tr.T("content"): "# Something else",
	} {
		if field, ok := w.find(label, ui.RoleTextField); !ok || field.Value != want {
			t.Errorf("after the refusal %s holds %q, want %q", label, field.Value, want)
		}
	}
	if got := w.read(master); strings.Contains(got, "Something else") {
		t.Errorf("the refused create wrote %q", got)
	}
	w.button(tr.T("cancel"))

	// Edit: in the editor, which is what the app offers.
	w.click(tr.T("editInEditor"))
	w.until("the editor to write", func() bool { return strings.Contains(w.read(master), editedMark) })

	// Grant, then revoke.
	manage := func(agent string) {
		w.button(tr.T("manageAgents"))
		w.click(agent, ui.RoleCheckBox)
		w.button(tr.T("applyChanges"))
	}
	manage("OpenAI Codex")
	w.until("codex to read it", func() bool { return exists(at(".codex", "skills", "release-notes")) })
	granted("codex", true)
	w.go_("/skills?skill=release-notes")
	manage("OpenAI Codex")
	if w.has_(tr.T("applyChanges")) {
		w.button(tr.T("applyChanges")) // the confirmation of a removal
	}
	w.until("codex to lose it", func() bool { return !exists(at(".codex", "skills", "release-notes")) })
	granted("codex", false)
	granted("claude", true)

	w.go_("/skills?skill=release-notes")
	w.button(tr.T("deleteSkill"))
	w.button(tr.T("deleteAll"))
	w.until("the skill to go", func() bool { return !exists(master) })
	granted("claude", false)
	w.go_("/skills")
	w.sees(tr.T("skillsEmptyStateHint"))
}

// gitSource is a repository at https://fixture.invalid/o/r, which git's
// url.insteadOf reads from a folder.
type gitSource struct {
	t    *testing.T
	repo string
}

const sourceURL = "https://fixture.invalid/o/r"

func newGitSource(t *testing.T) gitSource {
	t.Helper()
	root := t.TempDir()
	g := gitSource{t, filepath.Join(root, "o", "r")}
	url := filepath.ToSlash(root)
	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}
	config := fmt.Sprintf("[url \"file://%s/\"]\n\tinsteadOf = https://fixture.invalid/\n", url)
	if err := os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(g.repo, 0o755); err != nil {
		t.Fatal(err)
	}
	g.git("init", "-q", "-b", "main")
	return g
}

func (g gitSource) git(args ...string) {
	g.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = g.repo
	if out, err := cmd.CombinedOutput(); err != nil {
		g.t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// publish commits one skill of the repository.
func (g gitSource) publish(name, body string) {
	g.t.Helper()
	path := filepath.Join(g.repo, "skills", name, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		g.t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: From the source.\n---\n\n" + body + "\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		g.t.Fatal(err)
	}
	g.git("add", "-A")
	g.git("commit", "-q", "-m", body)
}

func TestImportFromGitAndUpdate(t *testing.T) {
	source := newGitSource(t)
	source.publish("from-git", "first version")
	// The pages say only that a repository could not be reached; git says why.
	if out, err := exec.Command("git", "ls-remote", sourceURL).CombinedOutput(); err != nil {
		t.Fatalf("git ls-remote: %v\n%s", err, out)
	}
	w := open(t)
	w.go_("/skills")
	w.click(tr.T("addSkill"))
	w.click(tr.T("importFromGitRepository"))
	w.fill(tr.T("githubRepoUrl"), sourceURL)
	w.button(tr.T("scanRepo"))
	w.pick("Claude Code", "OpenAI Codex")
	w.button(tr.T("installSelected"))
	master := at(".aghub", "from-git", "SKILL.md")
	w.until("the skill installed", func() bool {
		return exists(at(".claude", "skills", "from-git", "SKILL.md")) && exists(at(".codex", "skills", "from-git", "SKILL.md"))
	})
	w.button(tr.T("done"))
	for _, agent := range []string{"claude", "codex"} {
		w.has("skills", agent, "from-git", true)
	}
	statuses := func() map[string]string {
		var out []struct{ Name, Status string }
		text := w.aghub(home, "-g", "check", "skills", "--online", "--json")
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatal(err, text)
		}
		m := map[string]string{}
		for _, r := range out {
			m[r.Name] = r.Status
		}
		return m
	}
	if got := statuses()["from-git"]; got != "upToDate" {
		t.Errorf("after the install the CLI says %q", got)
	}

	// The source moves; the page sees it and applies it.
	source.publish("from-git", "second version")
	w.go_("/skills?skill=from-git")
	w.click(tr.T("refreshSkills"))
	w.sees(tr.T("apply"))
	if got := statuses()["from-git"]; got != "updateAvailable" {
		t.Errorf("after the source moved the CLI says %q", got)
	}
	w.Advance(time.Minute) // past the toast of the check
	w.button(tr.T("apply"))
	w.until("the new version", func() bool {
		// The update swaps the folder, so the file is gone for a moment.
		b, _ := os.ReadFile(master)
		return strings.Contains(string(b), "second version")
	})
	if got := statuses()["from-git"]; got != "upToDate" {
		t.Errorf("after the update the CLI says %q", got)
	}
	w.sees(tr.T("skillSyncedSuccessfully"))
}

func TestMcpServers(t *testing.T) {
	w := open(t)
	w.go_("/mcp")
	w.click(tr.T("addMcpServer"))
	w.fill(tr.T("name"), "docs")
	w.fill(tr.T("command"), "docs-server")
	w.pick("Claude Code", "OpenAI Codex")
	w.button(tr.T("create"))
	claude, codex := at(".claude.json"), at(".codex", "config.toml")
	w.until("the server written", func() bool {
		return exists(claude) && strings.Contains(w.read(claude), "docs-server") &&
			exists(codex) && strings.Contains(w.read(codex), "docs-server")
	})
	for _, agent := range []string{"claude", "codex"} {
		w.has("mcps", agent, "docs", true)
	}

	w.go_("/mcp")
	w.click("docs")
	w.click(tr.T("editTooltip"))
	w.fill(tr.T("command"), "docs-server-2")
	w.button(tr.T("save"))
	w.until("both agents rewritten", func() bool {
		return strings.Contains(w.read(claude), "docs-server-2") && strings.Contains(w.read(codex), "docs-server-2")
	})
	for _, agent := range []string{"claude", "codex"} {
		if got := w.aghub(home, "-g", "-a", agent, "get", "mcps", "--json"); !strings.Contains(got, "docs-server-2") {
			t.Errorf("aghub-cli get mcps -a %s = %s", agent, got)
		}
	}

	w.go_("/mcp")
	w.click("docs")
	w.click(tr.T("deleteTooltip"))
	w.button(tr.T("deleteTooltip")) // the dialog's, drawn over the icon
	w.until("both agents cleared", func() bool {
		return !strings.Contains(w.read(claude), "docs-server") && !strings.Contains(w.read(codex), "docs-server")
	})
	for _, agent := range []string{"claude", "codex"} {
		w.has("mcps", agent, "docs", false)
	}
}

func TestSubAgents(t *testing.T) {
	w := open(t)
	w.go_("/sub-agents")
	w.click(tr.T("createSubAgent"))
	w.pick("Claude Code", "OpenAI Codex")
	w.fill(tr.T("name"), "reviewer")
	w.fill(tr.T("description"), "Reviews changes.")
	w.fill("指令", "Review the diff.")
	w.button(tr.T("createSubAgent"))
	claude, codex := at(".claude", "agents", "reviewer.md"), at(".codex", "agents", "reviewer.toml")
	w.until("the sub-agent written", func() bool { return exists(claude) && exists(codex) })
	for _, agent := range []string{"claude", "codex"} {
		w.has("sub-agents", agent, "reviewer", true)
	}

	w.go_("/sub-agents")
	w.click("reviewer")
	w.click(tr.T("editSubAgent"))
	w.fill("指令", "Review the whole branch.")
	w.button(tr.T("save"))
	w.until("both agents rewritten", func() bool {
		return strings.Contains(w.read(claude), "whole branch") && strings.Contains(w.read(codex), "whole branch")
	})
	for _, agent := range []string{"claude", "codex"} {
		if got := w.aghub(home, "-g", "-a", agent, "get", "sub-agents", "--json"); !strings.Contains(got, "whole branch") {
			t.Errorf("aghub-cli get sub-agents -a %s = %s", agent, got)
		}
	}

	w.go_("/sub-agents")
	w.click("reviewer")
	w.click(tr.T("deleteSubAgent"))
	w.button(tr.T("deleteSubAgent"))
	w.until("both files gone", func() bool { return !exists(claude) && !exists(codex) })
	for _, agent := range []string{"claude", "codex"} {
		w.has("sub-agents", agent, "reviewer", false)
	}
}

func TestDisableAgent(t *testing.T) {
	w := open(t)
	w.go_("/settings?tab=agents")
	toggle := tr.T("toggleAgent", "name", "OpenAI Codex")
	stored := at("aghub-data", "agents.json")
	// The file lists the agents that are on.
	disabled := func() bool { return exists(stored) && !strings.Contains(w.read(stored), `"codex"`) }
	w.click(toggle)
	w.until("codex switched off", disabled)
	// The pages stop offering it, and the CLI's fan-out leaves it alone.
	w.go_("/skills")
	w.click(tr.T("addSkill"))
	w.click(tr.T("createCustomSkill"))
	if _, ok := w.find("OpenAI Codex", roleTag); ok {
		t.Error("a disabled agent is still offered")
	}
	w.sees("Claude Code")
	w.button(tr.T("cancel"))
	w.go_("/settings?tab=agents")
	w.click(toggle)
	w.until("codex switched on", func() bool { return !disabled() })
}

func TestProject(t *testing.T) {
	project := filepath.Join(t.TempDir(), "demo-app")
	if out, err := exec.Command("git", "init", "-q", project).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	w := open(t)
	w.go_("/skills")
	pick := projectpage.PickFolder
	t.Cleanup(func() { projectpage.PickFolder = pick })
	projectpage.PickFolder = func() (string, error) { return project, nil }
	w.click(tr.T("addProject"))
	w.click(tr.T("selectProjectFolder"))
	w.button(tr.T("create"))
	w.click("demo-app")
	w.click(tr.T("add"))
	w.click(tr.T("createCustomSkill"))
	w.fill(tr.T("skillName"), "project-notes")
	w.fill(tr.T("description"), "Notes of this project.")
	w.fill(tr.T("content"), "# Project")
	w.pick("Claude Code")
	w.button(tr.T("create"))
	master := filepath.Join(project, ".aghub", "project-notes", "SKILL.md")
	granted := filepath.Join(project, ".claude", "skills", "project-notes", "SKILL.md")
	w.until("the project's skill", func() bool { return exists(master) && exists(granted) })
	if exists(at(".aghub", "project-notes")) {
		t.Error("the project's skill went to the global store")
	}
	w.has("skills", "claude", "project-notes", true, project)
	w.sees("project-notes")

	w.click("project-notes")
	w.button(tr.T("deleteSkill"))
	w.button(tr.T("deleteAll"))
	w.until("the project's skill gone", func() bool { return !exists(master) && !exists(granted) })
	w.has("skills", "claude", "project-notes", false, project)
}

func TestMissingToolsAreSaid(t *testing.T) {
	w := openWith(t, server.NoKeyring)
	w.go_("/cc-plugins")
	if !exists("/opt/homebrew/bin/claude") && !exists("/usr/local/bin/claude") {
		w.sees("claude CLI not found")
	}
	w.go_("/inference-providers")
	w.click(tr.T("createInferenceProvider"))
	w.fill("Display Name", "Probe")
	w.fill("Provider ID", "probe")
	w.fill("API Base URL", "https://api.example.invalid/v1")
	w.fill("API Key", "not-a-real-key")
	w.fill("模型名稱", "probe-model")
	w.button(tr.T("create"))
	w.sees("Credential storage is temporarily unavailable")
	w.go_("/settings?tab=integrations")
	w.sees("Credential storage is temporarily unavailable")
}
