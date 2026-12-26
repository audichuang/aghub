package testhome

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// everyone is the SID of Everyone: the group's name is localized.
const everyone = "*S-1-1-0"

// icacls is found by path, as some tests empty PATH.
func icacls(path string, args ...string) ([]byte, error) {
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
	return exec.Command(bin, append([]string{path}, args...)...).CombinedOutput()
}

// Restrict takes access to path away: no owner read bit in mode means it cannot
// be read or listed, no owner write bit that a file cannot be changed, or that a
// folder cannot gain or lose entries. A mode with both gives the access back.
// Windows keeps no mode bits, so everything but a read-only file is an ACL.
func Restrict(t testing.TB, path string, mode os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	read, write := mode&0o400 != 0, mode&0o200 != 0
	change := func(args ...string) {
		t.Helper()
		if out, err := icacls(path, args...); err != nil {
			t.Fatalf("icacls %s %q: %v: %s", path, args, err, out)
		}
	}
	change("/remove:d", everyone)
	if !info.IsDir() && read {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Cleanup(func() { Unrestrict(path) })
	if !read {
		change("/deny", everyone+":(RD)")
	}
	if !write {
		if !info.IsDir() {
			change("/deny", everyone+":(WD,AD)")
		} else {
			change("/deny", everyone+":(WD,AD,DC)")
			// DELETE on an entry would get round the folder's DC.
			change("/deny", everyone+":(OI)(CI)(IO)(NP)(DE)")
		}
	}
	// A token with backup privilege would walk past the ACL, and the test
	// would pass without the failure it is about.
	if !read {
		if info.IsDir() {
			_, err = os.ReadDir(path)
		} else {
			_, err = os.ReadFile(path)
		}
		if err == nil {
			t.Fatalf("%s is still readable", path)
		}
	}
	if !write && info.IsDir() {
		probe := filepath.Join(path, ".restrict-probe")
		if os.Mkdir(probe, 0o755) == nil {
			os.Remove(probe)
			t.Fatalf("%s is still writable", path)
		}
	}
}

// Unrestrict gives back what Restrict denied at and under path.
func Unrestrict(path string) {
	// A folder is visited before it is listed, so a denied one opens up first.
	filepath.WalkDir(path, func(p string, d fs.DirEntry, _ error) error {
		if d != nil && d.Type()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			icacls(p, "/remove:d", everyone)
			os.Chmod(p, 0o700)
		}
		return nil
	})
}
