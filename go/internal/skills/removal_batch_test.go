package skills

// Ports of the by-name tests of removal/batch.rs and removal/verdict.rs. Those
// by path and across scopes are in removal_path_test.go. Left out: the
// rejected_targets rows (not on the CLI's wire) and the directory walk count (no
// walk cache here).

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// project is an isolated project root and the Remover over it.
func project(t *testing.T) (Remover, string) {
	t.Helper()
	isolate(t)
	root := tempDir(t)
	return removerFor(root), root
}

// held links the project Master name into the skills dir of each agent folder.
func held(t *testing.T, root, name string, folders ...string) {
	t.Helper()
	master := writeSkill(t, filepath.Join(root, ".aghub", name), name)
	for _, folder := range folders {
		link(t, master, slot(root, folder, name))
	}
}

func slot(root, folder, name string) string { return filepath.Join(root, "."+folder, "skills", name) }

// sharedFixture is a Master every slot links, and its lock entry.
func sharedFixture(t *testing.T, root string) {
	t.Helper()
	held(t, root, "notebooklm", "claude", "agents", "opencode", "cursor", "pi", "grok", "omp")
	write(t, filepath.Join(root, "skills-lock.json"), lockOf("1", "notebooklm"))
}

func remove(t *testing.T, r Remover, name string, request RemovalRequest) RemovalResponse {
	t.Helper()
	request.Name = name
	got, err := r.Remove(request)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func of(ids ...model.AgentType) RemovalRequest { return RemovalRequest{Agents: ids} }

func dry(request RemovalRequest) RemovalRequest { request.DryRun = true; return request }

func everyone(ids ...model.AgentType) RemovalRequest {
	return RemovalRequest{Agents: ids, AllAgents: true}
}

func kinds(resp RemovalResponse) []verdictKind {
	var out []verdictKind
	for _, row := range resp.Rows {
		out = append(out, row.verdict.kind)
	}
	return out
}

// tree is every entry under root with its content or link target.
func tree(t *testing.T, root string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out.WriteString(filepath.ToSlash(rel))
		if target, err := os.Readlink(path); err == nil {
			out.WriteString(" -> " + strings.TrimPrefix(target, root))
		} else if d.Type().IsRegular() {
			out.WriteString(": " + content(t, path))
		}
		out.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

var sharedReaders = []model.AgentType{model.Codex, model.Antigravity, model.Gemini, model.Cline, model.Copilot, model.Kimi,
	model.Amp, model.Warp, model.ZCode, model.Dsh}
var ownSlots = []model.AgentType{model.OpenCode, model.Cursor, model.Pi, model.Grok, model.Omp}

func TestRemovalOrderingIndependence(t *testing.T) {
	var trees []string
	for _, order := range [][]model.AgentType{slices.Concat(sharedReaders, ownSlots), slices.Concat(ownSlots, sharedReaders)} {
		r, root := project(t)
		sharedFixture(t, root)
		resp := remove(t, r, "notebooklm", of(order...))
		for i, row := range resp.Rows {
			if row.Agent != order[i] || row.verdict.kind != verdictRemoved || row.Err != nil {
				t.Errorf("%s: %d %v", row.Agent, row.verdict.kind, row.Err)
			}
		}
		for _, agent := range order {
			if effect := readEffectAfter(readPaths(agent, root, model.ProjectOnly), "notebooklm", nil); len(effect.survivors) != 0 {
				t.Errorf("%s still reads %v", agent, effect.survivors)
			}
		}
		if !there(slot(root, "claude", "notebooklm")) || !there(filepath.Join(root, ".aghub", "notebooklm")) {
			t.Error("claude keeps its link and the Master")
		}
		if !strings.Contains(content(t, filepath.Join(root, "skills-lock.json")), "notebooklm") {
			t.Error("the lock keeps the entry")
		}
		trees = append(trees, tree(t, root))
	}
	if trees[0] != trees[1] {
		t.Errorf("the order changed the result:\n%s\nvs\n%s", trees[0], trees[1])
	}
}

func TestPriorRowsAreCredited(t *testing.T) {
	r, root := project(t)
	sharedFixture(t, root)
	// Asked alone, opencode also reads the shared slot and is refused.
	if got := kinds(remove(t, r, "notebooklm", dry(of(model.OpenCode)))); got[0] != verdictRefused {
		t.Fatal(got)
	}
	loaded, err := r.Load(model.OpenCode)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.planned(loaded, model.OpenCode, "notebooklm", false, true, []model.AgentType{model.OpenCode},
		[]string{slot(root, "agents", "notebooklm")})
	if err != nil || out.verdict.kind != verdictRemoved {
		t.Errorf("credit turns the row into a removal: %+v %v", out.verdict, err)
	}
	disableAllBut(t, model.OpenCode, model.Amp, model.Claude)
	if got := kinds(remove(t, r, "notebooklm", dry(of(model.OpenCode)))); got[0] != verdictRefused {
		t.Fatal(got)
	}
	got := kinds(remove(t, r, "notebooklm", dry(of(model.Amp, model.OpenCode))))
	if !slices.Equal(got, []verdictKind{verdictRemoved, verdictRemoved}) {
		t.Error("an earlier row of the batch is credited:", got)
	}
}

func TestPreflightRejectionWritesNothing(t *testing.T) {
	r, root := project(t)
	sharedFixture(t, root)
	before := tree(t, root)
	_, err := r.Remove(RemovalRequest{Name: "notebooklm", Agents: []model.AgentType{model.Claude, model.OpenCode}})
	if err == nil {
		t.Fatal("refused batch succeeded")
	}
	for _, want := range []string{"skill removal preflight failed; no removal was performed", "opencode", "location shared with other agents"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err, want)
		}
	}
	if after := tree(t, root); after != before {
		t.Errorf("disk changed:\n%s", after)
	}
}

