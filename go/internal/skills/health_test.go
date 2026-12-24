package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// Ports of the unit tests of skills/health.rs that skills_test.go does not
// hold; subtests are named after the Rust test. Those that need a symlink are
// in health_unix_test.go.

func TestBuildRowsCases(t *testing.T) {
	path := "x/SKILL.md"
	tracked := func(name string) map[string]locked { return map[string]locked{name: {"owner/repo", "github", &path}} }
	manifest := func(name string) string { return "---\nname: " + name + "\ndescription: valid\n---\n" }
	for _, c := range []struct {
		name  string
		files map[string]string
		lock  map[string]locked
		want  []string // skill, health, master, updatable
	}{
		{"build_rows_marks_untracked_unsanitized_skill_name", map[string]string{"pdf-tools": manifest("PDF Tools")}, nil,
			[]string{"PDF Tools untracked dir false"}},
		{"build_rows_nested_skill_in_group_dir_produces_no_phantom_row",
			map[string]string{"grp/sub": manifest("sub"), "sub": manifest("other")}, nil,
			[]string{"grp invalid-skill dir false", "sub invalid-skill dir false"}},
		{"build_rows_malformed_sibling_does_not_affect_healthy_untracked_skill",
			map[string]string{"pdf-tools": manifest("PDF Tools"), "broken": "not: valid: yaml: [{{"}, nil,
			[]string{"PDF Tools untracked dir false", "broken invalid-skill dir false"}},
		// One row: the folder is not an untracked duplicate of the lock's.
		{"build_rows_lock_entry_whose_frontmatter_sanitizes_to_the_folder_is_ok",
			map[string]string{"pdf-tools": manifest("Pdf-Tools")}, tracked("PDF Tools"), []string{"PDF Tools ok dir true"}},
		{"tracked_skill_is_updatable_only_with_path_and_valid_master/invalid",
			map[string]string{"tracked": "not frontmatter"}, tracked("tracked"), []string{"tracked invalid-skill dir false"}},
		{"tracked_skill_is_updatable_only_with_path_and_valid_master/no path",
			map[string]string{"tracked": manifest("tracked")}, map[string]locked{"tracked": {"owner/repo", "github", nil}},
			[]string{"tracked ok dir false"}},
		{"tracked_skill_is_updatable_only_with_path_and_valid_master/valid",
			map[string]string{"tracked": manifest("tracked")}, tracked("tracked"), []string{"tracked ok dir true"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := tempDir(t)
			for dir, content := range c.files {
				write(t, filepath.Join(store, dir, "SKILL.md"), content)
			}
			var got []string
			for _, r := range buildRows("global", store, c.lock) {
				updatable := " false"
				if r.Updatable {
					updatable = " true"
				}
				got = append(got, r.Skill+" "+r.Health+" "+string(r.Master)+updatable)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("rows %q, want %q", got, c.want)
			}
		})
	}
}

// updatable and linkAudit are part of the released --json schema.
func TestDoctorRowJSON(t *testing.T) {
	rows := buildRows("global", filepath.Join(t.TempDir(), "none"), map[string]locked{"x": {"o/r", "github", nil}})
	encoded, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"updatable":false`, `"linkAudit":{"state":"notRequested"}`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("%s lacks %s", encoded, want)
		}
	}
}

func TestNativeReaderIsMissingWhenTheMasterIsAbsent(t *testing.T) {
	root := tempDir(t)
	audit := auditLinks("gone", filepath.Join(root, ".agents", "skills"), root, model.ProjectOnly, []model.AgentType{"codex"}, false)
	if audit.State != issues || audit.Agents[0].State != Missing {
		t.Fatalf("%+v", audit)
	}
	if got, want := filepath.ToSlash(*audit.Agents[0].Path), filepath.ToSlash(filepath.Join(root, ".codex/skills/gone")); got != want {
		t.Errorf("path %s, want %s", got, want)
	}
}

const projectLockEntry = `{"source":"o/r","sourceType":"github","computedHash":"h"}`

func reportProject(t *testing.T, root string, agents ...model.AgentType) []Row {
	t.Helper()
	rows, err := Report(model.WriteScope{ProjectRoot: root}, agents)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestReportLowercaseManifestIsOK(t *testing.T) {
	root := tempDir(t)
	write(t, filepath.Join(root, ".aghub", "lower", "skill.md"), "---\nname: lower\ndescription: test\n---\n")
	write(t, filepath.Join(root, "skills-lock.json"), `{"version":1,"skills":{"lower":`+projectLockEntry+`}}`)
	if rows := reportProject(t, root); len(rows) != 1 || rows[0].Health != "ok" {
		t.Errorf("%+v", rows)
	}
}

func TestReportUnreadableLockFailsClosed(t *testing.T) {
	root := tempDir(t)
	path := filepath.Join(root, "skills-lock.json")
	write(t, path, "not json at all")
	_, err := Report(model.WriteScope{ProjectRoot: root}, nil)
	if err == nil || !strings.Contains(err.Error(), "could not be read") {
		t.Errorf("err = %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "not json at all" {
		t.Errorf("the lock was rewritten: %q", got)
	}
}
