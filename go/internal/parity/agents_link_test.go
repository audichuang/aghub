package parity

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/audichuang/aghub/go/internal/testhome"
)

// Rust renames agents.json.tmp over agents.json, so a symlinked file becomes a
// regular one and a private mode is reset. The Go build keeps both: the one
// expected difference, spelled out here.
// A dangling link into a folder that exists is written through and stays, where
// Rust replaces it. One that leads nowhere writable is replaced, as in Rust.
func TestAgentsFileDanglingLink(t *testing.T) {
	for _, c := range []struct {
		name, target string
		kept         bool
	}{
		{"folder exists", "dotfiles/agents.json", true},
		{"folder missing", "nodir/agents.json", false},
		{"folder read only", "ro/agents.json", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := tempBase(t)
			one := func(name, bin string) (result, os.FileMode, string) {
				s := newSandbox(t, base, name)
				path := filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json")
				target := filepath.Join(s.Root, c.target)
				for _, dir := range []string{"dotfiles", "ro"} {
					s.write(filepath.Join(s.Root, dir, "keep"), "")
				}
				ro := filepath.Join(s.Root, "ro")
				testhome.Restrict(t, ro, 0o500)
				s.symlink(target, path)
				r := s.exec(bin, line("agents disable claude")...)
				r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
				info, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				text, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(target); name == "g" && c.kept != (err == nil) {
					t.Errorf("target: %v", err)
				}
				return r, info.Mode(), string(text)
			}
			want, rustMode, rustText := one("o", oracleBin)
			got, mode, text := one("g", goBin)
			if got != want || got.code != 0 || text != rustText {
				t.Errorf("got %+v %q\nwant %+v %q", got, text, want, rustText)
			}
			if !rustMode.IsRegular() || c.kept != (mode&os.ModeSymlink != 0) || !c.kept && mode != rustMode {
				t.Errorf("modes: go %v, rust %v", mode, rustMode)
			}
		})
	}
}

// A read-only target is no obstacle to Rust, which replaces the link. The Go
// build replaces the target, or like Rust the link when it can not; the mode stays.
func TestAgentsFileReadOnlyTarget(t *testing.T) {
	for name, dirMode := range map[string]os.FileMode{"file": 0o700, "file and folder": 0o500} {
		t.Run(name, func(t *testing.T) {
			base := tempBase(t)
			one := func(name, bin string) (r result, link, target os.FileMode, text string) {
				s := newSandbox(t, base, name)
				path, file := filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json"), filepath.Join(s.Root, "dotfiles", "a.json")
				s.write(file, `{"enabled":["claude","codex"]}`)
				s.symlink("../dotfiles/a.json", path)
				testhome.Restrict(t, file, 0o400)
				testhome.Restrict(t, filepath.Dir(file), dirMode)
				r = s.exec(bin, line("agents disable codex")...)
				r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
				linkInfo, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				fileInfo, err := os.Stat(file)
				if err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return r, linkInfo.Mode(), fileInfo.Mode(), string(data)
			}
			want, rustLink, _, rustText := one("o", oracleBin)
			got, link, target, text := one("g", goBin)
			if got != want || got.code != 0 || text != rustText {
				t.Errorf("got %+v %q\nwant %+v %q", got, text, want, rustText)
			}
			readOnly := os.FileMode(0o400)
			if runtime.GOOS == "windows" {
				readOnly = 0o444 // all it reports of a read-only file
			}
			// Windows cannot rename over a read-only file, so the link goes there too.
			if kept := dirMode == 0o700 && runtime.GOOS != "windows"; !rustLink.IsRegular() || kept != (link&os.ModeSymlink != 0) || !kept && link != readOnly || target != readOnly {
				t.Errorf("modes: go %v and %v, rust %v", link, target, rustLink)
			}
		})
	}
}

// Rust needs to write its temporary file beside agents.json, link or not.
func TestAgentsFileReadOnlyDataDir(t *testing.T) {
	const old = `{"enabled":["claude","codex"]}`
	for _, args := range []string{"agents disable codex", "agents enable cursor", "agents disable all --json"} {
		t.Run(args, func(t *testing.T) {
			base := tempBase(t)
			one := func(name, bin string) result {
				s := newSandbox(t, base, name)
				dir, file := s.Vars["AGHUB_DATA_DIR"], filepath.Join(s.Root, "dotfiles", "a.json")
				s.write(file, old)
				s.symlink("../dotfiles/a.json", filepath.Join(dir, "agents.json"))
				testhome.Restrict(t, dir, 0o555)
				r := s.exec(bin, line(args)...)
				r.stdout, r.stderr = s.normalize(r.stdout), s.normalize(r.stderr)
				if text, err := os.ReadFile(file); err != nil || string(text) != old {
					t.Errorf("%s: target is %q, %v", name, text, err)
				}
				return r
			}
			want, got := one("o", oracleBin), one("g", goBin)
			if got != want || got.code != 1 {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

// kept is what an OS keeps of a file mode: Windows only the read-only bit.
func kept(mode os.FileMode) os.FileMode {
	if runtime.GOOS == "windows" {
		return mode & 0o200
	}
	return mode
}

func TestAgentsFileKeepsLinkAndMode(t *testing.T) {
	const old = `{"enabled":["claude"]}`
	for name, mode := range map[string]os.FileMode{"symlinked": 0o600, "private": 0o600, "read only": 0o444} {
		t.Run(name, func(t *testing.T) {
			linked := name == "symlinked"
			if runtime.GOOS == "windows" && name == "read only" {
				// Neither build can rename over a read-only file, and what is
				// left behind must not stop the next write. Files differ: Rust
				// leaves agents.json.tmp and takes no lock.
				checkWrite(t, skillWriteCase{outputOnly: true, fixture: all(put("app/agents.json", old), skillReadOnly("app/agents.json", mode)), steps: []skillStep{
					run("agents enable codex --json"),
					change(func(s *sandbox) {
						if text, err := os.ReadFile(filepath.Join(s.Root, "app", "agents.json")); err != nil || string(text) != old {
							t.Errorf("a refused write changed the file: %s %v", text, err)
						}
					}),
					change(skillReadOnly("app/agents.json", 0o644)),
					run("agents enable codex --json"),
				}})
				return
			}
			base := tempBase(t)
			one := func(name, bin string) (result, os.FileInfo, string) {
				s := newSandbox(t, base, name)
				path := filepath.Join(s.Vars["AGHUB_DATA_DIR"], "agents.json")
				file := path
				if linked {
					file = filepath.Join(s.Root, "dotfiles", "agents.json")
				}
				s.write(file, old)
				if err := os.Chmod(file, mode); err != nil {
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
			if !rustInfo.Mode().IsRegular() || runtime.GOOS != "windows" && rustInfo.Mode() == mode || linked != (rustFile == old) {
				t.Errorf("the oracle no longer resets the file: %v %s", rustInfo.Mode(), rustFile)
			}
			if linked != (info.Mode()&os.ModeSymlink != 0) || file == old {
				t.Errorf("go: %v %s", info.Mode(), file)
			}
			if target, err := os.Stat(filepath.Join(base, "g", "app", "agents.json")); err != nil || kept(target.Mode()) != kept(mode) {
				t.Errorf("go: mode %v %v", target, err)
			}
		})
	}
}