func TestDisabledAgentRemoval(t *testing.T) {
	r, root := project(t)
	master := filepath.Join(root, ".aghub", "notebooklm")
	opencode := slot(root, "opencode", "notebooklm")
	held(t, root, "notebooklm", "claude", "opencode")
	disable(t, model.OpenCode)

	if got := kinds(remove(t, r, "notebooklm", of(model.Claude))); got[0] != verdictRemoved || !there(opencode) || !there(master) {
		t.Fatal("unnamed disabled holder:", got)
	}
	resp := remove(t, r, "notebooklm", everyone())
	if len(resp.Rows) != 0 || !there(opencode) || !there(master) {
		t.Fatalf("only a disabled holder remains: %v", kinds(resp))
	}
	single, err := resp.Single("notebooklm", false)
	if err != nil || single.Outcome != removalKept || !single.Success {
		t.Errorf("%+v %v", single.RemovalView, err)
	}
	if holders := resp.Holders(); holders == nil || !slices.Equal(holders.Unmanaged, []string{"opencode"}) {
		t.Errorf("%+v", holders)
	}
	if got := kinds(remove(t, r, "notebooklm", of(model.OpenCode))); got[0] != verdictRemoved || there(opencode) || there(master) {
		t.Fatal("naming the disabled agent:", got)
	}

	held(t, root, "notebooklm", "opencode")
	disable(t)
	resp = remove(t, r, "notebooklm", everyone())
	if len(resp.Rows) != 1 || resp.Rows[0].Agent != model.OpenCode || resp.Rows[0].verdict.kind != verdictRemoved ||
		there(opencode) || there(master) {
		t.Errorf("an enabled holder goes with --all-agents: %v", kinds(resp))
	}
}

func TestMasterCollectionAndPruneFailureAreReportedApart(t *testing.T) {
	r, root := project(t)
	held(t, root, "notebooklm", "claude", "cursor")
	master := filepath.Join(root, ".aghub", "notebooklm")
	if got := kinds(remove(t, r, "notebooklm", of(model.Claude))); got[0] != verdictRemoved || !there(master) {
		t.Fatal(got)
	}
	write(t, filepath.Join(root, "skills-lock.json"), "invalid json conflict {{{{")
	resp := remove(t, r, "notebooklm", of(model.Cursor))
	if kinds(resp)[0] != verdictRemoved || there(master) || resp.prune.Error == "" {
		t.Errorf("%v %+v", kinds(resp), resp.prune)
	}
}

