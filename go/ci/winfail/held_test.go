//go:build windows && winfail

package winfail

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	shareR   = windows.FILE_SHARE_READ
	shareRW  = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	shareAll = shareRW | windows.FILE_SHARE_DELETE
)

// open holds path open the way another program would, letting others do share.
func open(path string, share uint32) windows.Handle {
	name, err := windows.UTF16PtrFromString(path)
	check(err)
	h, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	check(err)
	return h
}

// hold keeps path open until the run ends, or for only "after".
func hold(share uint32, after time.Duration) func(*world, string) {
	return func(w *world, path string) {
		h := open(path, share)
		if after == 0 {
			w.undo = append(w.undo, func() { windows.CloseHandle(h) })
			return
		}
		done := make(chan struct{})
		go func() {
			time.Sleep(after)
			windows.CloseHandle(h)
			close(done)
		}()
		w.undo = append(w.undo, func() { <-done })
	}
}

// byteLock takes an exclusive lock on the whole file, as a database or an
// editor does.
func byteLock(after time.Duration) func(*world, string) {
	return func(w *world, path string) {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
		check(err)
		check(windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, ^uint32(0), ^uint32(0), &windows.Overlapped{}))
		if after == 0 {
			w.undo = append(w.undo, func() { f.Close() })
			return
		}
		done := make(chan struct{})
		go func() {
			time.Sleep(after)
			f.Close()
			close(done)
		}()
		w.undo = append(w.undo, func() { <-done })
	}
}

// sleeper starts image in dir and keeps it alive.
func sleeper(w *world, image, dir string) {
	cmd := exec.Command(image)
	cmd.Env = append(os.Environ(), sleepEnv+"=1")
	cmd.Dir = dir
	check(cmd.Start())
	w.undo = append(w.undo, func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
}

var fileHolds = []fault{
	{"held, no sharing", hold(0, 0)},
	{"held, read sharing only", hold(shareR, 0)},
	{"held, no delete sharing", hold(shareRW, 0)},
	{"held, all sharing", hold(shareAll, 0)},
	{"byte range locked", byteLock(0)},
	{"held with no sharing for 1s", hold(0, time.Second)},
	{"held with no delete sharing for 1s", hold(shareRW, time.Second)},
}

var dirHolds = []fault{
	{"folder held, no sharing", hold(0, 0)},
	{"folder held, no delete sharing", hold(shareRW, 0)},
	{"a process works in the folder", func(w *world, path string) {
		self, err := os.Executable()
		check(err)
		sleeper(w, self, path)
	}},
	{"a running exe in the folder", func(w *world, path string) {
		self, err := os.Executable()
		check(err)
		in, err := os.Open(self)
		check(err)
		defer in.Close()
		image := filepath.Join(path, "tool.exe")
		out, err := os.Create(image)
		check(err)
		_, err = io.Copy(out, in)
		check(err)
		check(out.Close())
		// Registered first, so it runs after the process is gone.
		w.undo = append(w.undo, func() {
			for range 100 {
				if os.Remove(image) == nil {
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
		sleeper(w, image, w.root)
	}},
}

// TestHeld: another process holds what a write needs.
func TestHeld(t *testing.T) {
	r := newReport(t, "files and folders held by another process")
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			ref := clean(t, r, c)
			if !ref.ported {
				return
			}
			files, dirs := targets(ref)
			for _, target := range files {
				for _, f := range fileHolds {
					// A link to a folder opens as the folder, which has no bytes.
					if f.name == "byte range locked" && strings.HasPrefix(ref.before[target], "link ") {
						continue
					}
					scenario(t, r, c, ref, f, target)
				}
			}
			for _, target := range dirs {
				for _, f := range dirHolds {
					scenario(t, r, c, ref, f, target)
				}
			}
			// The lock every mutation takes, shared by both builds.
			lockPath := "~/.agents/.aghub-mutation.lock"
			scenario(t, r, c, ref, fault{"mutation lock held for 1s", func(w *world, _ string) {
				check(os.MkdirAll(filepath.Join(home, ".agents"), 0o755))
				byteLock(time.Second)(w, filepath.Join(home, ".agents", ".aghub-mutation.lock"))
			}}, lockPath)
		})
	}
	r.t = t
}

// TestGlobalWriteLock pins a defect both builds share: with XDG_STATE_HOME
// unset, as on any user's machine, no global MCP or sub-agent write succeeds on
// Windows. The global lock and the lock of the home as a project are one file
// spelled two ways ("C:\..." and "\\?\C:\..."), so the process waits for itself.
func TestGlobalWriteLock(t *testing.T) {
	r := newReport(t, "global MCP and sub-agent writes without XDG_STATE_HOME")
	for _, args := range []string{"add mcps -n new -c npx", "add sub-agents -n new -d x --instruction y"} {
		run := func(bin string) (result, tree, tree) {
			w := newWorld(t)
			defer w.close()
			w.write("~/.claude.json", claudeJSON)
			before := w.snapshot()
			res := w.run(bin, args)
			return res, before, w.snapshot()
		}
		rust, _, rustAfter := run(oracleBin)
		ours, before, after := run(goBin)
		r.cases++
		switch {
		case rust != ours || diff(rustAfter, after) != "":
			r.fail(args, "differs from Rust\nrust %s\ngo %s\n%s", rust, ours, diff(rustAfter, after))
		case ours.code == 0 || !strings.Contains(ours.stderr, "timed out waiting for the skill mutation lock"):
			r.fail(args, "the shared defect changed: %s", ours)
		case before["~/.claude.json"] != after["~/.claude.json"]:
			r.fail(args, "refused, but ~/.claude.json changed")
		default:
			r.note("DEFECT shared with Rust: every such write times out on its own lock", args)
		}
	}
}

// TestLockTimeout: a mutation lock that stays taken is a clear error.
func TestLockTimeout(t *testing.T) {
	r := newReport(t, "mutation lock never released")
	seen := map[string]bool{}
	for _, c := range commands {
		if seen[c.family] {
			continue
		}
		seen[c.family] = true
		ref := clean(t, r, c)
		if !ref.ported {
			continue
		}
		scenario(t, r, c, ref, fault{"mutation lock held for good", func(w *world, _ string) {
			check(os.MkdirAll(filepath.Join(home, ".agents"), 0o755))
			byteLock(0)(w, filepath.Join(home, ".agents", ".aghub-mutation.lock"))
		}}, "~/.agents/.aghub-mutation.lock")
	}
}
