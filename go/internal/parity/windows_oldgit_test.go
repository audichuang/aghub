//go:build oldgit

package parity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// go-windows.yml runs this with a git from 2016 first on the runs' PATH. The
// oracle fetches without a git program, so the Go build may differ only by
// failing in words that point at git.
func TestOldGit(t *testing.T) {
	old := os.Getenv("AGHUB_PARITY_OLD_GIT")
	if old == "" {
		t.Fatal("AGHUB_PARITY_OLD_GIT is not set")
	}
	up := newUpstream(t)
	rewrite := map[string]string{"https://fixture.invalid/": up.url}
	for _, args := range []string{
		"source diff https://fixture.invalid/o/r.git -g",
		"source diff https://fixture.invalid/o/r.git -g --json",
		"check skills --online --json -g",
	} {
		t.Run(args, func(t *testing.T) {
			base := tempBase(t)
			one := func(name, bin string) result {
				s := newSandbox(t, base, name)
				gitSandbox(s, rewrite)
				s.Vars["PATH"] = old + string(os.PathListSeparator) + filepath.Join(os.Getenv("SystemRoot"), "System32")
				lockGlobal(s, locked{name: "alpha", path: "skills/alpha/SKILL.md", source: "o/r", sourceType: "git", url: "https://fixture.invalid/o/r.git"})
				installGlobal(s, "alpha", skillMD("alpha", "v0"))
				r := s.exec(bin, line(args)...)
				s.wipe()
				r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
				return r
			}
			want := one("o", oracleBin)
			got := one("g", goBin)
			t.Logf("oracle exit %d\n%s%s\ngo exit %d\n%s%s", want.code, want.stdout, want.stderr, got.code, got.stdout, got.stderr)
			// source diff passes on git's words for the option it lacks (clone
			// --no-tags is from git 2.14); check has no place for them and
			// calls the source uncheckable.
			said := strings.Contains(got.stdout+got.stderr, "unknown option")
			uncheckable := strings.HasPrefix(args, "check ") && strings.Contains(got.stdout, `"uncheckable"`)
			if got != want && !said && !uncheckable {
				t.Error("differs from the oracle without saying what git lacks")
			}
		})
	}
}