func TestPreviewTakesNoLock(t *testing.T) {
	r, root := project(t)
	sharedFixture(t, root)
	// The lock is per process, so only the lock file shows that it was taken.
	remove(t, r, "notebooklm", dry(of(model.Claude)))
	if file := lock.Project(root).LockPath(); there(file) {
		t.Error("a preview created", file)
	}
}

// changeBetween runs Remove with the disk changed after the preflight.
func changeBetween(t *testing.T, change func()) {
	t.Helper()
	beforeCommit = change
	t.Cleanup(func() { beforeCommit = func() {} })
}

func TestCommitFollowsTheDiskUnderTheLock(t *testing.T) {
	r, root := project(t)
	held(t, root, "notebooklm", "claude")
	changeBetween(t, func() { link(t, filepath.Join(root, ".aghub", "notebooklm"), slot(root, "cursor", "notebooklm")) })
	if got := kinds(remove(t, r, "notebooklm", of(model.Claude))); got[0] != verdictRemoved {
		t.Fatal(got)
	}
	if there(slot(root, "claude", "notebooklm")) || !there(slot(root, "cursor", "notebooklm")) ||
		!there(filepath.Join(root, ".aghub", "notebooklm")) {
		t.Error("a holder that appeared must keep the Master:\n" + tree(t, root))
	}
}

func TestCommitSweepsAHolderThatAppeared(t *testing.T) {
	r, root := project(t)
	held(t, root, "notebooklm", "claude")
	changeBetween(t, func() { link(t, filepath.Join(root, ".aghub", "notebooklm"), slot(root, "cursor", "notebooklm")) })
	resp := remove(t, r, "notebooklm", everyone())
	if !slices.ContainsFunc(resp.Rows, func(row RemovalRow) bool { return row.Agent == model.Cursor && row.verdict.kind == verdictRemoved }) {
		t.Errorf("cursor must be in the results: %+v", resp.Rows)
	}
	for _, path := range []string{slot(root, "cursor", "notebooklm"), slot(root, "claude", "notebooklm"), filepath.Join(root, ".aghub", "notebooklm")} {
		if there(path) {
			t.Error(path, "stayed")
		}
	}
}

// windsurfLoop makes windsurf's skills dir unreadable.
func windsurfLoop(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".windsurf"), 0o755); err != nil {
		t.Fatal(err)
	}
	loopLink(t, "skills", filepath.Join(root, ".windsurf", "skills"))
}

// loopLink makes at a link to target, its own name. On Windows it has to be a
// directory link: os.Symlink makes a file link to a missing target.
func loopLink(t *testing.T, target, at string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/D", at, target).CombinedOutput(); err != nil {
		t.Skipf("mklink: %v: %s", err, out) // the gate allows this without the privilege only
	}
}

func TestCommitRefusesWhenAHolderBecomesUnreadable(t *testing.T) {
	r, root := project(t)
	held(t, root, "mover", "codex")
	changeBetween(t, func() { windsurfLoop(t, root) })
	_, err := r.Remove(RemovalRequest{Name: "mover", Agents: []model.AgentType{model.Codex}, AllAgents: true})
	if err == nil || !strings.Contains(err.Error(), "cannot decide whether removing 'mover' leaves the shared") ||
		!strings.Contains(err.Error(), "windsurf") {
		t.Error(err)
	}
}

func TestKeepsMasterSkipsTheUnreadableHolderRefusal(t *testing.T) {
	r, root := project(t)
	held(t, root, "mover", "codex")
	windsurfLoop(t, root)
	request := dry(of(model.Codex, model.Windsurf))
	request.Name = "mover"
	if _, err := r.Remove(request); err == nil {
		t.Error("an unreadable holder refuses the collection")
	}
	request.KeepsMaster = true
	if resp := remove(t, r, "mover", request); len(resp.Unreadable) != 0 {
		t.Error(resp.Unreadable)
	}
}

