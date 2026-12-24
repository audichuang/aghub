package skills

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeSkill(t *testing.T, dir, name string) string {
	t.Helper()
	write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: d\n---\n")
	return dir
}

// link makes a directory link: a junction on Windows, which needs no privilege.
func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

// tempDir is a temp dir with its links resolved, as macOS needs.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReadDirsWalksGroupsAndMarksLinks(t *testing.T) {
	root := tempDir(t)
	dir := filepath.Join(root, "skills")
	writeSkill(t, filepath.Join(dir, "b"), "b")
	writeSkill(t, filepath.Join(dir, "group", "a"), "a")
	link(t, writeSkill(t, filepath.Join(root, "store", "c"), "c"), filepath.Join(dir, "c"))
	other := filepath.Join(root, "other")
	writeSkill(t, filepath.Join(other, "b"), "b")

	got, err := ReadDirs([]string{dir, filepath.Join(root, "absent"), other})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range got {
		names = append(names, s.Name)
		if linked := s.CanonicalPath != nil; linked != (s.Name == "c") {
			t.Errorf("%s: canonical_path set = %v", s.Name, linked)
		}
	}
	if !slices.Equal(names, []string{"a", "b", "c"}) {
		t.Fatalf("names = %v", names)
	}
	if !strings.Contains(*got[1].SourcePath, "skills") {
		t.Errorf("the first dir must win: %s", *got[1].SourcePath)
	}
}

func TestStripPrefixComparesComponents(t *testing.T) {
	for _, c := range []struct {
		path, base, rest string
		ok               bool
	}{
		{"/h/u/x//y", "/h/u", "x//y", true},
		{"/h/u/./x", "/h/u/", "x", true},
		{"/h/user2/x", "/h/u", "", false},
		{"/h/u", "/h/u", "", true},
		{"rel/x", "/rel", "", false},
	} {
		rest, ok := stripPrefix(c.path, c.base)
		if rest != c.rest || ok != c.ok {
			t.Errorf("stripPrefix(%q, %q) = %q, %v", c.path, c.base, rest, ok)
		}
	}
}

func TestClassifyShape(t *testing.T) {
	root := tempDir(t)
	store := filepath.Join(root, ".aghub")
	master := writeSkill(t, filepath.Join(store, "foo"), "foo")
	agent := filepath.Join(root, "agent")
	at := func(name string) string { return filepath.Join(agent, name) }
	link(t, master, at("conformant"))
	link(t, at("conformant"), at("chain"))
	link(t, writeSkill(t, filepath.Join(root, "other", "foo"), "foo"), at("foreign"))
	link(t, filepath.Join(root, "gone"), at("dangling"))
	writeSkill(t, at("fork"), "foo")
	write(t, filepath.Join(at("category"), "note.txt"), "x")
	write(t, at("file"), "x")
	link(t, store, filepath.Join(root, "aliased"))
	link(t, master, filepath.Join(store, "linked-master"))
	write(t, filepath.Join(store, "file-master"), "x")

	for _, c := range []struct {
		referrer, master string
		want             Shape
	}{
		{at("conformant"), master, ShapeConformant},
		{at("absent"), master, ShapeAbsent},
		{at("chain"), master, ShapeChain},
		{at("foreign"), master, ShapeForeignTarget},
		{at("dangling"), master, ShapeDangling},
		{at("dangling"), filepath.Join(store, "none"), ShapeDangling},
		{at("fork"), master, ShapeForkedCopy},
		{at("fork"), filepath.Join(store, "none"), ShapeUnmigratedCopy},
		{at("category"), master, ShapeForeignDir},
		{at("file"), master, ShapeReferrerIsNotADir},
		{filepath.Join(root, "aliased", "foo"), master, ShapeAliasedMaster},
		{at("conformant"), filepath.Join(store, "linked-master"), ShapeMasterIsLink},
		{at("conformant"), filepath.Join(store, "file-master"), ShapeMasterIsNotADir},
	} {
		if got, _ := ClassifyShape(c.referrer, c.master); got != c.want {
			t.Errorf("ClassifyShape(%s, %s) = %d, want %d", c.referrer, c.master, got, c.want)
		}
	}
}

func TestSourceDisplayAndHealth(t *testing.T) {
	for _, c := range []struct {
		source, kind, label string
		updatable           bool
	}{
		{"owner/repo", "github", "owner/repo", true},
		{"u", "GitLab", "GitLab:u", true},
		{"/tmp/x", "local", "local", false},
		{"", "github", "local", false},
		{"bun.com", "mintlify", "mintlify:bun.com", false},
	} {
		label, updatable := sourceDisplay(c.source, c.kind)
		if label != c.label || updatable != c.updatable {
			t.Errorf("sourceDisplay(%q, %q) = %q, %v", c.source, c.kind, label, updatable)
		}
	}
	for _, c := range []struct {
		tracked bool
		master  MasterState
		valid   bool
		want    string
	}{
		{true, MasterDir, true, "ok"},
		{true, MasterMissing, false, "orphan-lock"},
		{false, MasterDir, true, "untracked"},
		{true, MasterDir, false, "invalid-skill"},
		{true, MasterLink, false, "master-is-symlink"},
	} {
		if got := healthOf(c.tracked, c.master, c.valid); got != c.want {
			t.Errorf("healthOf(%v, %s, %v) = %s", c.tracked, c.master, c.valid, got)
		}
	}
}

