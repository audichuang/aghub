package cli

// Ports of the skill tests in crates/core/src/transfer.rs.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/manage"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
)

// transferEnv isolates every root and returns the home and a project root the
// process is inside.
func transferEnv(t *testing.T) (home, root string) {
	t.Helper()
	home, _ = isolate(t)
	for _, key := range agents.PathOverrideVars {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	// A removal asks the claude CLI for its plugins.
	t.Setenv("PATH", t.TempDir())
	root = filepath.Join(filepath.Dir(home), "project")
	mkdir(t, filepath.Join(root, ".zed"))
	t.Chdir(root)
	return home, root
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skillAt(t *testing.T, dir, name, description string) string {
	t.Helper()
	put(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: "+description+"\n---\n\n# "+name+"\n")
	return dir
}

func masterOf(t *testing.T, root, name string) string {
	t.Helper()
	return skillAt(t, filepath.Join(root, ".aghub", name), name, "Shared")
}

// symlink links at to the folder to. A Windows user without the privilege gets
// a junction, as aghub makes for them, and skips where that cannot stand in.
func symlink(t *testing.T, to, at string) {
	t.Helper()
	mkdir(t, filepath.Dir(at))
	err := os.Symlink(to, at)
	if err == nil {
		return
	}
	if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	if info, statErr := os.Stat(to); statErr != nil || !info.IsDir() || !filepath.IsAbs(to) {
		t.Skip(err)
	}
	mklink(t, "/J", to, at)
}

// slot is agent's own link folder in root.
func slot(agent model.AgentType, root string) string {
	return skillSlot(manage.Target{Agent: agent, Root: root})
}

// linked links the project Master name into each folder of root.
func linked(t *testing.T, root, name string, folders ...string) string {
	t.Helper()
	master := masterOf(t, root, name)
	for _, folder := range folders {
		symlink(t, master, filepath.Join(root, folder, name))
	}
	return master
}

// claudeAndShared is testing.rs master_with_claude_referrer.
func claudeAndShared(t *testing.T, root, name string) string {
	t.Helper()
	return linked(t, root, name, ".claude/skills", ".agents/skills")
}

// unlistable makes windsurf's project skills dir a symlink loop.
func unlistable(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, ".windsurf", "skills")
	if runtime.GOOS != "windows" {
		symlink(t, "skills", dir)
		return
	}
	// os.Symlink makes a file link to a missing target, which holds nothing.
	mkdir(t, filepath.Dir(dir))
	mklink(t, "/D", "skills", dir)
}

// isLink reads the link, which a junction answers too; os.Lstat does not call
// one a symlink.
func isLink(path string) bool {
	_, err := os.Readlink(path)
	return err == nil
}

func gone(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func read(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// holders is every agent whose whole config loads and lists name.
func holders(t *testing.T, root, name string) []model.AgentType {
	t.Helper()
	var out []model.AgentType
	for _, a := range skillRemover(&Context{Stderr: &bytes.Buffer{}}, root).LoadAll() {
		if slices.ContainsFunc(a.Skills, func(s model.Skill) bool { return s.Name == name }) {
			out = append(out, a.Agent)
		}
	}
	return out
}

type answer struct {
	code    int
	view    manage.BatchView
	errCode string
	message string
}

// String keeps a failure message readable: each row's error is a pointer.
func (a answer) String() string {
	view, _ := json.Marshal(a.view)
	return fmt.Sprintf("code %d %s %s %s", a.code, a.errCode, a.message, view)
}

func (a answer) row(agent model.AgentType) manage.OperationView {
	for _, r := range a.view.Results {
		if r.Agent == string(agent) {
			return r
		}
	}
	return manage.OperationView{}
}

func (a answer) allOK() bool {
	return a.code == 0 && a.view.FailedCount == 0 && len(a.view.Results) > 0
}

func rowError(r manage.OperationView) string {
	if r.Error == nil {
		return ""
	}
	return *r.Error
}

func operate(t *testing.T, args ...string) answer {
	t.Helper()
	code, stdout, stderr := runCLI(append(args, "-p", "--json")...)
	a := answer{code: code}
	var wire struct {
		manage.BatchView
		Error *struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &wire); err != nil {
		t.Fatalf("%v: exit %d: %v: %s%s", args, code, err, stdout, stderr)
	}
	a.view = wire.BatchView
	if wire.Error != nil {
		a.errCode, a.message = wire.Error.Code, wire.Error.Message
	}
	return a
}

// reconcile runs with --yes unless extra says otherwise.
func reconcile(t *testing.T, from model.AgentType, name string, add, remove []model.AgentType, extra ...string) answer {
	t.Helper()
	args := []string{"reconcile", "skill", "--from-agent", string(from), "--name", name}
	for _, a := range add {
		args = append(args, "--add", string(a))
	}
	for _, a := range remove {
		args = append(args, "--remove", string(a))
	}
	if extra == nil {
		extra = []string{"--yes"}
	}
	return operate(t, append(args, extra...)...)
}

func list(ids ...model.AgentType) []model.AgentType { return ids }

func turnOff(t *testing.T, off ...model.AgentType) {
	t.Helper()
	quoted := []string{}
	for _, a := range off {
		quoted = append(quoted, `"`+string(a)+`"`)
	}
	put(t, filepath.Join(os.Getenv("AGHUB_DATA_DIR"), "agents.json"), `{"disabled":[`+strings.Join(quoted, ",")+`]}`)
}

func TestReconcileSkillDeletesWhenRemoved(t *testing.T) {
	_, root := transferEnv(t)
	private := skillAt(t, filepath.Join(slot(model.Claude, root), "helper"), "helper", "Copies files")

	// Without --yes a removing reconcile only previews.
	if code, stdout, _ := runCLI("reconcile", "skill", "--from-agent", "claude", "--name", "helper", "--remove", "claude", "-p", "--json"); code != 0 || !strings.Contains(stdout, `"dry_run": true`) || gone(private) {
		t.Fatalf("preview: exit %d: %s", code, stdout)
	}
	// The core guard behind it, which the CLI never reaches.
	_, err := reconcileSkill(&Context{Stderr: &bytes.Buffer{}}, manage.Locator{Target: manage.Target{Agent: model.Claude, Root: root}, Name: "helper"},
		nil, list(model.Claude), false)
	if err == nil || !strings.Contains(err.Error(), "confirm") || gone(private) {
		t.Fatalf("unconfirmed: %v", err)
	}
	got := reconcile(t, model.Claude, "helper", nil, list(model.Claude))
	if !got.allOK() || len(got.view.Results) != 1 || got.view.Results[0].Action != manage.Delete || !gone(private) {
		t.Fatalf("%+v", got)
	}
}

func TestReconcileSkillAddsNeedNoConfirmation(t *testing.T) {
	_, root := transferEnv(t)
	skillAt(t, filepath.Join(slot(model.Claude, root), "helper"), "helper", "Shared across agents")
	got := reconcile(t, model.Claude, "helper", list(model.Cursor, model.Windsurf), nil, []string{}...)
	if !got.allOK() || got.view.SuccessCount != 2 || got.view.Results[0].Action != manage.Copy {
		t.Fatalf("%+v", got)
	}
	if gone(filepath.Join(root, ".aghub", "helper", "SKILL.md")) || !isLink(filepath.Join(root, ".windsurf", "skills", "helper")) {
		t.Fatal("no Master and Referrer")
	}
	for _, agent := range list(model.Cursor, model.Windsurf) {
		if !slices.Contains(holders(t, root, "helper"), agent) {
			t.Errorf("%s does not read it", agent)
		}
	}
}

func TestReconcileSkillRefusesAPluginOwnedRemoval(t *testing.T) {
	home, root := transferEnv(t)
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	owned := skillAt(t, filepath.Join(slot(model.Claude, root), "helper"), "helper", "Plugin")
	encoded, _ := json.Marshal(owned)
	entry := `{"id":"tool@market","version":"1.0.0","scope":"user","enabled":true,"installPath":` + string(encoded) + `}`
	fake := filepath.Join(os.Getenv("PATH"), "claude")
	put(t, fake, "#!/bin/sh\necho '["+entry+"]'\n")
	os.Chmod(fake, 0o755)
	put(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"tool@market":[{"scope":"user","installPath":`+string(encoded)+`,"version":"1.0.0"}]}}`)
	for _, extra := range [][]string{{"--yes"}, {"--dry-run"}} {
		got := reconcile(t, model.Claude, "helper", nil, list(model.Claude), extra...)
		if got.code != 1 || got.errCode != "MANAGED_RESOURCE" || gone(owned) {
			t.Errorf("%v: %+v", extra, got)
		}
	}
}

func TestReconcileSkillNeverHolderFailsItsOwnRow(t *testing.T) {
	for _, locked := range []bool{false, true} {
		_, root := transferEnv(t)
		private := skillAt(t, filepath.Join(slot(model.Claude, root), "never"), "never", "Private")
		if locked {
			put(t, filepath.Join(root, "skills-lock.json"),
				`{"version":1,"skills":{"never":{"source":"test","sourceType":"node_modules","computedHash":"abc123"}}}`)
		}
		got := reconcile(t, model.Claude, "never", nil, list(model.Windsurf))
		if got.code != 1 || len(got.view.Results) != 1 || !strings.Contains(rowError(got.view.Results[0]), "not found") || gone(private) {
			t.Errorf("locked=%v: %+v", locked, got)
		}
	}
}

func TestReconcileSkillFailedMasterDeleteCreditsNoSibling(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs mode bits to deny the delete")
	}
	_, root := transferEnv(t)
	master := linked(t, root, "mine", ".claude/skills", ".windsurf/skills")
	os.Chmod(master, 0o555)
	t.Cleanup(func() { os.Chmod(master, 0o755) })
	got := reconcile(t, model.Claude, "mine", nil, list(model.Claude, model.Windsurf))
	failed, sibling := got.row(model.Claude), got.row(model.Windsurf)
	if gone(filepath.Join(master, "SKILL.md")) || failed.Success || strings.Contains(rowError(failed), "not found") || sibling.Success {
		t.Fatalf("%+v", got)
	}
}

func TestReconcileSkillSharedReferrersBeforeFallbackReaders(t *testing.T) {
	removed := list(model.OpenCode, model.Cursor, model.Pi, model.Grok, model.Omp, model.Codex, model.Antigravity,
		model.Gemini, model.Cline, model.Copilot, model.Kimi, model.Amp, model.Warp, model.ZCode, model.Dsh)
	for _, othersOff := range []bool{false, true} {
		_, root := transferEnv(t)
		master := claudeAndShared(t, root, "book")
		for _, dir := range []string{".opencode", ".cursor", ".pi", ".grok", ".omp"} {
			symlink(t, master, filepath.Join(root, dir, "skills", "book"))
		}
		if othersOff {
			turnOff(t, slices.DeleteFunc(slices.Clone(model.AllAgents), func(a model.AgentType) bool {
				return a == model.OpenCode || a == model.Claude
			})...)
		}
		before := read(filepath.Join(master, "SKILL.md"))
		if got := reconcile(t, model.Claude, "book", nil, removed, "--dry-run"); got.code != 0 || !isLink(filepath.Join(root, ".agents", "skills", "book")) {
			t.Fatalf("preview: %+v", got)
		}
		got := reconcile(t, model.Claude, "book", nil, removed)
		var order []model.AgentType
		for _, r := range got.view.Results {
			order = append(order, model.AgentType(r.Agent))
		}
		if !got.allOK() || !slices.Equal(order, removed) {
			t.Fatalf("othersOff=%v: rows must follow the request and succeed: %+v", othersOff, got)
		}
		left := holders(t, root, "book")
		for _, agent := range removed {
			if slices.Contains(left, agent) {
				t.Errorf("othersOff=%v: %s still reads it", othersOff, agent)
			}
		}
		if read(filepath.Join(master, "SKILL.md")) != before || gone(filepath.Join(root, ".claude", "skills", "book", "SKILL.md")) {
			t.Error("claude lost the skill")
		}
	}
}

func TestReconcileSkillRefusesARemovalThatCannotTakeEffect(t *testing.T) {
	for _, tc := range []struct {
		name        string
		folders     []string
		from        model.AgentType
		add, remove []model.AgentType
		mentions    string
	}{
		{"native reader with an add", []string{".claude/skills", ".agents/skills"}, model.Cursor,
			list(model.Windsurf), list(model.Cursor), "adds the skill to another agent"},
		{"native reader alone", []string{".claude/skills", ".agents/skills"}, model.Claude,
			nil, list(model.Cursor), ""},
		{"the Master would undo it", []string{".agents/skills", ".opencode/skills"}, model.OpenCode,
			nil, list(model.OpenCode), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, root := transferEnv(t)
			master := linked(t, root, "mover", tc.folders...)
			put(t, filepath.Join(master, "sentinel.txt"), "keep-me")
			got := reconcile(t, tc.from, "mover", tc.add, tc.remove)
			if got.code != 1 || len(got.view.Results) != 0 || !strings.Contains(got.message, "nothing was written") ||
				!strings.Contains(got.message, tc.mentions) {
				t.Fatalf("%+v", got)
			}
			for _, folder := range tc.folders {
				if !isLink(filepath.Join(root, folder, "mover")) {
					t.Errorf("%s was unlinked", folder)
				}
			}
			if !gone(filepath.Join(root, ".windsurf", "skills", "mover")) || read(filepath.Join(master, "sentinel.txt")) != "keep-me" {
				t.Error("something was written")
			}
		})
	}
}

func TestReconcileSkillRefusalNamesOnlyEnabledReaders(t *testing.T) {
	_, root := transferEnv(t)
	linked(t, root, "mover", ".agents/skills", ".claude/skills", ".opencode/skills")
	turnOff(t, slices.DeleteFunc(slices.Clone(model.AllAgents), func(a model.AgentType) bool {
		return a == model.OpenCode || a == model.Claude
	})...)
	got := reconcile(t, model.OpenCode, "mover", nil, list(model.OpenCode))
	if got.code != 1 || !strings.Contains(got.message, "still read by 'claude'") || strings.Contains(got.message, "codex") {
		t.Fatalf("%+v", got)
	}
}

func TestReconcileSkillUnreadableConfigKeepsTheMaster(t *testing.T) {
	_, root := transferEnv(t)
	master := claudeAndShared(t, root, "mover")
	symlink(t, master, filepath.Join(root, ".github", "skills", "mover"))
	put(t, filepath.Join(root, ".mcp.json"), "{ not json")
	readable := holders(t, root, "mover")
	if len(readable) == 0 || slices.Contains(readable, model.Claude) {
		t.Fatalf("fixture: %v", readable)
	}
	got := reconcile(t, model.Cursor, "mover", nil, readable)
	if !got.allOK() || !gone(filepath.Join(root, ".agents", "skills", "mover")) {
		t.Fatalf("%+v", got)
	}
	if gone(filepath.Join(master, "SKILL.md")) || !isLink(filepath.Join(root, ".claude", "skills", "mover")) {
		t.Error("the invisible holder lost the skill")
	}
}

func TestReconcileSkillUnreadableAgentDoesNotBlockAnUnlink(t *testing.T) {
	_, root := transferEnv(t)
	master := claudeAndShared(t, root, "mover")
	referrer := filepath.Join(root, ".windsurf", "skills", "mover")
	symlink(t, master, referrer)
	put(t, filepath.Join(root, ".mcp.json"), "{ not json")
	got := reconcile(t, model.Windsurf, "mover", nil, list(model.Windsurf))
	if !got.allOK() || !gone(referrer) || gone(filepath.Join(master, "SKILL.md")) {
		t.Fatalf("%+v", got)
	}
}

func TestReconcileSkillBrokenConfigOnADeleteTargetKeepsTheCopy(t *testing.T) {
	_, root := transferEnv(t)
	linked(t, root, "mover", ".agents/skills")
	put(t, filepath.Join(root, ".cursor", "mcp.json"), "{ oops")
	got := reconcile(t, model.Codex, "mover", list(model.Windsurf), list(model.Cursor))
	if gone(filepath.Join(root, ".windsurf", "skills", "mover")) || got.row(model.Cursor).Success || len(got.view.Results) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestReconcileSkillMovesAPrivateCopy(t *testing.T) {
	_, root := transferEnv(t)
	private := skillAt(t, filepath.Join(root, ".claude", "skills", "solo"), "solo", "Private")
	got := reconcile(t, model.Claude, "solo", list(model.Windsurf), list(model.Claude))
	if !got.allOK() || len(got.view.Results) != 2 || !gone(private) {
		t.Fatalf("%+v", got)
	}
	if gone(filepath.Join(root, ".aghub", "solo", "SKILL.md")) || gone(filepath.Join(root, ".windsurf", "skills", "solo")) {
		t.Error("windsurf did not get it")
	}
}

func TestReconcileSkillRefusesARemovalTheCopyWouldUndo(t *testing.T) {
	_, root := transferEnv(t)
	private := skillAt(t, filepath.Join(root, ".cursor", "skills", "solo"), "solo", "Private")
	got := reconcile(t, model.Cursor, "solo", list(model.Amp), list(model.Cursor))
	if got.code != 1 || !strings.Contains(got.message, "nothing was written") || !strings.Contains(got.message, "adds the skill to another agent") {
		t.Fatalf("%+v", got)
	}
	if gone(filepath.Join(private, "SKILL.md")) || !gone(filepath.Join(root, ".aghub", "solo")) {
		t.Error("something was written")
	}
}

func TestReconcileSkillUnlistableHolderKeepsTheMaster(t *testing.T) {
	for _, named := range []bool{false, true} {
		_, root := transferEnv(t)
		master := linked(t, root, "mover", ".agents/skills")
		unlistable(t, root)
		removed := holders(t, root, "mover")
		if slices.Contains(removed, model.Windsurf) {
			t.Fatal("fixture: windsurf's dir is listable")
		}
		if named {
			removed = append(removed, model.Windsurf)
		}
		got := reconcile(t, model.Cursor, "mover", nil, removed)
		if got.code != 1 || !strings.Contains(got.message, "windsurf") || !strings.Contains(got.message, "skills directory unreadable") {
			t.Errorf("named=%v: %+v", named, got)
		}
		if gone(filepath.Join(master, "SKILL.md")) {
			t.Errorf("named=%v: the Master is gone", named)
		}
	}
}

func TestReconcileSkillMoveWithAnUnreadableAgent(t *testing.T) {
	_, root := transferEnv(t)
	master := linked(t, root, "mover", ".codex/skills")
	unlistable(t, root)
	got := reconcile(t, model.Codex, "mover", list(model.Claude), list(model.Codex, model.Windsurf))
	windsurf := got.row(model.Windsurf)
	if !got.row(model.Claude).Success || !got.row(model.Codex).Success || windsurf.Success || windsurf.Error == nil {
		t.Fatalf("%+v", got)
	}
	if gone(filepath.Join(master, "SKILL.md")) || gone(filepath.Join(root, ".claude", "skills", "mover")) ||
		!gone(filepath.Join(root, ".codex", "skills", "mover")) {
		t.Error("wrong disk state")
	}
}

func TestReconcileSkillFailedCopySkipsTheDelete(t *testing.T) {
	_, root := transferEnv(t)
	source := skillAt(t, filepath.Join(root, ".claude", "skills", "helper"), "helper", "Copies files")
	put(t, filepath.Join(root, ".windsurf", "skills", "helper", "occupant.txt"), "conflict")
	got := reconcile(t, model.Claude, "helper", list(model.Windsurf), list(model.Claude))
	deleted := got.row(model.Claude)
	if got.row(model.Windsurf).Success || deleted.Success || !strings.Contains(rowError(deleted), "skipped") ||
		got.row(model.Windsurf).Outcome != "" || deleted.Outcome != "" {
		t.Fatalf("%+v", got)
	}
	if gone(filepath.Join(source, "SKILL.md")) {
		t.Error("the source is gone")
	}
}

func TestReconcileSkillUnlinksTheReferrerAndKeepsTheMaster(t *testing.T) {
	_, root := transferEnv(t)
	master := claudeAndShared(t, root, "mine")
	before := read(filepath.Join(master, "SKILL.md"))
	got := reconcile(t, model.Claude, "mine", nil, list(model.Claude))
	if !got.allOK() || len(got.view.Results) != 1 || !gone(filepath.Join(root, ".claude", "skills", "mine")) ||
		read(filepath.Join(master, "SKILL.md")) != before {
		t.Fatalf("%+v", got)
	}
}

func TestReconcileSkillRefusesAnOnlyCopyTheTargetMasterDiffersFrom(t *testing.T) {
	home, _ := transferEnv(t)
	master := skillAt(t, filepath.Join(home, ".aghub", "collide"), "collide", "MASTER")
	symlink(t, master, filepath.Join(home, ".gemini", "skills", "collide"))
	private := skillAt(t, filepath.Join(home, ".claude", "skills", "collide"), "collide", "ONLY-COPY")
	before := read(filepath.Join(private, "SKILL.md"))
	code, stdout, _ := runCLI("reconcile", "skill", "--from-agent", "claude", "--name", "collide",
		"--add", "gemini", "--remove", "claude", "--yes", "-g", "--json")
	if code != 1 || !strings.Contains(stdout, "did not carry the source content over") ||
		read(filepath.Join(private, "SKILL.md")) != before || !isLink(filepath.Join(home, ".gemini", "skills", "collide")) {
		t.Fatalf("exit %d: %s", code, stdout)
	}
}

func TestReconcileSkillRefusesACopyThatRestoresAnAbsentTarget(t *testing.T) {
	t.Run("shared slot", func(t *testing.T) {
		home, _ := transferEnv(t)
		skillAt(t, filepath.Join(home, ".claude", "skills", "solo"), "solo", "private")
		code, stdout, _ := runCLI("reconcile", "skill", "--from-agent", "claude", "--name", "solo",
			"--add", "amp", "--remove", "kimi", "--yes", "-g", "--json")
		if code != 1 || !gone(filepath.Join(home, ".aghub", "solo")) || !gone(filepath.Join(home, ".config", "agents", "skills", "solo")) {
			t.Fatalf("exit %d: %s", code, stdout)
		}
	})
	t.Run("recursive read dir", func(t *testing.T) {
		home, _ := transferEnv(t)
		t.Setenv("HERMES_HOME", filepath.Join(home, ".claude", "skills"))
		master := skillAt(t, filepath.Join(home, ".aghub", "solo"), "solo", "shared")
		referrer := filepath.Join(home, ".claude", "skills", "solo")
		symlink(t, master, referrer)
		code, stdout, _ := runCLI("reconcile", "skill", "--from-agent", "claude", "--name", "solo",
			"--add", "hermes", "--remove", "claude", "--yes", "-g", "--json")
		if code != 1 || !isLink(referrer) || !gone(filepath.Join(home, ".claude", "skills", "skills", "solo")) {
			t.Fatalf("exit %d: %s", code, stdout)
		}
	})
}

func TestEnsureDisjointNamesTheAgent(t *testing.T) {
	err := manage.EnsureDisjoint(list(model.Cursor, model.Claude), list(model.Cline, model.Cursor))
	if err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Fatal(err)
	}
	if err := manage.EnsureDisjoint(list(model.Cursor), list(model.Cline, model.Claude)); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureRemovalsSpareRefusesAnUndeterminableSharer(t *testing.T) {
	protect := []manage.Protected{{Target: manage.Target{Agent: model.Grok}}}
	removing := []manage.Target{{Agent: model.Claude}}
	spare := func(other manage.Backed) error {
		return manage.EnsureRemovalsSpare(protect, removing, model.Claude, func(t manage.Target) manage.Backed {
			if t.Agent == model.Claude {
				return manage.Backed{Path: "/tmp/shared.md"}
			}
			return other
		}, false)
	}
	err := spare(manage.Backed{Unknown: true})
	if err == nil || !strings.Contains(err.Error(), "grok") || !strings.Contains(err.Error(), "claude") {
		t.Fatal(err)
	}
	if err := spare(manage.Backed{}); err != nil {
		t.Fatal(err)
	}
}

// restoredByCopy asks which folders an agent reads, not the Master-root list.
func TestCopyRestoresWhatTheClassifierSays(t *testing.T) {
	transferEnv(t)
	plan := func(added model.AgentType) *skillPlan {
		return &skillPlan{
			remover: skillRemover(&Context{Stderr: &bytes.Buffer{}}, ""),
			copies:  []manage.Plan{{Target: manage.Target{Agent: added}, Action: manage.Copy}},
		}
	}
	for _, tc := range []struct {
		added, removed model.AgentType
		want           bool
	}{
		{model.Claude, model.Amp, false},
		{model.Claude, model.Kimi, false},
		{model.Claude, model.OpenCode, false},
		{model.Cline, model.Warp, true},
		{model.Amp, model.Kimi, true},
		{model.Amp, model.Claude, false},
	} {
		if got := plan(tc.added).restoredByCopy(manage.Target{Agent: tc.removed}); got != tc.want {
			t.Errorf("copy to %s, remove %s: %v", tc.added, tc.removed, got)
		}
	}
}

func goneSource(t *testing.T, agentsHolding ...model.AgentType) (root, master string, links []string) {
	t.Helper()
	_, root = transferEnv(t)
	master = masterOf(t, root, "gone-src")
	for _, agent := range agentsHolding {
		links = append(links, filepath.Join(slot(agent, root), "gone-src"))
		symlink(t, master, links[len(links)-1])
	}
	return root, master, links
}

func TestReconcileSkillGoneSource(t *testing.T) {
	t.Run("removes the remaining holders", func(t *testing.T) {
		_, master, links := goneSource(t, model.Codex, model.Cursor)
		if got := reconcile(t, model.Claude, "gone-src", nil, list(model.Codex, model.Cursor), "--dry-run"); got.code != 0 || !isLink(links[0]) || !isLink(links[1]) {
			t.Fatalf("preview: %+v", got)
		}
		got := reconcile(t, model.Claude, "gone-src", nil, list(model.Codex, model.Cursor))
		if !got.allOK() || len(got.view.Results) != 2 || !gone(links[0]) || !gone(links[1]) || !gone(master) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("with an add it names the holders", func(t *testing.T) {
		root, master, links := goneSource(t, model.Codex)
		got := reconcile(t, model.Claude, "gone-src", list(model.Cursor), nil)
		for _, want := range []string{"'claude'", "no longer installed", "nothing was changed", "'codex'"} {
			if !strings.Contains(got.message, want) {
				t.Errorf("missing %s: %+v", want, got)
			}
		}
		if !gone(filepath.Join(slot(model.Cursor, root), "gone-src")) || !isLink(links[0]) || gone(master) {
			t.Error("something changed")
		}
	})
	t.Run("a stale source fails its own row", func(t *testing.T) {
		goneSource(t, model.Codex, model.Cursor)
		got := reconcile(t, model.Claude, "gone-src", nil, list(model.Claude, model.Codex, model.Cursor))
		if got.row(model.Claude).Success || !strings.Contains(rowError(got.row(model.Claude)), "not found") ||
			!got.row(model.Codex).Success || !got.row(model.Cursor).Success {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("a removal naming no holder", func(t *testing.T) {
		_, master, links := goneSource(t, model.Codex)
		got := reconcile(t, model.Claude, "gone-src", nil, list(model.Cursor))
		if got.errCode == "RESOURCE_NOT_FOUND" || !strings.Contains(got.message, "nothing was changed") ||
			!strings.Contains(got.message, "Agents that still hold it: 'codex'") || !isLink(links[0]) || gone(master) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("only disabled agents hold it", func(t *testing.T) {
		root, master, links := goneSource(t, model.Codex)
		turnOff(t, model.Codex)
		got := reconcile(t, model.Claude, "gone-src", list(model.Cursor), nil)
		if !strings.Contains(got.message, "Only agents disabled in aghub's settings still hold it: 'codex'") ||
			!strings.Contains(got.message, "include them in the removal") || strings.Contains(got.message, "Refresh the list") {
			t.Fatalf("%+v", got)
		}
		if !gone(filepath.Join(slot(model.Cursor, root), "gone-src")) || !isLink(links[0]) || gone(master) {
			t.Error("something changed")
		}
	})
	t.Run("an unremoved holder keeps the Master", func(t *testing.T) {
		for _, off := range [][]model.AgentType{nil, {model.Cursor}} {
			_, master, links := goneSource(t, model.Codex, model.Cursor)
			turnOff(t, off...)
			got := reconcile(t, model.Claude, "gone-src", nil, list(model.Codex))
			if !got.allOK() || len(got.view.Results) != 1 || !gone(links[0]) || !isLink(links[1]) || gone(filepath.Join(master, "SKILL.md")) {
				t.Errorf("off=%v: %+v", off, got)
			}
		}
	})
	t.Run("a link that cannot be unlinked keeps the Master", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Getuid() == 0 {
			t.Skip("needs mode bits to deny the unlink")
		}
		_, master, links := goneSource(t, model.Claude, model.Cursor)
		dir := filepath.Dir(links[1])
		os.Chmod(dir, 0o555)
		defer os.Chmod(dir, 0o755)
		got := reconcile(t, model.Claude, "gone-src", nil, list(model.Claude, model.Cursor))
		if gone(filepath.Join(master, "SKILL.md")) || len(got.view.Results) != 2 {
			t.Fatalf("%+v", got)
		}
		if _, err := os.Stat(links[1]); err != nil {
			t.Error("cursor's link no longer resolves")
		}
		for _, r := range got.view.Results {
			if strings.Contains(rowError(r), "not found") {
				t.Errorf("%s claims the skill is gone", r.Agent)
			}
		}
	})
}

// windsurfOnClaude makes windsurf's skills dir a link to claude's.
func windsurfOnClaude(t *testing.T, root string) string {
	t.Helper()
	claude, windsurf := slot(model.Claude, root), slot(model.Windsurf, root)
	if runtime.GOOS != "windows" {
		symlink(t, claude, windsurf)
		return claude
	}
	// claude's folder may not exist yet, and os.Symlink then makes a file link,
	// which never leads anywhere. A junction does once the folder is there.
	mkdir(t, filepath.Dir(windsurf))
	mklink(t, "/J", claude, windsurf)
	return claude
}

// mklink is Windows only; it takes a "/" for a switch, and cmd.exe by its full
// path because these tests empty PATH.
func mklink(t *testing.T, kind, to, at string) {
	t.Helper()
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"),
		"/c", "mklink", kind, filepath.FromSlash(at), filepath.FromSlash(to))
	out, err := cmd.CombinedOutput()
	switch {
	case err != nil && kind == "/D":
		t.Skipf("mklink: %v: %s", err, out) // the gate allows this without the privilege only
	case err != nil:
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

func TestReconcileSkillSparesTheCopyTarget(t *testing.T) {
	t.Run("a copy makes a later delete coincide", func(t *testing.T) {
		_, root := transferEnv(t)
		linked(t, root, "test-skill", ".codex/skills", ".opencode/skills")
		claude := windsurfOnClaude(t, root)
		got := reconcile(t, model.Codex, "test-skill", list(model.Claude), list(model.OpenCode, model.Windsurf))
		windsurf := got.row(model.Windsurf)
		if !got.row(model.Claude).Success || !got.row(model.OpenCode).Success || got.row(model.OpenCode).Error != nil ||
			windsurf.Success || !strings.Contains(rowError(windsurf), "resolve to the same place on disk") {
			t.Fatalf("%+v", got)
		}
		if gone(filepath.Join(claude, "test-skill")) || !gone(filepath.Join(slot(model.OpenCode, root), "test-skill")) ||
			gone(filepath.Join(slot(model.Codex, root), "test-skill")) {
			t.Error("wrong disk state")
		}
	})
	t.Run("preview and commit refuse alike", func(t *testing.T) {
		_, root := transferEnv(t)
		linked(t, root, "gone-src", ".codex/skills")
		mkdir(t, slot(model.Claude, root))
		claude := windsurfOnClaude(t, root)
		preview := reconcile(t, model.Codex, "gone-src", list(model.Claude), list(model.Windsurf), "--dry-run")
		commit := reconcile(t, model.Codex, "gone-src", list(model.Claude), list(model.Windsurf))
		if preview.code != 1 || commit.message != preview.message || commit.errCode != preview.errCode ||
			!strings.Contains(preview.message, "resolve to the same place on disk") || !gone(filepath.Join(claude, "gone-src")) {
			t.Fatalf("%+v %+v", preview, commit)
		}
	})
	t.Run("delete preflight failure aborts before the copy", func(t *testing.T) {
		_, root := transferEnv(t)
		linked(t, root, "test-skill", ".codex/skills")
		preview := reconcile(t, model.Codex, "test-skill", list(model.Claude), list(model.Zed), "--dry-run")
		commit := reconcile(t, model.Codex, "test-skill", list(model.Claude), list(model.Zed))
		if preview.code != 1 || commit.message != preview.message || commit.errCode != preview.errCode ||
			!strings.Contains(preview.message, "no project skill config") ||
			!gone(filepath.Join(slot(model.Claude, root), "test-skill")) {
			t.Fatalf("%+v %+v", preview, commit)
		}
	})
}

func TestReconcileSkillDeleteRowsCarryOutcomeAndHolders(t *testing.T) {
	_, root := transferEnv(t)
	master := linked(t, root, "test-skill", ".codex/skills", ".opencode/skills")
	got := reconcile(t, model.Codex, "test-skill", list(model.Claude), list(model.OpenCode, model.Windsurf))
	var order []string
	for _, r := range got.view.Results {
		order = append(order, r.Action+" "+r.Agent)
	}
	if !slices.Equal(order, []string{"copy claude", "delete opencode", "delete windsurf"}) {
		t.Fatalf("%v: %+v", order, got)
	}
	added, opencode, windsurf := got.row(model.Claude), got.row(model.OpenCode), got.row(model.Windsurf)
	if !added.Success || added.Outcome != "" || added.StillReadBy != nil {
		t.Errorf("copy row: %+v", added)
	}
	held := strings.Join(opencode.StillReadBy, " ")
	if !opencode.Success || opencode.Error != nil || opencode.Outcome != "removed" ||
		!strings.Contains(held, "codex") || !strings.Contains(held, "claude") || strings.Contains(held, "opencode") {
		t.Errorf("opencode row: %+v", opencode)
	}
	if windsurf.Success || !strings.Contains(rowError(windsurf), "not found") || windsurf.Outcome != "absent" {
		t.Errorf("windsurf row: %+v", windsurf)
	}
	if !gone(filepath.Join(slot(model.OpenCode, root), "test-skill")) || gone(filepath.Join(slot(model.Codex, root), "test-skill")) ||
		gone(filepath.Join(slot(model.Claude, root), "test-skill")) || gone(filepath.Join(master, "SKILL.md")) {
		t.Error("wrong disk state")
	}
}

func TestProjectPrivateGrantsAreRemovedIndependently(t *testing.T) {
	for _, agent := range list(model.Codex, model.Antigravity, model.Gemini, model.Cline, model.Copilot, model.Kimi, model.Warp) {
		_, root := transferEnv(t)
		master := masterOf(t, root, "independent")
		symlink(t, master, filepath.Join(slot(agent, root), "independent"))
		if got := holders(t, root, "independent"); !slices.Equal(got, list(agent)) {
			t.Fatalf("grant leaked from %s: %v", agent, got)
		}
		args := []string{"transfer", "skill", "--from-agent", string(agent), "--name", "independent", "--to", "claude"}
		if got := operate(t, args...); !got.allOK() {
			t.Fatalf("%s: %+v", agent, got)
		}
		if code, stdout, _ := runCLI("-a", string(agent), "delete", "skills", "independent", "--yes", "-p", "--json"); code != 0 {
			t.Fatalf("%s: exit %d: %s", agent, code, stdout)
		}
		if slices.Contains(holders(t, root, "independent"), agent) {
			t.Errorf("%s still reads it", agent)
		}
		if gone(filepath.Join(slot(model.Claude, root), "independent", "SKILL.md")) || gone(filepath.Join(master, "SKILL.md")) {
			t.Errorf("%s: claude lost it", agent)
		}
	}
}

func TestSkillRootKeepsAMissingFolder(t *testing.T) {
	missing := filepath.Join(t.TempDir(), ".aghub", "foo")
	if got := skills.Root(model.Skill{Name: "foo", CanonicalPath: &missing}); got != missing {
		t.Fatal(got)
	}
}

// The rest of the transfer tests stay in one scope; skill_carry_test.go has the
// copies between two.

func transfer(t *testing.T, name string, targets ...string) answer {
	t.Helper()
	return operate(t, append([]string{"transfer", "skill", "--from-agent", "claude", "--name", name, "--to"}, targets...)...)
}

func seedPythonCache(t *testing.T, dir string) {
	t.Helper()
	put(t, filepath.Join(dir, "scripts", "helper.py"), "x = 1\n")
	put(t, filepath.Join(dir, "scripts", "__pycache__", "x.pyc"), "\x00cache")
}

func TestTransferSkillCopiesToSeveralTargets(t *testing.T) {
	_, root := transferEnv(t)
	private := skillAt(t, filepath.Join(root, ".claude", "skills", "helper"), "helper", "Copies files")
	put(t, filepath.Join(private, "assets", "notes.txt"), "hello")
	// A link fixture only to skip where the copy could not make one.
	symlink(t, private, filepath.Join(root, "probe"))
	got := transfer(t, "helper", "cursor", "windsurf", "cursor")
	if !got.allOK() || got.view.SuccessCount != 2 || len(got.view.Results) != 2 {
		t.Fatalf("duplicates must fold: %+v", got)
	}
	if gone(filepath.Join(root, ".aghub", "helper", "assets", "notes.txt")) || !isLink(filepath.Join(root, ".windsurf", "skills", "helper")) {
		t.Error("no Master and Referrer")
	}
}

func TestTransferSkillAlreadyPresentWritesNothing(t *testing.T) {
	_, root := transferEnv(t)
	skillAt(t, filepath.Join(root, ".claude", "skills", "helper"), "helper", "Copies files")
	master := skillAt(t, filepath.Join(root, ".aghub", "helper"), "helper", "Existing skill")
	symlink(t, master, filepath.Join(slot(model.Cursor, root), "helper"))
	before := read(filepath.Join(master, "SKILL.md"))
	got := transfer(t, "helper", "cursor")
	row := got.row(model.Cursor)
	if !got.allOK() || !row.AlreadyPresent || row.Error != nil || read(filepath.Join(master, "SKILL.md")) != before {
		t.Fatalf("%+v", got)
	}
}

func TestTransferSkillRegrantLeavesTheLock(t *testing.T) {
	for _, tc := range []struct{ name, sourceType string }{
		{"github owner", "github"},
		{"aliased root", "github"},
		{"url-less gitlab owner", "gitlab"},
		{"untracked", ""},
	} {
		for _, pycache := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				_, root := transferEnv(t)
				master := linked(t, root, "owned", ".claude/skills")
				if pycache {
					seedPythonCache(t, master)
				}
				if tc.sourceType != "" {
					hash, err := skill.FolderHash(master)
					if err != nil {
						t.Fatal(err)
					}
					path := "owned/SKILL.md"
					if _, err := lock.AddLocalSkill("owned", lock.LocalEntry{Source: "o/r", SourceType: tc.sourceType,
						ComputedHash: hash, SkillPath: &path}, root); err != nil {
						t.Fatal(err)
					}
				}
				if tc.name == "aliased root" {
					alias := root + "-alias"
					symlink(t, root, alias)
					t.Chdir(alias)
				}
				lockPath := filepath.Join(root, "skills-lock.json")
				before := read(lockPath)
				for _, agent := range []string{"cursor", "cursor", "windsurf"} {
					if got := transfer(t, "owned", agent); !got.allOK() {
						t.Fatalf("%s: %+v %s", agent, got, rowError(got.row(model.AgentType(agent))))
					}
				}
				linkedTo, _ := paths.Canonicalize(filepath.Join(root, ".cursor", "skills", "owned"))
				want, _ := paths.Canonicalize(master)
				if linkedTo != want || read(lockPath) != before || tc.sourceType == "" && !gone(lockPath) {
					t.Fatalf("%s\n%s", linkedTo, read(lockPath))
				}
			})
		}
	}
}

func TestTransferSkillPrivateFolderWithPythonCacheCanBeRegranted(t *testing.T) {
	_, root := transferEnv(t)
	seedPythonCache(t, skillAt(t, filepath.Join(root, ".claude", "skills", "pv"), "pv", "Private"))
	symlink(t, root, filepath.Join(root, "probe"))
	for _, agent := range []string{"cursor", "windsurf"} {
		if got := transfer(t, "pv", agent); !got.allOK() {
			t.Fatalf("%s: %+v", agent, got)
		}
	}
	if !isLink(filepath.Join(root, ".windsurf", "skills", "pv")) || !gone(filepath.Join(root, ".aghub", "pv", "scripts", "__pycache__")) ||
		!gone(filepath.Join(root, "skills-lock.json")) {
		t.Error("wrong disk state")
	}
}
