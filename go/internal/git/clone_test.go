package git

import (
	"os"
	"path/filepath"
	"testing"
)

// Clones write a worktree, so the user's core.autocrlf and the repo's
// .gitattributes apply, as in gix checkout. Object reads stay raw.
func TestCloneHonoursAutocrlf(t *testing.T) {
	origin := t.TempDir()
	writeT(t, origin+"/.gitattributes", "*.sh text eol=lf\n*.bat text eol=crlf\n*.dat -text\n")
	for _, name := range []string{"plain.txt", "a.sh", "a.bat", "a.dat"} {
		writeT(t, filepath.Join(origin, name), "x\n")
	}
	gitT(t, origin, "init", "-q", "-b", "main")
	gitT(t, origin, "add", "-A")
	gitT(t, origin, "commit", "-q", "-m", "init")
	gitT(t, origin, "tag", "v1")

	for setting, plain := range map[string]string{"true": "x\r\n", "input": "x\n", "false": "x\n"} {
		t.Run(setting, func(t *testing.T) {
			config := filepath.Join(t.TempDir(), "gitconfig")
			writeT(t, config, "[core]\n\tautocrlf = "+setting+"\n")
			t.Setenv("GIT_CONFIG_GLOBAL", config)
			want := map[string]string{"plain.txt": plain, "a.sh": "x\n", "a.bat": "x\r\n", "a.dat": "x\n"}
			// A branch is checked out by clone, a tag by a separate checkout.
			for _, branch := range []*string{nil, new("refs/tags/v1")} {
				dest := filepath.Join(t.TempDir(), "d")
				check(t, cloneInto(fileURL(origin), dest, branch))
				for name, content := range want {
					if got := string(must(os.ReadFile(filepath.Join(dest, name)))); got != content {
						t.Errorf("%v %s = %q, want %q", branch != nil, name, got, content)
					}
				}
			}

			g, snap := resolveT(t, origin)
			staged := filepath.Join(t.TempDir(), "s")
			check(t, g.Materialize(snap, []string{""}, staged))
			for name := range want {
				if got := string(must(os.ReadFile(filepath.Join(staged, name)))); got != "x\n" {
					t.Errorf("staged %s = %q", name, got)
				}
			}
		})
	}
}
