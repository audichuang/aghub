package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skill"
)

// crates/core/src/manager/skill/tests.rs, the tests of add, update and
// format_skill, under their Rust names. Its other tests cover delete, rename,
// prune and enable/disable, which are not ported here.

func TestRustPortManagerSkill(t *testing.T) {
	demo := func(name, description string) model.Skill {
		return model.Skill{Name: name, Description: &description, Tools: []string{}}
	}
	// setup is a Claude project; Load reads its skills folder.
	setup := func(t *testing.T, folder string) (Mutation, string) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
		root := tempDir(t)
		return Mutation{
			Scope: model.WriteScope{ProjectRoot: root}, Log: output.Log{}, Probe: func(model.AgentType) {},
			Load: func(model.AgentType) ([]model.Skill, error) {
				return ReadDirs([]string{filepath.Join(root, folder, "skills")})
			},
		}, root
	}
	read := func(t *testing.T, path string) string {
		t.Helper()
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	mustAdd := func(t *testing.T, m Mutation, agent model.AgentType, s model.Skill) Installed {
		t.Helper()
		done, err := m.Add(agent, s)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	linked := func(t *testing.T, root, slot, name string) {
		t.Helper()
		if !isLink(filepath.Join(root, slot, name)) {
			t.Errorf("%s/%s is not a link", slot, name)
		}
		if read(t, filepath.Join(root, slot, name, "SKILL.md")) != read(t, filepath.Join(root, ".aghub", name, "SKILL.md")) {
			t.Error("the link does not reach the master")
		}
	}
	one := func(t *testing.T, m Mutation) model.Skill {
		t.Helper()
		found, err := m.Load(model.Claude)
		if err != nil || len(found) != 1 {
			t.Fatal(found, err)
		}
		return found[0]
	}

	t.Run("plugin_owned_skill_refuses_update_and_empty_list_fails_open", func(t *testing.T) {
		m, root := setup(t, ".claude")
		dir := filepath.Join(root, ".claude", "skills", "demo-skill")
		md := filepath.Join(dir, "SKILL.md")
		original := "---\nname: demo-skill\ndescription: fixture\n---\n\nbody\n"
		write(t, md, original)
		after := "after"
		_, err := m.Update(model.Claude, one(t, m), Patch{Description: &after}, func() []PluginRoot { return []PluginRoot{{Plugin: "demo-plugin", Path: dir}} })
		if e, ok := err.(*model.Error); !ok || e.Code != model.CodeManagedResource {
			t.Fatal("not refused:", err)
		}
		if read(t, md) != original {
			t.Error("a refused update wrote")
		}
		if _, err := m.Update(model.Claude, one(t, m), Patch{Description: &after}, func() []PluginRoot { return nil }); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(read(t, md), "description: after") {
			t.Error("the edit was not applied")
		}
	})
	// Also add_skill_writes_master_and_symlinks_agent and
	// add_skill_universal_fresh_install_writes_canonical: one entry point here.
	t.Run("add_skill_universal_writes_master_and_symlinks_agent", func(t *testing.T) {
		m, root := setup(t, ".claude")
		mustAdd(t, m, model.Claude, demo("uni-skill", "universal test"))
		if !strings.Contains(read(t, filepath.Join(root, ".aghub", "uni-skill", "SKILL.md")), "universal test") {
			t.Error("the master lacks the description")
		}
		linked(t, root, ".claude/skills", "uni-skill")
	})
	t.Run("add_skill_universal_idempotent_readd_is_noop", func(t *testing.T) {
		m, root := setup(t, ".claude")
		mustAdd(t, m, model.Claude, demo("idem-skill", "idempotent test"))
		before := read(t, filepath.Join(root, ".aghub", "idem-skill", "SKILL.md"))
		if again := mustAdd(t, m, model.Claude, demo("idem-skill", "idempotent test")); !again.AlreadyInstalled {
			t.Error("the re-add reports an install")
		}
		// Rust drops the new text and reports success.
		if _, err := m.Add(model.Claude, demo("idem-skill", "changed")); err == nil {
			t.Error("a re-add with another text must be refused")
		}
		if read(t, filepath.Join(root, ".aghub", "idem-skill", "SKILL.md")) != before {
			t.Error("the re-add wrote")
		}
		linked(t, root, ".claude/skills", "idem-skill")
	})
	t.Run("add_skill_universal_real_conflict_still_errors", func(t *testing.T) {
		m, root := setup(t, ".claude")
		slot := filepath.Join(root, ".claude", "skills", "conflict-skill", "SKILL.md")
		write(t, slot, "foreign")
		if _, err := m.Add(model.Claude, demo("conflict-skill", "conflict test")); err == nil {
			t.Error("a foreign folder in the slot must be an error")
		}
		if read(t, slot) != "foreign" {
			t.Error("the foreign folder was clobbered")
		}
	})
	t.Run("add_skill_manual_create_links_master_not_copy", func(t *testing.T) {
		m, root := setup(t, ".claude")
		if done := mustAdd(t, m, model.Claude, demo("manual-skill", "manual create test")); done.Skill.CanonicalPath == nil {
			t.Error("no canonical_path in the result")
		}
		linked(t, root, ".claude/skills", "manual-skill")
		if one(t, m).CanonicalPath == nil {
			t.Error("the installed skill is not seen as a link")
		}
	})
	t.Run("add_skill_opencode_gets_its_own_referrer_into_the_store", func(t *testing.T) {
		m, root := setup(t, ".opencode")
		if done := mustAdd(t, m, model.OpenCode, demo("native-skill", "native reader test")); done.Skill.CanonicalPath == nil {
			t.Error("no canonical_path in the result")
		}
		linked(t, root, ".opencode/skills", "native-skill")
		if _, err := os.Lstat(filepath.Join(root, ".agents", "skills", "native-skill")); err == nil {
			t.Error("the shared slot was granted too")
		}
		if shared := SharedWith(model.OpenCode, m.Scope); len(shared) != 0 {
			t.Error("shared with", shared)
		}
	})
	t.Run("add_skill_universal_does_not_overwrite_existing_canonical", func(t *testing.T) {
		m, root := setup(t, ".claude")
		md := filepath.Join(root, ".aghub", "preexist", "SKILL.md")
		original := "---\nname: preexist\ndescription: old\n---\nOld content.\n"
		write(t, md, original)
		// Rust links it and reports success, without the new text.
		if _, err := m.Add(model.Claude, demo("preexist", "new")); err == nil {
			t.Error("the new text was dropped without a word")
		}
		if read(t, md) != original {
			t.Error("the master was overwritten")
		}
	})

	t.Run("format_skill_preserves_body", func(t *testing.T) {
		body := "\n# Original Title\n\nInstruction content.\n"
		got := formatSkill(demo("test-skill", "A test"), &body, nil)
		if !strings.HasPrefix(got, "---\n") || !strings.HasSuffix(got, "---\n"+body) {
			t.Errorf("%q", got)
		}
	})
	t.Run("format_skill_generates_placeholder_without_body", func(t *testing.T) {
		if got := formatSkill(model.Skill{Name: "test-skill"}, nil, nil); !strings.Contains(got, "# test-skill") {
			t.Errorf("%q", got)
		}
	})
	t.Run("format_skill_stays_parseable_and_quotes", func(t *testing.T) {
		parse := func(s model.Skill) skill.Skill {
			t.Helper()
			md := filepath.Join(t.TempDir(), "SKILL.md")
			write(t, md, formatSkill(s, nil, nil))
			parsed, err := skill.Parse(md)
			if err != nil {
				t.Fatal(err)
			}
			return parsed
		}
		if got := parse(model.Skill{Name: "test-skill"}); got.Name != "test-skill" || got.Description != "" {
			t.Errorf("%+v", got)
		}
		if got := parse(demo("test", "Source: https://example.com")); got.Description != "Source: https://example.com" {
			t.Errorf("%+v", got)
		}
		version, author := "123", "true"
		got := formatSkill(model.Skill{Name: "test", Version: &version, Author: &author}, nil, nil)
		if !strings.Contains(got, "version: '123'") || !strings.Contains(got, "author: 'true'") {
			t.Errorf("%q", got)
		}
	})

	t.Run("update_skill_preserves_frontmatter_keys_aghub_does_not_model", func(t *testing.T) {
		m, root := setup(t, ".claude")
		md := filepath.Join(root, ".claude", "skills", "keeper", "SKILL.md")
		write(t, md, "---\nname: keeper\ndescription: before\nauthor: someone\nlicense: MIT\nmetadata:\n  team: platform\n  tier: 2\n---\n\nBODY\n")
		current := one(t, m)
		current.Author = nil // a cleared field must not come back from the file
		after := "after"
		if _, err := m.Update(model.Claude, current, Patch{Description: &after}, func() []PluginRoot { return nil }); err != nil {
			t.Fatal(err)
		}
		if got, want := read(t, md), "---\ndescription: after\nlicense: MIT\nmetadata:\n  team: platform\n  tier: 2\nname: keeper\n---\nBODY"; got != want {
			t.Errorf("got %q\nwant %q", got, want)
		}
	})
}
