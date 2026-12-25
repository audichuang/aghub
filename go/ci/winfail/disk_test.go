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
		t.Helper()
		script := filepath.Join(base, letter+".txt")
		check(os.WriteFile(script, []byte(strings.Join(lines, "\r\n")+"\r\n"), 0o644))
		out, err := exec.Command("diskpart", "/s", script).CombinedOutput()
		// diskpart itself can crash on the way out, after it did the work.
		if err != nil && !strings.Contains(string(out), "successfully detached") {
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
		check(f.Close())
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

// bulky makes what a command writes too large to sit in room it already has:
// NTFS keeps a small file inside its file table, and a rewrite that drops a
// comment gets small.
func bulky(c command) command {
	big := strings.Repeat("v", 20000)
	switch c.family {
	case "mcp", "skill":
		c = heavy(c)
	case "subagent":
		c.args = strings.Replace(c.args, "do+it", big, 1)
	default:
		return padded(c, 12000)
	}
	files := map[string]string{}
	for path, content := range c.files {
		// What transfer and reconcile copy, and the instructions of a sub-agent.
		content = strings.Replace(content, "值", big, 1)
		content = strings.Replace(content, "Be brief.", big, 1)
		files[path] = content
	}
	c.files = files
	return c
}

// tooSmall names the commands whose writes need no new cluster, so that a full
// volume cannot refuse them: each must then succeed whole, which scenario
// checks.
var tooSmall = map[string]string{
	"sub-agent delete": "renames and removes a file",
	"agents disable":   "agents.json is a few dozen bytes, kept inside the file table",
	"agents enable":    "agents.json is a few dozen bytes, kept inside the file table",
}

// misreported names the commands where both builds word a failed copy as
// something else: the disk is then shown to be the cause by the same run
// succeeding once there is room.
var misreported = map[string]string{
	"skill add from":    "Resource already exists: skill 'pk'",
	"skill add project": "Resource already exists: skill 'pk'",
}

// TestDiskFull runs every write on a volume with a few bytes to none left.
func TestDiskFull(t *testing.T) {
	r := newReport(t, "full disk (NTFS virtual disk)")
	root := volume(t, "Q", "ntfs", 64)
	table := []string{"", "| command | runs per build | Go refused for space | Rust refused for space | exit codes go/rust by spare | Go's words |", "|---|---|---|---|---|---|"}
	spares := []int{0, 4096, 8192, 12288, 16384, 24576, 32768, 65536, 131072, 512 << 10, 1 << 20, 3 << 19, 4 << 20}
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			c := bulky(c)
			ref := clean(t, r, c, allOn(root))
			if !ref.ported {
				return
			}
			var refused, rustRefused int
			var said, other string
			var first, last result
			var codes []string
			for _, spare := range spares {
				ours, rust := scenario(t, r, c, ref, full(root, spare), "$D", allOn(root))
				codes = append(codes, fmt.Sprintf("%d/%d", ours.res.code, rust.res.code))
				if spare == spares[0] {
					first = ours.res
				}
				last = ours.res
				if ours.res.code != 0 && noSpace.MatchString(ours.res.stderr+ours.res.stdout) {
					refused++
					said, _, _ = strings.Cut(strings.TrimSpace(ours.res.stderr+ours.res.stdout), "\n")
				} else if ours.res.code != 0 && other == "" {
					other = ours.res.String()
					t.Log("refused for another reason: " + other)
				}
				if rust.res.code != 0 && noSpace.MatchString(rust.res.stderr+rust.res.stdout) {
					rustRefused++
				}
			}
			note := clip(strings.ReplaceAll(said, "|", "/"))
			if refused == 0 {
				words := misreported[c.name]
				switch {
				case tooSmall[c.name] != "":
					note = "cannot be refused: " + tooSmall[c.name]
				case words != "" && first.code != 0 && strings.Contains(first.stderr, words) && last.code == 0:
					note = "DEFECT shared with Rust: out of space is reported as \"" + words + "\"; succeeds with room"
				default:
					r.fail(c.name, "no run of this build ran out of space, so the full disk was not tested: %s", strings.Join(codes, " "))
				}
			}
			row := fmt.Sprintf("| %s | %d | %d | %d | %s | %s |", c.name, len(spares), refused, rustRefused, strings.Join(codes, " "), note)
			t.Log(row)
			table = append(table, row)
		})
	}
	r.t = t
	r.extraSummaries = table
}