func TestBuildRows(t *testing.T) {
	store := tempDir(t)
	writeSkill(t, filepath.Join(store, "pdf-tools"), "PDF Tools")
	writeSkill(t, filepath.Join(store, "foo"), "bar")
	writeSkill(t, filepath.Join(store, "grp", "sub"), "sub")
	writeSkill(t, filepath.Join(store, "loose"), "loose")
	writeSkill(t, filepath.Join(store, ".quarantine", "q"), "q")
	path := "x/SKILL.md"
	rows := buildRows("global", store, map[string]locked{
		"PDF Tools": {"o/r", "github", &path},
		"ghost":     {"o/r", "github", &path},
	})
	var got []string
	for _, r := range rows {
		got = append(got, r.Skill+" "+r.Health+" "+string(r.Master))
		if r.Updatable != (r.Skill == "PDF Tools") {
			t.Errorf("%s: updatable = %v", r.Skill, r.Updatable)
		}
	}
	want := []string{"PDF Tools ok dir", "foo invalid-skill dir", "ghost orphan-lock missing",
		"grp invalid-skill dir", "loose untracked dir"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}

func TestLinkAudit(t *testing.T) {
	root := tempDir(t)
	store := filepath.Join(root, ".aghub")
	// Antigravity writes .agents/skills and also reads .agent/skills.
	link(t, writeSkill(t, filepath.Join(store, "foo"), "foo"), filepath.Join(root, ".agent", "skills", "foo"))
	audit := func(name string, agent model.AgentType, tracked bool) LinkAudit {
		return auditLinks(name, store, root, model.ProjectOnly, []model.AgentType{agent}, tracked)
	}

	found := audit("foo", model.Antigravity, true)
	if found.State != verified || found.Agents[0].State != Linked ||
		!strings.Contains(filepath.ToSlash(*found.Agents[0].Path), ".agent/skills") {
		t.Errorf("a referrer in a compat dir is linked there: %+v", found.Agents[0])
	}
	if a := audit("gone", model.Codex, false); a.State != issues || a.Agents[0].State != Missing {
		t.Errorf("no master at all is missing: %+v", a)
	}
	if a := audit("foo", model.Claude, true); a.State != verified || a.Agents[0].State != Withheld {
		t.Errorf("an empty slot beside a tracked master is withheld: %+v", a)
	}
	if a := audit("foo", model.Claude, false); a.State != issues || a.Agents[0].State != OrphanMaster {
		t.Errorf("beside an untracked one it is a leftover: %+v", a)
	}
	if got := RealPathConflict.Label(); got != "real-path-conflict" {
		t.Errorf("label = %s", got)
	}
}

func TestDecodeUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	write(t, path, `{"skillUsage":{"a":{"usageCount":3,"lastUsedAt":5},"b":{},"c":[2,null],
		"neg":{"usageCount":-1},"float":{"usageCount":1.5},"null":{"usageCount":null},
		"text":{"lastUsedAt":"x"},"three":[1,2,3],"num":7}}`)
	got := readUsage(path)
	if len(got) != 3 || got["a"].Count != 3 || *got["a"].LastUsed != 5 || got["b"].Count != 0 || got["c"].Count != 2 {
		t.Fatalf("readUsage = %+v", got)
	}
	if got := readUsage(path + ".absent"); len(got) != 0 {
		t.Fatalf("a missing file has no counts: %+v", got)
	}
}

func TestRefuseOwned(t *testing.T) {
	root := tempDir(t)
	plugin := filepath.Join(root, "plugin")
	owned := writeSkill(t, filepath.Join(plugin, "skills", "foo"), "foo")
	link(t, filepath.Join(plugin, "skills"), filepath.Join(root, "agent_skills"))
	link(t, owned, filepath.Join(root, "other_skills", "bar"))
	roots := []PluginRoot{{"p", plugin}}

	err := RefuseOwned(roots, filepath.Join(root, "agent_skills", "foo"), "foo", "delete")
	coded, ok := err.(*model.Error)
	if !ok || coded.Code != model.CodeManagedResource {
		t.Fatalf("a plugin dir reached through a linked parent is owned: %v", err)
	}
	// Unlinking a leaf link deletes no plugin file.
	if err := RefuseOwned(roots, filepath.Join(root, "other_skills", "bar"), "bar", "delete"); err != nil {
		t.Fatal(err)
	}
	if err := RefuseOwned(nil, owned, "foo", "delete"); err != nil {
		t.Fatal(err)
	}
}
