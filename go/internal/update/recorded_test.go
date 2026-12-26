package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
)

// Skills the Rust build installed: their recorded hash is of a source folder with
// a metadata.json, which no copy has and no mark mentions. Only the recorded
// commit tells the user's edits from that.
func TestEditsOfSkillsInstalledByRust(t *testing.T) {
	const added = "my edit\n"
	for _, c := range []struct {
		name          string
		rename, crlf  bool
		editedBefore  bool // the rename, if any
		editedAfter   bool
		keepsMetadata bool // so does the new version of the source
		unknownCommit bool
		edited        bool
	}{
		{name: "the source drops the file"},
		{name: "the source drops the file, CRLF", crlf: true},
		{name: "the same, edited", editedBefore: true, edited: true},
		{name: "the source keeps the file, edited", keepsMetadata: true, editedBefore: true, edited: true},
		{name: "renamed", rename: true},
		{name: "renamed, CRLF", rename: true, crlf: true},
		{name: "renamed, the source keeps the file", rename: true, keepsMetadata: true},
		{name: "edited, then renamed", rename: true, editedBefore: true, keepsMetadata: true, edited: true},
		{name: "renamed, then edited", rename: true, editedAfter: true, keepsMetadata: true, edited: true},
		// No proof either way: the files are kept.
		{name: "the recorded commit is gone", unknownCommit: true, edited: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			scope, temp := isolated(t), t.TempDir()
			t.Setenv("TMPDIR", temp)
			t.Setenv("TMP", temp)
			remote(t, map[string]string{"skills/alpha": manifestOf("alpha", "v1")})
			served := filepath.Join(filepath.Dir(os.Getenv("GIT_CONFIG_GLOBAL")), "o", "r.git")
			push := func() string {
				t.Helper()
				var out []byte
				for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "y"}, {"rev-parse", "HEAD"}} {
					cmd := exec.Command("git", append([]string{"-C", served}, args...)...)
					var err error
					if out, err = cmd.CombinedOutput(); err != nil {
						t.Fatalf("git %v: %v: %s", args, err, out)
					}
				}
				return strings.TrimSpace(string(out))
			}
			metadata := filepath.Join(served, "skills", "alpha", "metadata.json")
			writeFile(t, metadata, "{}")
			commit := push()
			hash, err := skill.FolderHash(filepath.Dir(metadata))
			if err != nil {
				t.Fatal(err)
			}
			if c.unknownCommit {
				commit = strings.Repeat("ab", 20)
			}

			name, path := "alpha", "skills/alpha/SKILL.md"
			text := manifestOf(name, "v1")
			if c.crlf {
				text = strings.ReplaceAll(text, "\n", "\r\n")
			}
			if c.editedBefore {
				text += added
			}
			copied := filepath.Join(scope.ProjectRoot, ".claude", "skills", name, "SKILL.md")
			writeFile(t, copied, text)
			lockRemote(t, scope, name, path)
			if err := lock.ModifyLocal(scope.ProjectRoot, func(f *lock.LocalFile) {
				e := f.Skills[name]
				e.ComputedHash, e.RefCommit = hash, &commit
				f.Skills[name] = e
			}); err != nil {
				t.Fatal(err)
			}
			m := mutation(scope)
			if c.rename {
				for _, to := range []string{"other", "mine"} { // twice: the second goes by the first's mark
					var current model.Skill
					for _, h := range scanner(scope, nil)() {
						for _, s := range h.Skills {
							if h.Agent == model.Claude && s.Name == name {
								current = s
							}
						}
					}
					if _, err := m.Update(model.Claude, current, skills.Patch{Name: &to}, func() []skills.PluginRoot { return nil }); err != nil {
						t.Fatal(err)
					}
					name, copied = to, filepath.Join(scope.ProjectRoot, ".claude", "skills", to, "SKILL.md")
				}
			}
			if c.editedAfter {
				data, err := os.ReadFile(copied)
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, copied, string(data)+added)
			}

			writeFile(t, filepath.Join(served, filepath.FromSlash(path)), manifestOf("alpha", "v2"))
			if !c.keepsMetadata {
				if err := os.Remove(metadata); err != nil {
					t.Fatal(err)
				}
			}
			push()
			deps := gitDeps(t, nil)
			plan, err := deps.PlanSync(fixtureURL, scope, nil)
			if err != nil {
				t.Fatal(err)
			}
			plan.Tree.Remove()
			if len(plan.Rows) != 1 || plan.Rows[0].Name != name || plan.Rows[0].Edited != c.edited {
				t.Fatalf("the report: %+v", plan.Rows)
			}
			before, _ := os.ReadFile(copied)
			row := deps.ApplyLocked(m, []string{name}, nil, scanner(scope, nil))[0]
			after, _ := os.ReadFile(copied)
			if !c.edited {
				if row.Err != nil || !strings.Contains(string(after), "v2") {
					t.Fatalf("the user changed nothing: %v\n%s", row.Err, after)
				}
			} else if resync, ok := row.Err.(*skills.ResyncError); !ok || resync.Code != skills.CodeLocallyEdited || string(after) != string(before) {
				t.Fatalf("the edit is not kept: %v\n%s", row.Err, after)
			}
			if left, _ := filepath.Glob(filepath.Join(temp, ".tmp*")); len(left) != 0 {
				t.Fatal("left behind: ", left)
			}
		})
	}
}
