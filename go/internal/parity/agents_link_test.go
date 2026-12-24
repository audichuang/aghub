package parity

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Rust renames agents.json.tmp over agents.json, so a symlinked file becomes a
// regular one and a private mode is reset. The Go build keeps both: the one
// expected difference, spelled out here.
func TestAgentsFileKeepsLinkAndMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix only: mode bits and symlinks")
	}
	const old = `{"enabled":["claude"]}`
	for _, linked := range []bool{true, false} {
		t.Run(map[bool]string{true: "symlinked", false: "private"}[linked], func(t *testing.T) {
			base := tempBase(t)
			one := func(name, bin string) (result, os.FileInfo, string) {
				s := newSandbox(t, base, name)
				path := filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json")
				file := path
				if linked {
					file = filepath.Join(s.Root, "dotfiles", "agents.json")
				}
				s.write(file, old)
				if err := os.Chmod(file, 0o600); err != nil {
					t.Fatal(err)
				}
				if linked {
					s.symlink(file, path)
				}
				r := s.exec(bin, line("agents enable codex --json")...)
				r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
				info, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				text, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				return r, info, string(text)
			}
			want, rustInfo, rustFile := one("o", oracleBin)
			got, info, file := one("g", goBin)
			if got != want || got.code != 0 {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
			if !rustInfo.Mode().IsRegular() || rustInfo.Mode() == 0o600 || linked != (rustFile == old) {
				t.Errorf("the oracle no longer resets the file: %v %s", rustInfo.Mode(), rustFile)
			}
			if linked != (info.Mode()&os.ModeSymlink != 0) || file == old {
				t.Errorf("go: %v %s", info.Mode(), file)
			}
			if target, err := os.Stat(filepath.Join(base, "g", "app", "agents.json")); err != nil || target.Mode() != 0o600 {
				t.Errorf("go: mode %v %v", target, err)
			}
		})
	}
}