func TestDryRunReportsAPreflightFailureInTheRow(t *testing.T) {
	r, _ := project(t)
	resp := remove(t, r, "notebooklm", dry(of(model.JetBrainsAI)))
	row := resp.Rows[0]
	if len(resp.Rows) != 1 || row.verdict.kind != verdictAbsent || wireCode(row.Err) != model.CodeUnsupportedOperation ||
		!strings.Contains(row.message, "delete jetbrains-ai (project)") || !strings.Contains(row.message, "no project skill config") {
		t.Errorf("%+v", row)
	}
}

func TestMasterReclaimedInPreviewAndCommit(t *testing.T) {
	r, root := project(t)
	held(t, root, "reclaim", "claude", "cursor")
	master := filepath.Join(root, ".aghub", "reclaim")
	rows := func(resp RemovalResponse, preview bool) (out []map[string]any) {
		view, err := resp.Batch("reclaim", preview)
		if err != nil {
			t.Fatal(err)
		}
		for _, result := range view.Results {
			var payload map[string]any
			if err := json.Unmarshal(result.Output, &payload); err != nil {
				t.Fatal(err)
			}
			out = append(out, payload)
		}
		return out
	}
	check := func(request RemovalRequest, reclaimed, would bool) {
		t.Helper()
		for _, row := range rows(remove(t, r, "reclaim", request), request.DryRun) {
			_, hasWould := row["would_reclaim_master"]
			if row["master_reclaimed"] != reclaimed || hasWould != would {
				t.Errorf("%v: %v", request, row)
			}
		}
	}
	both := dry(of(model.Claude, model.Cursor))
	check(both, false, true)
	check(of(model.Cursor), false, false)
	if !there(master) {
		t.Fatal("claude still reads the Master")
	}
	check(of(model.Claude), true, false)
	if there(master) {
		t.Fatal("the Master stayed")
	}
	both.AllAgents = false
	check(both, false, false)
}

func TestOrphanMasterGoesOnlyWithAllAgents(t *testing.T) {
	home := isolate(t)
	r := removerFor("")
	master := writeSkill(t, filepath.Join(home, ".aghub", "orphan"), "orphan")
	_, err := r.Remove(RemovalRequest{Name: "orphan", Agents: []model.AgentType{model.Claude}})
	if err != nil || !there(master) {
		t.Fatal("kept without --all-agents:", err)
	}
	preview := remove(t, r, "orphan", dry(everyone(model.Claude)))
	if preview.Rows[0].outcome != removalPreview || !has(preview.Rows[0].paths, master) || !there(master) {
		t.Fatalf("%+v", preview.Rows[0])
	}
	resp := remove(t, r, "orphan", everyone(model.Claude))
	if resp.Rows[0].outcome != removalRemoved || !resp.masterReclaimed || there(master) {
		t.Errorf("%+v", resp.Rows[0])
	}
}

func TestPreviewAndCommitAgree(t *testing.T) {
	r, root := project(t)
	writeSkill(t, slot(root, "claude", "demo"), "demo")
	preview, commit := remove(t, r, "demo", dry(of(model.Claude))), remove(t, r, "demo", of(model.Claude))
	if kinds(preview)[0] != verdictRemoved || kinds(commit)[0] != verdictRemoved {
		t.Error(kinds(preview), kinds(commit))
	}
}

func TestShadowingCopy(t *testing.T) {
	r, root := project(t)
	private := writeSkill(t, slot(root, "cursor", "shadow"), "shadow")
	write(t, filepath.Join(private, "extra.md"), "private v1")
	master := writeSkill(t, slot(root, "agents", "shadow"), "shadow")
	lockPath := filepath.Join(root, "skills-lock.json")
	write(t, lockPath, lockOf("1", "shadow"))
	for _, request := range []RemovalRequest{dry(of(model.Cursor)), of(model.Cursor)} {
		row := remove(t, r, "shadow", request).Rows[0]
		if row.verdict.kind != verdictRemoved || !has(row.skipped, master) {
			t.Errorf("dry=%t: %d, skipped %v", request.DryRun, row.verdict.kind, row.skipped)
		}
		if there(private) != request.DryRun || !there(filepath.Join(master, "SKILL.md")) ||
			!strings.Contains(content(t, lockPath), "shadow") {
			t.Errorf("dry=%t:\n%s", request.DryRun, tree(t, root))
		}
	}
}

