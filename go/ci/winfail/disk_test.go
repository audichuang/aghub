//go:build windows && winfail

package winfail

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// volume creates, formats and mounts a virtual disk and returns its root.
func volume(t *testing.T, letter, fsName string, megabytes int) string {
	t.Helper()
	root := letter + `:\`
	if _, err := os.Stat(root); err == nil {
		t.Fatalf("drive %s is taken", letter)
	}
	check(os.MkdirAll(base, 0o755))
	image := filepath.Join(base, letter+".vhdx")
	os.Remove(image)
	diskpart := func(lines ...string) {
		script := filepath.Join(base, letter+".txt")
		check(os.WriteFile(script, []byte(strings.Join(lines, "\r\n")+"\r\n"), 0o644))
		out, err := exec.Command("diskpart", "/s", script).CombinedOutput()
		if err != nil {
			t.Fatalf("diskpart %v: %v: %s", lines, err, out)
		}
	}
	diskpart(fmt.Sprintf(`create vdisk file="%s" maximum=%d type=fixed`, image, megabytes), fmt.Sprintf(`select vdisk file="%s"`, image),
		"attach vdisk", "create partition primary", "format fs="+fsName+" quick label=winfail", "assign letter="+letter)
	t.Cleanup(func() {
		diskpart(fmt.Sprintf(`select vdisk file="%s"`, image), "detach vdisk")
		os.Remove(image)
	})
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("volume %s did not appear: %v", letter, err)
	}
	return root
}

// projectOn puts the project, the data directory and the sources on a volume.
func projectOn(root string) placement {
	return func(w *world) {
		w.project, w.data, w.src = root+"proj", root+"data", root+"src"
		for _, dir := range []string{w.project, w.data, w.src} {
			remove(dir)
		}
		w.extra = append(w.extra, root+"elsewhere")
		remove(root + "elsewhere")
	}
}

// allOn also moves what the profile holds: folders through junctions, the one
// file through a symlink.
func allOn(root string) placement {
	return func(w *world) {
		projectOn(root)(w)
		moved := root + "home"
		remove(moved)
		w.extra = append(w.extra, moved)
		for _, name := range []string{".aghub", ".agents", ".claude", ".codex", ".config"} {
			check(os.MkdirAll(filepath.Join(moved, name), 0o755))
			junction(filepath.Join(moved, name), filepath.Join(home, name))
		}
		check(os.Symlink(filepath.Join(moved, ".claude.json"), filepath.Join(home, ".claude.json")))
	}
}

func junction(target, link string) {
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		panic("mklink /J " + link + " " + target + ": " + string(out))
	}
}

func freeBytes(root string) int64 {
	name, err := windows.UTF16PtrFromString(root)
	check(err)
	var free, total, all uint64
	check(windows.GetDiskFreeSpaceEx(name, &free, &total, &all))
	return int64(free)
}

// full fills the volume until only spare bytes are left.
func full(root string, spare int) fault {
	return fault{fmt.Sprintf("disk full, %d bytes spare", spare), func(w *world, _ string) {
		path := root + "filler"
		f, err := os.Create(path)
		check(err)
		w.undo = append(w.undo, func() { check(os.Remove(path)) })
		defer f.Close()
		size := freeBytes(root)
		for size > 0 && f.Truncate(size) != nil {
			size -= 64 << 10
		}
		_, err = f.Seek(0, 2)
		check(err)
		for chunk := 64 << 10; chunk > 0; {
			if _, err := f.Write(make([]byte, chunk)); err != nil {
				chunk /= 2
			}
		}
		info, err := f.Stat()
		check(err)
		check(f.Truncate(max(info.Size()-int64(spare), 0)))
		if free := freeBytes(root); free > int64(spare)+64<<10 {
			panic(fmt.Sprintf("the volume did not fill: %d bytes free, wanted %d", free, spare))
		}
	}}
}

// padded grows every seeded file past what NTFS keeps inside its file table, so
// that rewriting one needs clusters.
func padded(c command, size int) command {
	files := map[string]string{}
	filler := strings.Repeat("x", size)
	for path, content := range c.files {
		switch {
		case strings.HasSuffix(path, "SKILL.md"), strings.HasSuffix(path, ".md"):
			content += "\n" + filler + "\n"
		case strings.HasSuffix(path, ".toml"):
			content += "\n# " + filler + "\n"
		case strings.HasSuffix(path, "opencode.json"):
			content = "// " + filler + "\n" + content
		case strings.HasSuffix(path, ".json"):
			content = strings.Replace(content, "{", `{"padding": "`+filler+`",`, 1)
		}
		files[path] = content
	}
	c.files = files
	return c
}

// noSpace is how a run says the volume is full: Windows, SQLite, or the fake
// claude.
var noSpace = regexp.MustCompile(`(?i)os error 112\b|not enough space|disk is full|disk I/O error`)

// TestDiskFull runs every write on a volume with a few bytes to none left.
func TestDiskFull(t *testing.T) {
	r := newReport(t, "full disk (NTFS virtual disk)")
	root := volume(t, "Q", "ntfs", 64)
	table := []string{"", "| command | runs per build | Go refused for space | Rust refused for space | Go's words |", "|---|---|---|---|---|"}
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			c := padded(c, 12000)
			ref := clean(t, r, c, allOn(root))
			if !ref.ported {
				return
			}
			var refused, rustRefused int
			var said string
			spares := []int{0, 4096, 8192, 12288, 16384, 24576, 32768, 65536, 131072}
			for _, spare := range spares {
				ours, rust := scenario(t, r, c, ref, full(root, spare), "$D", allOn(root))
				if ours.res.code != 0 && noSpace.MatchString(ours.res.stderr+ours.res.stdout) {
					refused++
					said, _, _ = strings.Cut(strings.TrimSpace(ours.res.stderr+ours.res.stdout), "\n")
				}
				if rust.res.code != 0 && noSpace.MatchString(rust.res.stderr+rust.res.stdout) {
					rustRefused++
				}
			}
			row := fmt.Sprintf("| %s | %d | %d | %d | %s |", c.name, len(spares), refused, rustRefused, clip(strings.ReplaceAll(said, "|", "/")))
			t.Log(row)
			table = append(table, row)
			if refused == 0 {
				r.fail(c.name, "no run of this build ran out of space, so the full disk was not tested")
			}
		})
	}
	r.t = t
	r.extraSummaries = table
}
