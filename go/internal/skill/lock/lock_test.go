package lock

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/jsonc"
)

// TestMain points every global path at a temp dir before any test runs.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lock-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", dir)
	os.Setenv("USERPROFILE", dir)
	os.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	Warnf = func(string, ...any) {}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// isolate gives one test its own state home.
func isolate(t *testing.T) { t.Setenv("XDG_STATE_HOME", t.TempDir()) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

func put(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), 0o644))
}

func ptr(s string) *string { return &s }

func entry() GlobalEntry {
	return GlobalEntry{Source: "owner/repo", SourceType: "github", SourceURL: "https://github.com/owner/repo",
		SkillFolderHash: "hash", InstalledAt: "2024-01-01T00:00:00Z", UpdatedAt: "2024-01-01T00:00:00Z"}
}

func localEntry() LocalEntry {
	return LocalEntry{Source: "org/repo", SourceType: "github", ComputedHash: "abc123"}
}

// The exact bytes serde_json::to_string_pretty + "\n" produces: field order,
// BTreeMap order for skills and unknown fields, preserved order inside them.
func TestGlobalLockBytes(t *testing.T) {
	isolate(t)
	put(t, GlobalPath(), `{"zeta":{"b":1,"a":[]},"alpha":[1.50,1e2,-0,18446744073709551615,1e30,1e-7,{}],
"lastSelectedAgents":[],"dismissed":{"other":true,"findSkillsPrompt":null},
"skills":{"b":{"updatedAt":"u","installedAt":"i","skillFolderHash":"","sourceUrl":"<&> \u0001\u2028é","sourceType":"git","source":"s","y":null,"x":"1","ref":null},
"a":{"source":"s","sourceType":"t","sourceUrl":"u","ref":"r","skillPath":"p","skillFolderHash":"f","contentHash":"c","refCommit":"o","installedAt":"i","updatedAt":"u","pluginName":"n"}},
"version":3}`)
	l, err := ReadGlobalChecked()
	must(t, err)
	must(t, WriteGlobal(l))
	want := `{
  "version": 3,
  "skills": {
    "a": {
      "source": "s",
      "sourceType": "t",
      "sourceUrl": "u",
      "ref": "r",
      "skillPath": "p",
      "skillFolderHash": "f",
      "contentHash": "c",
      "refCommit": "o",
      "installedAt": "i",
      "updatedAt": "u",
      "pluginName": "n"
    },
    "b": {
      "source": "s",
      "sourceType": "git",
      "sourceUrl": "<&> \u0001` + "\u2028é" + `",
      "skillFolderHash": "",
      "installedAt": "i",
      "updatedAt": "u",
      "x": "1",
      "y": null
    }
  },
  "dismissed": {
    "other": true
  },
  "lastSelectedAgents": [],
  "alpha": [
    1.5,
    100.0,
    -0.0,
    18446744073709551615,
    1e+30,
    1e-7,
    {}
  ],
  "zeta": {
    "b": 1,
    "a": []
  }
}
`
	if got := read(t, GlobalPath()); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestUnreadableLocks(t *testing.T) {
	const e = `"source":"s","sourceType":"t","sourceUrl":"u","skillFolderHash":"","installedAt":"i","updatedAt":"u"`
	for name, content := range map[string]string{
		"merge conflict":      "<<<<<<< HEAD\n{}",
		"missing skills":      `{"version":3}`,
		"string version":      `{"version":"3","skills":{}}`,
		"float version":       `{"version":3.0,"skills":{}}`,
		"duplicate field":     `{"version":3,"version":3,"skills":{}}`,
		"missing entry field": `{"version":3,"skills":{"a":{}}}`,
		"wrong type":          `{"version":3,"skills":{"a":{` + e + `,"ref":1}}}`,
		"lone surrogate":      `{"version":3,"skills":{},"x":"\ud800"}`,
		"number range":        `{"version":3,"skills":{},"x":1e400}`,
		"trailing data":       `{"version":3,"skills":{}} x`,
		"BOM":                 "\ufeff{\"version\":3,\"skills\":{}}",
		"not UTF-8":           "{\"version\":3,\"skills\":{}}\xff",
		"old v2 missing":      `{"version":2,"skills":{"a":{}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			put(t, GlobalPath(), content)
			if got := ReadGlobal(); len(got.Skills) != 0 || got.Version != 3 {
				t.Errorf("fail-open read = %+v", got)
			}
			err := ModifyGlobal(func(l *GlobalFile) { l.Skills["new"] = entry() })
			var own *Error
			if !errors.As(err, &own) || own.Kind != KindInvalidData {
				t.Fatalf("modify error = %v", err)
			}
			if _, err := ReadGlobalChecked(); err == nil || !strings.Contains(err.Error(), "its contents cannot be reported") {
				t.Errorf("checked read error = %v", err)
			}
			if EnsureWritable(true, "") == nil {
				t.Error("EnsureWritable accepted it")
			}
			if read(t, GlobalPath()) != content {
				t.Error("the lock was rewritten")
			}
		})
	}
}

func TestModifyErrorText(t *testing.T) {
	root := t.TempDir()
	put(t, LocalPath(root), "{")
	err := ModifyLocal(root, func(*LocalFile) {})
	want := "the skill lock file skills-lock.json is not valid JSON; refusing to overwrite it. Resolve it (unresolved merge conflict?) and retry."
	if err == nil || err.Error() != want {
		t.Errorf("got %v", err)
	}
	put(t, LocalPath(root), "\xff")
	_, err = ReadLocalChecked(root)
	want = "the skill lock file skills-lock.json exists but could not be read (invalid data); its contents cannot be reported. Resolve it (unresolved merge conflict?) and retry."
	if err == nil || err.Error() != want {
		t.Errorf("got %v", err)
	}
}

func TestEmptyLockIsFresh(t *testing.T) {
	root := t.TempDir()
	put(t, LocalPath(root), "")
	must(t, ModifyLocal(root, func(l *LocalFile) { l.Skills["newcomer"] = localEntry() }))
	if _, ok := ReadLocal(root).Skills["newcomer"]; !ok {
		t.Error("an empty lock must not block writes")
	}
}

func TestPaths(t *testing.T) {
	sep := string(os.PathSeparator)
	t.Setenv("XDG_STATE_HOME", "state")
	if got := GlobalPath(); got != "state"+sep+"skills"+sep+".skill-lock.json" {
		t.Error(got)
	}
	os.Unsetenv("XDG_STATE_HOME")
	if got := GlobalPath(); !strings.HasSuffix(got, ".agents"+sep+".skill-lock.json") {
		t.Error(got)
	}
	if got := LocalPath("project"); got != "project"+sep+"skills-lock.json" {
		t.Error(got)
	}
	if got := LocalPath(""); !filepath.IsAbs(got) {
		t.Error(got)
	}
}

func TestOldVersionWipes(t *testing.T) {
	isolate(t)
	old := entry().object()
	lock := jsonc.NewObject("version", jsonc.Number("2"), "skills", jsonc.NewObject("stale", old))
	put(t, GlobalPath(), string(encode(lock)))
	checked, err := ReadGlobalChecked()
	must(t, err)
	if len(checked.Skills) != 0 || len(ReadGlobal().Skills) != 0 {
		t.Error("a pre-v3 lock must read as empty")
	}
}

func TestAddSkill(t *testing.T) {
	isolate(t)
	first := entry()
	first.Ref, first.PluginName = ptr("main"), ptr("some-plugin")
	first.Extra = map[string]any{"pinnedRef": "v1", "providerData": "old"}
	replaced, err := AddSkill("s", first)
	must(t, err)
	if replaced != nil {
		t.Error("a new entry replaces nothing")
	}
	created := ReadGlobal().Skills["s"]
	if created.InstalledAt == "" || created.InstalledAt != created.UpdatedAt || !strings.HasSuffix(created.InstalledAt, "+00:00") {
		t.Errorf("timestamps: %+v", created)
	}
	time.Sleep(2 * time.Millisecond)
	second := entry()
	second.Ref, second.SkillFolderHash = ptr("v2"), "hash2"
	second.Extra = map[string]any{"providerData": "new"}
	replaced, err = AddSkill("s", second)
	must(t, err)
	if replaced == nil || *replaced.Ref != "main" {
		t.Fatalf("receipt = %+v", replaced)
	}
	got := GetSkill("s")
	if got.InstalledAt != created.InstalledAt || got.UpdatedAt == created.UpdatedAt || got.SkillFolderHash != "hash2" ||
		*got.PluginName != "some-plugin" || *got.Ref != "v2" {
		t.Errorf("entry = %+v", got)
	}
	if !reflect.DeepEqual(got.Extra, map[string]any{"pinnedRef": "v1", "providerData": "new"}) {
		t.Errorf("extra = %v", got.Extra)
	}
	third := entry()
	third.PluginName = ptr("new-plugin")
	_, err = AddSkill("s", third)
	must(t, err)
	if *GetSkill("s").PluginName != "new-plugin" {
		t.Error("an explicit plugin name wins")
	}
	removed, err := RemoveSkill("s")
	must(t, err)
	if !removed || GetSkill("s") != nil {
		t.Error("remove")
	}
	if removed, _ = RemoveSkill("s"); removed {
		t.Error("removed twice")
	}
}

func TestGlobalAccessors(t *testing.T) {
	isolate(t)
	if IsPromptDismissed("findSkillsPrompt") || LastSelectedAgents() != nil {
		t.Fatal("fresh lock")
	}
	must(t, DismissPrompt("findSkillsPrompt"))
	must(t, SaveSelectedAgents([]string{"claude", "cursor"}))
	if !IsPromptDismissed("findSkillsPrompt") || !reflect.DeepEqual(*LastSelectedAgents(), []string{"claude", "cursor"}) {
		t.Error("not saved")
	}
	a, c := entry(), entry()
	c.Source = "other/repo"
	for name, e := range map[string]GlobalEntry{"skill-a": a, "skill-b": a, "skill-c": c} {
		_, err := AddSkill(name, e)
		must(t, err)
	}
	want := map[string][]string{"owner/repo": {"skill-a", "skill-b"}, "other/repo": {"skill-c"}}
	if got := SkillsBySource(); !reflect.DeepEqual(got, want) {
		t.Error(got)
	}
}

func TestRetain(t *testing.T) {
	isolate(t)
	for _, name := range []string{"keep", "gone", "My Skill", "İstanbul"} {
		_, err := AddSkill(name, entry())
		must(t, err)
	}
	removed, err := RetainSkills(map[string]bool{"keep": true, "my-skill": true, "stanbul": true})
	must(t, err)
	if !reflect.DeepEqual(removed, []string{"gone"}) || len(ReadGlobal().Skills) != 3 {
		t.Error(removed)
	}

	root := t.TempDir()
	keep := localEntry()
	keep.SkillPath = ptr("skills/keep/SKILL.md")
	for name, e := range map[string]LocalEntry{"keep": keep, "gone": localEntry()} {
		_, err := AddLocalSkill(name, e, root)
		must(t, err)
	}
	removed, err = RetainLocalSkills(map[string]bool{"keep": true}, root)
	must(t, err)
	if !reflect.DeepEqual(removed, []string{"gone"}) || !reflect.DeepEqual(ReadLocal(root).Skills, map[string]LocalEntry{"keep": {
		Source: "org/repo", SourceType: "github", ComputedHash: "abc123", SkillPath: keep.SkillPath, Extra: map[string]any{}}}) {
		t.Error(removed, ReadLocal(root).Skills)
	}
}

func TestNoopDoesNotRewrite(t *testing.T) {
	isolate(t)
	const compact = `{"version":3,"skills":{}}`
	put(t, GlobalPath(), compact)
	must(t, ModifyGlobal(func(*GlobalFile) {}))
	removed, err := RetainSkills(nil)
	must(t, err)
	if len(removed) != 0 || read(t, GlobalPath()) != compact {
		t.Error("an unchanged lock must keep its bytes")
	}
}

func TestAtomicWrite(t *testing.T) {
	isolate(t)
	path := GlobalPath()
	// The legacy fixed temp name must not matter.
	must(t, os.MkdirAll(strings.TrimSuffix(path, ".json")+".json.tmp", 0o755))
	put(t, path, "before")
	must(t, os.Chmod(path, 0o640))
	witness := path + ".witness"
	must(t, os.Link(path, witness))
	must(t, AtomicWrite(path, []byte("after")))
	if read(t, path) != "after" || read(t, witness) != "before" {
		t.Error("the file must be replaced by rename, not rewritten in place")
	}
	info, err := os.Stat(path)
	must(t, err)
	if os.PathSeparator == '/' && info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %o", info.Mode().Perm())
	}
}

// The write fails, and must not leave the target behind as a directory. Windows
// drops the separator and writes the file, as the Rust build does there.
func TestAtomicWriteTrailingSeparator(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"out.json/", "out.json//", "out.json/.", "out.json/./"} {
		if runtime.GOOS == "windows" {
			must(t, AtomicWrite(dir+"/"+name, []byte(name)))
			if got := read(t, filepath.Join(dir, "out.json")); got != name {
				t.Errorf("%s: wrote %q", name, got)
			}
			continue
		}
		if AtomicWrite(dir+"/"+name, []byte("x")) == nil {
			t.Errorf("%s: no error", name)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
			t.Fatalf("%s left %v (%v)", name, left, err)
		}
	}
}

func TestConcurrentModifyLosesNothing(t *testing.T) {
	isolate(t)
	done := make(chan error)
	for i := range 16 {
		go func() {
			_, err := AddSkill("skill-"+string(rune('a'+i)), entry())
			done <- err
		}()
	}
	for range 16 {
		must(t, <-done)
	}
	if n := len(ReadGlobal().Skills); n != 16 {
		t.Errorf("%d entries", n)
	}
}

func TestTypescriptFixtures(t *testing.T) {
	fixture := func(name string) string { return read(t, filepath.Join("..", "testdata", name+".json")) }
	sameJSON := func(a, b string) bool {
		var x, y any
		must(t, json.Unmarshal([]byte(a), &x))
		must(t, json.Unmarshal([]byte(b), &y))
		return reflect.DeepEqual(x, y)
	}
	for name, skills := range map[string]map[string]LocalEntry{
		"local-lock-simple": {"my-skill": {Source: "npm-package", SourceType: "node_modules", ComputedHash: "abc123"}},
		"local-lock-sorted": {
			"zebra-skill": {Source: "z", SourceType: "github", ComputedHash: "z"},
			"alpha-skill": {Source: "a", SourceType: "github", ComputedHash: "a"},
		},
	} {
		root := t.TempDir()
		must(t, WriteLocal(&LocalFile{Version: 1, Skills: skills}, root))
		raw := read(t, LocalPath(root))
		if !sameJSON(raw, fixture(name)) || !strings.HasSuffix(raw, "}\n") {
			t.Errorf("%s: %s", name, raw)
		}
		parsed, err := decodeLocal([]byte(fixture(name)))
		must(t, err)
		if parsed.Version != 1 || len(parsed.Skills) != len(skills) {
			t.Errorf("%s: %+v", name, parsed)
		}
	}
	l, err := decodeGlobal([]byte(fixture("global-lock-with-timestamps")))
	must(t, err)
	e := l.Skills["github-skill"]
	if e.Source != "owner/repo" || *e.SkillPath != "skills/my-skill" || e.SkillFolderHash != "def456" ||
		e.InstalledAt != "2024-01-01T00:00:00.000Z" || e.UpdatedAt != "2024-01-02T00:00:00.000Z" {
		t.Errorf("%+v", e)
	}
	npx, err := decodeGlobal([]byte(fixture("global-lock-npx-written")))
	must(t, err)
	out := string(npx.encode())
	if npx.Skills["alpha"].ContentHash != nil || !strings.Contains(out, `"version": 3`) ||
		!strings.Contains(out, `"skillFolderHash": "aaaa`) || strings.Contains(out, "contentHash") {
		t.Error(out)
	}
}

func TestEntryHelpers(t *testing.T) {
	e := entry()
	e.SkillFolderHash, e.InstalledAt, e.UpdatedAt = "gh-tree-sha", "first", "old"
	if !e.ApplyContentHash("source-sha", "now") || *e.ContentHash != "source-sha" || e.SkillFolderHash != "" ||
		e.UpdatedAt != "now" || e.InstalledAt != "first" {
		t.Errorf("%+v", e)
	}
	if e.ApplyContentHash("source-sha", "later") || e.UpdatedAt != "now" {
		t.Error("no bump when nothing changed")
	}
	e.SkillFolderHash = "stale"
	if !e.ApplyContentHash("source-sha", "later") || e.SkillFolderHash != "" {
		t.Error("a stale folder hash must be cleared")
	}
	l := localEntry()
	if l.ApplyComputedHash("abc123") || !l.ApplyComputedHash("new") || l.ComputedHash != "new" {
		t.Error("ApplyComputedHash")
	}
	for in, want := range map[int]string{0: "", 120_000_000: ".120", 120_300_000: ".120300", 1: ".000000001"} {
		got := rfc3339(time.Date(2026, 1, 2, 3, 4, 5, in, time.UTC))
		if got != "2026-01-02T03:04:05"+want+"+00:00" {
			t.Error(got)
		}
	}
}