// globalEntry is a global world holding dir under the home and its lock entry.
func globalEntry(t *testing.T, name, dir string) (Remover, string, string) {
	t.Helper()
	home := isolate(t)
	path := writeSkill(t, filepath.Join(home, filepath.FromSlash(dir), name), name)
	lockPath := filepath.Join(home, "state", "skills", ".skill-lock.json")
	write(t, lockPath, lockOf("3", name))
	return removerFor(""), path, lockPath
}

func TestPlannedKeptSharedMaster(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Parity "a holder's link through a file" holds both builds to it there.
		t.Skip("a path through a file is only \"not found\" on Windows")
	}
	r, master, lockPath := globalEntry(t, "kept-skill", ".aghub")
	// claude holds another skill with an uninspectable entry, and none of this one.
	home := os.Getenv("HOME")
	healthy := writeSkill(t, filepath.Join(home, ".claude", "skills", "healthy"), "healthy")
	write(t, filepath.Join(home, "file"), "f")
	link(t, filepath.Join(home, "file", "y"), filepath.Join(healthy, "broken"))
	for _, request := range []RemovalRequest{dry(everyone(model.Claude)), everyone(model.Claude)} {
		row := remove(t, r, "kept-skill", request).Rows[0]
		if row.verdict.kind != verdictKept || row.executed || len(row.paths) != 0 || !slices.Equal(row.stillReadFrom, []string{master}) {
			t.Errorf("dry=%t: %+v", request.DryRun, row)
		}
		if !there(master) || !strings.Contains(content(t, lockPath), "kept-skill") {
			t.Fatal("kept means untouched")
		}
	}
}

func TestPlannedRefusedSharedSlot(t *testing.T) {
	r, shared, lockPath := globalEntry(t, "shared-skill", ".agents/skills")
	row := remove(t, r, "shared-skill", dry(of(model.Cursor))).Rows[0]
	if row.verdict.kind != verdictRefused || !strings.Contains(row.verdict.reason, "skill it reads from a location shared with other agents") {
		t.Errorf("%+v", row.verdict)
	}
	_, err := r.Remove(RemovalRequest{Name: "shared-skill", Agents: []model.AgentType{model.Cursor}})
	if wireCode(err) != model.CodeUnsupportedOperation || !there(shared) || !strings.Contains(content(t, lockPath), "shared-skill") {
		t.Error(err)
	}
}

func TestPlannedRefusedForADisabledHolder(t *testing.T) {
	r, master, lockPath := globalEntry(t, "held", ".aghub")
	home := os.Getenv("HOME")
	claude, cursor := filepath.Join(home, ".claude", "skills", "held"), filepath.Join(home, ".cursor", "skills", "held")
	link(t, master, claude)
	link(t, master, cursor)
	// The reason prints the folder as the descriptor spells it.
	printed := paths.Join(paths.Join(home, ".cursor/skills"), "held")
	disable(t, model.Cursor)
	row := remove(t, r, "held", dry(everyone(model.Claude))).Rows[0]
	if row.verdict.kind != verdictRefused ||
		!strings.Contains(row.verdict.reason, "Read only by disabled agent(s), which --all-agents never touches:") ||
		!strings.Contains(row.verdict.reason, printed) {
		t.Errorf("%+v", row.verdict)
	}
	_, err := r.Remove(RemovalRequest{Name: "held", Agents: []model.AgentType{model.Claude}, AllAgents: true})
	if wireCode(err) != model.CodeUnsupportedOperation || !there(claude) || !there(cursor) || !there(master) ||
		!strings.Contains(content(t, lockPath), "held") {
		t.Error(err)
	}
}

