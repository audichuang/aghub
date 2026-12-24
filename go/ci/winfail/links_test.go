//go:build windows && winfail

package winfail

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
)

// linked puts the state a command runs on behind a link, or breaks one.
type linked struct {
	name string
	// make replaces path; away is a folder for what moves, on the same or
	// another volume.
	make  func(path, away string)
	other bool // away is on another volume
}

// move takes path to away and returns where it went.
func move(path, away string) string {
	check(os.MkdirAll(away, 0o755))
	to := filepath.Join(away, filepath.Base(path))
	if filepath.VolumeName(path) == filepath.VolumeName(to) {
		check(os.Rename(path, to))
		return to
	}
	info, err := os.Stat(path)
	check(err)
	if info.IsDir() {
		check(os.CopyFS(to, os.DirFS(path)))
	} else {
		data, err := os.ReadFile(path)
		check(err)
		check(os.WriteFile(to, data, 0o644))
	}
	remove(path)
	return to
}

var fileLinks = []linked{
	{name: "file symlink", make: func(path, away string) { to := move(path, away); check(os.Symlink(to, path)) }},
	{name: "relative file symlink", make: func(path, away string) {
		to := move(path, away)
		rel, err := filepath.Rel(filepath.Dir(path), to)
		check(err)
		check(os.Symlink(rel, path))
	}},
	{name: "hard link", make: func(path, away string) {
		check(os.MkdirAll(away, 0o755))
		check(os.Link(path, filepath.Join(away, "twin")))
	}},
	{name: "symlink to another drive", other: true, make: func(path, away string) { to := move(path, away); check(os.Symlink(to, path)) }},
	{name: "broken symlink", make: func(path, away string) {
		check(os.Remove(path))
		check(os.Symlink(filepath.Join(away, "gone"), path))
	}},
}

var dirLinks = []linked{
	{name: "junction", make: func(path, away string) { junction(move(path, away), path) }},
	{name: "folder symlink", make: func(path, away string) { to := move(path, away); check(os.Symlink(to, path)) }},
	{name: "junction to another drive", other: true, make: func(path, away string) { junction(move(path, away), path) }},
	{name: "broken junction", make: func(path, away string) {
		to := move(path, away)
		junction(to, path)
		check(os.Rename(to, to+".moved"))
	}},
}

// compare runs c on both builds after arrange and wants the same answer and the
// same files. A refusal must leave no scratch file.
func compare(t *testing.T, r *report, where string, c command, arrange func(*world), place ...placement) {
	t.Helper()
	r.cases++
	one := func(bin string) (result, tree, tree) {
		w := newWorld(t, place...)
		defer w.close()
		w.setup(c)
		if arrange != nil {
			arrange(w)
		}
		before := w.snapshot()
		res := w.run(bin, c.args)
		return res, before, w.snapshot()
	}
	rust, _, rustAfter := one(oracleBin)
	ours, before, after := one(goBin)
	for path := range after {
		if before[path] == "" && after[path] != "dir" && temporary.MatchString(path[strings.LastIndex(path, "/")+1:]) {
			r.fail(where, "left %s\ngo %s", path, ours)
		}
	}
	if rust != ours || diff(rustAfter, after) != "" {
		r.fail(where, "differs from Rust\nrust %s\ngo %s\n%s", rust, ours, diff(rustAfter, after))
	}
	r.note(map[bool]string{true: "both builds succeed", false: "both builds or one refuse"}[rust.code == 0 && ours.code == 0], where)
}

// TestLinks: config files, skill folders and stores behind links.
func TestLinks(t *testing.T) {
	r := newReport(t, "junctions, symlinks, hard links, broken links, another drive")
	other := volume(t, "R", "ntfs", 64)
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			ref := clean(t, r, c)
			if !ref.ported {
				return
			}
			files, dirs := targets(ref)
			// What the run creates is behind a link through its folders.
			for _, p := range ref.written {
				for i := strings.LastIndex(p, "/"); i > 0; i = strings.LastIndex(p[:i], "/") {
					if d := p[:i]; ref.before[d] == "dir" {
						dirs = append(dirs, d)
					}
				}
			}
			slices.Sort(dirs)
			dirs = slices.Compact(dirs)
			for _, group := range []struct {
				targets []string
				kinds   []linked
			}{{files, fileLinks}, {dirs, dirLinks}} {
				for _, target := range group.targets {
					// The database is not something anyone links.
					if target == "~" || target == "$D/"+inference.FileName || target == "$W" ||
						strings.HasPrefix(ref.before[target], "link ") {
						continue
					}
					for _, kind := range group.kinds {
						// No command starts in a folder that is not there.
						if target == "$P" && kind.name == "broken junction" {
							continue
						}
						compare(t, r, c.name+" | "+kind.name+" | "+target, c, func(w *world) {
							path := w.real(target)
							if _, err := os.Lstat(path); err != nil {
								return
							}
							away := filepath.Join(w.root, "elsewhere", "moved")
							outside := ""
							switch {
							case kind.other:
								outside = other + "elsewhere"
							case filepath.VolumeName(path) != filepath.VolumeName(away):
								// The profile is on C:, the world is not, and a
								// relative or hard link cannot cross.
								outside = filepath.VolumeName(path) + `\winfail-moved`
							}
							if outside != "" {
								away = outside
								remove(away)
								w.extra = append(w.extra, away)
								w.undo = append(w.undo, func() { remove(away) })
							}
							kind.make(path, away)
						})
					}
				}
			}
		})
	}
	r.t = t
}

// TestNoLinksVolume: a project on a volume that cannot hold links.
func TestNoLinksVolume(t *testing.T) {
	for letter, fsName := range map[string]string{"S": "fat32", "T": "exfat"} {
		t.Run(fsName, func(t *testing.T) {
			r := newReport(t, "project and data directory on "+fsName)
			root := volume(t, letter, fsName, 100)
			for _, c := range commands {
				t.Run(c.name, func(t *testing.T) {
					r.t = t
					if slices.ContainsFunc(c.prep, func(line string) bool { return strings.HasPrefix(line, "-p ") }) {
						r.note("cannot be set up here: the Rust build refuses the install it starts from", c.name)
						return
					}
					probe := newWorld(t, projectOn(root))
					probe.setup(c)
					res := probe.run(goBin, c.args)
					probe.close()
					if strings.Contains(res.stderr, "not implemented in the Go build yet") {
						return
					}
					compare(t, r, c.name, c, nil, projectOn(root))
				})
			}
			r.t = t
		})
	}
}
