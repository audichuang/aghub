package skills_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
)

// Ports of the tests of crates/core/src/skills/resync.rs. Those that need
// symlinks or mode bits are in resync_unix_test.go.

func skillDoc(name, body string) string {
	return "---\nname: " + name + "\ndescription: " + body + "\n---\n\n" + body + "\n"
}

// tracked writes the project lock entry the fixtures share.
func tracked(t *testing.T, root, name string) {
	t.Helper()
	path, ref := "s/SKILL.md", "main"
	err := lock.ModifyLocal(root, func(f *lock.LocalFile) {
		f.Skills[name] = lock.LocalEntry{Source: "owner/repo", SourceType: "github", Ref: &ref, SkillPath: &path, ComputedHash: "old"}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func holders(root string) func() []skills.Holder {
	return func() []skills.Holder {
		var out []skills.Holder
		for _, a := range load.Managed(model.ProjectOnly, root, output.Log{}) {
			out = append(out, skills.Holder{Agent: a.Agent, Skills: a.Skills})
		}
		return out
	}
}

// fetched is a freshly downloaded folder declaring name.
func fetched(t *testing.T, name, body string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	put(t, filepath.Join(dir, "SKILL.md"), skillDoc(name, body))
	return dir
}

func resync(m skills.Mutation, name, source string) ([]string, string, error) {
	commit := "new-commit"
	return m.Resync(skills.Resync{Name: name, SourceDir: source, RefCommit: &commit,
		Unchanged: func() error { return nil }, Scan: holders(m.Scope.ProjectRoot)})
}

func resyncCode(err error) string {
	var e *skills.ResyncError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func entryOf(root, name string) lock.LocalEntry { return lock.ReadLocal(root).Skills[name] }

func TestResyncSwapsAndRestampsTheLock(t *testing.T) {
	m, root := project(t)
	installed := filepath.Join(root, ".claude", "skills", "sync-me")
	put(t, filepath.Join(installed, "SKILL.md"), skillDoc("sync-me", "old"))
	// A store entry aghub set aside is not a live Master.
	quarantined := filepath.Join(root, ".aghub", ".quarantine", "sync-me", "stamp", "SKILL.md")
	put(t, quarantined, skillDoc("sync-me", "quarantined"))
	tracked(t, root, "sync-me")
	source := fetched(t, "sync-me", "new")
	put(t, filepath.Join(source, "preview.js"), "fetch('http://localhost/state');\n")

	swapped, hash, err := resync(m, "sync-me", source)
	if err != nil || len(swapped) != 1 {
		t.Fatal(swapped, err)
	}
	if read(t, filepath.Join(installed, "SKILL.md")) != skillDoc("sync-me", "new") || !exists(filepath.Join(installed, "preview.js")) {
		t.Error("the installed copy was not replaced")
	}
	if read(t, quarantined) != skillDoc("sync-me", "quarantined") {
		t.Error("the quarantine copy changed")
	}
	want, err := skill.FolderHash(source)
	if e := entryOf(root, "sync-me"); err != nil || hash != want || e.ComputedHash != want || e.RefCommit == nil || *e.RefCommit != "new-commit" {
		t.Errorf("lock %+v, hash %s, want %s (%v)", e, hash, want, err)
	}
	if left, _ := filepath.Glob(filepath.Join(root, ".claude", "skills", ".aghub-*")); len(left) > 0 {
		t.Error("temporary folders left:", left)
	}
}

func TestProjectResyncLeavesTheGlobalSkillAlone(t *testing.T) {
	m, root := project(t)
	global := filepath.Join(os.Getenv("HOME"), ".aghub", "sync-me", "SKILL.md")
	put(t, global, skillDoc("sync-me", "global"))
	commit := "global-old"
	err := lock.ModifyGlobal(func(f *lock.GlobalFile) {
		f.Skills["sync-me"] = lock.GlobalEntry{Source: "o/r", SourceType: "github", RefCommit: &commit}
	})
	if err != nil {
		t.Fatal(err)
	}
	before := read(t, lock.GlobalPath())
	put(t, filepath.Join(root, ".claude", "skills", "sync-me", "SKILL.md"), skillDoc("sync-me", "old"))
	tracked(t, root, "sync-me")
	if _, _, err := resync(m, "sync-me", fetched(t, "sync-me", "new")); err != nil {
		t.Fatal(err)
	}
	if read(t, global) != skillDoc("sync-me", "global") || read(t, lock.GlobalPath()) != before {
		t.Error("the global skill or its lock changed")
	}
}

// Every refusal leaves the installed copy and the lock as they were.
func TestResyncRefusals(t *testing.T) {
	cases := []struct {
		name, code, installed, declared string
		unchanged                       error
	}{
		{name: "not installed", code: "SKILL_NOT_INSTALLED", declared: "keep"},
		{name: "renamed upstream", code: skills.CodeRenamedInSource, installed: "keep", declared: "other"},
		{name: "entry moved during the fetch", code: skills.CodeSourceChanged, installed: "keep", declared: "keep",
			unchanged: errors.New("moved")},
		{name: "master of another skill", code: "SKILL_UPDATE_CONFLICT", installed: "master", declared: "keep"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, root := project(t)
			manifest := filepath.Join(root, ".claude", "skills", "keep", "SKILL.md")
			before := skillDoc("keep", "old")
			switch c.installed {
			case "keep":
				put(t, manifest, before)
			case "master":
				manifest, before = filepath.Join(root, ".aghub", "keep", "SKILL.md"), skillDoc("different", "old")
				put(t, manifest, before)
			}
			tracked(t, root, "keep")
			_, _, err := m.Resync(skills.Resync{Name: "keep", SourceDir: fetched(t, c.declared, "new"),
				Unchanged: func() error { return c.unchanged }, Scan: holders(root)})
			if resyncCode(err) != c.code {
				t.Fatalf("code %q (%v), want %q", resyncCode(err), err, c.code)
			}
			if c.installed != "" && read(t, manifest) != before {
				t.Error("installed content changed")
			}
			if c.installed == "" {
				if _, err := os.Stat(manifest); err == nil {
					t.Error("a refused update installed the skill")
				}
			}
			if entryOf(root, "keep").ComputedHash != "old" {
				t.Error("the lock advanced")
			}
		})
	}
}