// The delete took SKILL.md before it failed, so the lock entry goes.
func TestPlannedPartial(t *testing.T) {
	r, dir, lockPath := globalEntry(t, "partial", ".claude/skills")
	testhome.Restrict(t, filepath.Dir(dir), 0o555)
	resp := remove(t, r, "partial", everyone(model.Claude))
	row := resp.Rows[0]
	// The planned path keeps the descriptor's "/", on Windows too.
	if row.verdict.kind != verdictPartial || !row.executed || len(row.skipped) != 1 || filepath.FromSlash(row.skipped[0]) != dir || row.Err == nil {
		t.Errorf("%+v", row)
	}
	if !there(dir) || there(filepath.Join(dir, "SKILL.md")) || !slices.Equal(resp.prune.Pruned, []string{"partial"}) ||
		strings.Contains(content(t, lockPath), "partial") {
		t.Errorf("%+v", resp.prune)
	}
}

func TestSparedMasterPreviewsAndDoesNotPrune(t *testing.T) {
	r, master, lockPath := globalEntry(t, "spared", ".aghub")
	referrer := filepath.Join(os.Getenv("HOME"), ".agents", "skills", "spared")
	link(t, master, referrer)
	for _, request := range []RemovalRequest{dry(of(model.Cursor)), of(model.Cursor)} {
		row := remove(t, r, "spared", request).Rows[0]
		if row.verdict.kind != verdictKept || row.executed || len(row.paths) != 0 {
			t.Errorf("dry=%t: %+v", request.DryRun, row)
		}
	}
	if !there(master) || !there(referrer) || !strings.Contains(content(t, lockPath), "spared") {
		t.Error("kept means untouched")
	}
}

// verdict.rs test_verdict_table and test_all_agents_refuses_any_survivor, on a
// real disk.
func TestVerdicts(t *testing.T) {
	r, root := project(t)
	claude, cursor := filepath.Join(root, ".claude", "skills"), filepath.Join(root, ".cursor", "skills")
	one, two := writeSkill(t, filepath.Join(claude, "multi"), "multi"), writeSkill(t, filepath.Join(cursor, "multi"), "multi")
	dirs := []string{claude, cursor}
	judge := func(plan removalPlan, read []string, allAgents bool) (verdict, removalPlan) {
		v := r.evaluate(&plan, "multi", read, nil, dirs, allAgents, nil)
		return v, plan
	}
	if v, _ := judge(removalPlan{paths: []string{one}}, []string{claude}, false); v.kind != verdictRemoved {
		t.Error("the only copy read goes:", v)
	}
	v, plan := judge(removalPlan{paths: []string{one}}, dirs, false)
	if v.kind != verdictRemoved || !has(plan.skipped, two) {
		t.Error("a survivor is disclosed:", v, plan.skipped)
	}
	v, _ = judge(removalPlan{skipped: []string{one, two}}, dirs, false)
	if v.kind != verdictKept || !slices.Equal(v.held, []string{one, two}) {
		t.Error("everything left on purpose is kept:", v)
	}
	for _, planned := range [][]string{nil, {one}} {
		v, _ = judge(removalPlan{paths: planned}, dirs, true)
		if v.kind != verdictRefused || !strings.Contains(v.reason, "skill still discoverable afterwards in:") ||
			!strings.Contains(v.reason, two) {
			t.Error("--all-agents refuses a survivor:", v)
		}
	}
	empty := []string{filepath.Join(root, "none")}
	if v, _ := judge(removalPlan{masterKept: true}, empty, false); v.kind != verdictKept {
		t.Error(v)
	}
	if v, _ := judge(removalPlan{}, empty, false); v.kind != verdictRemoved {
		t.Error(v)
	}
}

func TestPluginOwnedRemovals(t *testing.T) {
	refused := func(t *testing.T, r Remover, request RemovalRequest, roots ...PluginRoot) {
		t.Helper()
		for _, dryRun := range []bool{true, false} {
			request.DryRun, request.Plugins = dryRun, roots
			if _, err := r.Remove(request); wireCode(err) != model.CodeManagedResource {
				t.Errorf("dry=%t: %v", dryRun, err)
			}
		}
	}
	claudeOnly := func(name string) RemovalRequest {
		return RemovalRequest{Name: name, Agents: []model.AgentType{model.Claude}}
	}

	t.Run("by name", func(t *testing.T) {
		r, root := project(t)
		skill := writeSkill(t, slot(root, "claude", "owned"), "owned")
		write(t, filepath.Join(root, "skills-lock.json"), lockOf("1", "owned"))
		before := tree(t, root)
		refused(t, r, claudeOnly("owned"), PluginRoot{"p", skill})
		if tree(t, root) != before {
			t.Error("disk or lock changed")
		}
	})
	t.Run("through a linked skills root", func(t *testing.T) {
		r, root := project(t)
		plugin := filepath.Join(tempDir(t), "plugin")
		skill := writeSkill(t, filepath.Join(plugin, "skills", "foo"), "foo")
		link(t, filepath.Join(plugin, "skills"), filepath.Join(root, ".claude", "skills"))
		refused(t, r, claudeOnly("foo"), PluginRoot{"p", plugin})
		if !there(filepath.Join(skill, "SKILL.md")) {
			t.Error("the plugin's own file went")
		}
	})
	sweep := func(t *testing.T, rootOf func(root string) string) {
		r, root := project(t)
		held(t, root, "swept", "claude", "agents")
		before := tree(t, root)
		refused(t, r, RemovalRequest{Name: "swept", Agents: []model.AgentType{model.Cursor}, AllAgents: true},
			PluginRoot{"p", rootOf(root)})
		if tree(t, root) != before {
			t.Error("disk changed")
		}
	}
	t.Run("a sweep reaching another agent's copy", func(t *testing.T) {
		sweep(t, func(root string) string { return slot(root, "claude", "swept") })
	})
	t.Run("a sweep into a plugin root", func(t *testing.T) {
		sweep(t, func(root string) string { return filepath.Join(root, ".claude", "skills") })
	})
	t.Run("a copy appearing after the preflight", func(t *testing.T) {
		r, root := project(t)
		held(t, root, "swept", "agents")
		claude := slot(root, "claude", "swept")
		changeBetween(t, func() { link(t, filepath.Join(root, ".aghub", "swept"), claude) })
		_, err := r.Remove(RemovalRequest{Name: "swept", Agents: []model.AgentType{model.Cursor}, AllAgents: true,
			Plugins: []PluginRoot{{"p", claude}}})
		if wireCode(err) != model.CodeManagedResource || !there(claude) || !there(slot(root, "agents", "swept")) {
			t.Error(err, "\n"+tree(t, root))
		}
	})
}

func TestLockOnlyRemovalPreviewsAndCommitsThePrune(t *testing.T) {
	r, root := project(t)
	lockPath := filepath.Join(root, "skills-lock.json")
	write(t, lockPath, lockOf("1", "orphan"))
	single := func(request RemovalRequest) map[string]any {
		got, err := remove(t, r, "orphan", request).Single("orphan", request.DryRun)
		if err != nil {
			t.Fatal(err)
		}
		return wire(t, got)
	}
	preview := single(dry(of(model.Claude)))
	if _, pruned := preview["pruned_lock_entries"]; pruned || !slices.Equal(preview["would_prune_lock_entries"].([]any), []any{"orphan"}) ||
		!strings.Contains(content(t, lockPath), "orphan") {
		t.Errorf("%v", preview)
	}
	commit := single(of(model.Claude))
	if _, would := commit["would_prune_lock_entries"]; would || !slices.Equal(commit["pruned_lock_entries"].([]any), []any{"orphan"}) ||
		strings.Contains(content(t, lockPath), "orphan") {
		t.Errorf("%v", commit)
	}
}

func TestRemovedAndKeptFoldToPartial(t *testing.T) {
	r, root := project(t)
	held(t, root, "shared-skill", "claude", "agents")
	got, err := remove(t, r, "shared-skill", of(model.Claude, model.Cursor)).Single("shared-skill", false)
	if err != nil || got.Outcome != removalPartial || got.Success {
		t.Errorf("%+v %v", got.RemovalView, err)
	}
	if there(slot(root, "claude", "shared-skill")) || !there(slot(root, "agents", "shared-skill")) ||
		!there(filepath.Join(root, ".aghub", "shared-skill")) {
		t.Error(tree(t, root))
	}
}
