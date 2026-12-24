package parity

import (
	"os"
	"os/exec"
	"sync"

	"golang.org/x/sys/windows"
)

// deny takes away from this account what mode lacks, by an ACL entry: mode bits
// cannot, and a deny entry holds for administrators too.
func (s *sandbox) deny(path string, mode os.FileMode) {
	s.t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		s.t.Fatal(err)
	}
	var rights string
	if mode&0o400 == 0 {
		rights = ",RD" // read a file, list a folder
	}
	if mode&0o200 == 0 {
		rights += ",WD,AD" // write and append; create in a folder
		if info.IsDir() {
			rights += ",DC"
		}
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		s.t.Fatal(err)
	}
	sid := "*" + user.User.Sid.String()
	// A mode that lacks nothing gives back what an earlier call denied.
	if rights == "" {
		if out, err := exec.Command("icacls", path, "/remove:d", sid).CombinedOutput(); err != nil {
			s.t.Fatalf("icacls: %v: %s", err, out)
		}
		return
	}
	if out, err := exec.Command("icacls", path, "/deny", sid+":("+rights[1:]+")").CombinedOutput(); err != nil {
		s.t.Fatalf("icacls: %v: %s", err, out)
	}
	s.restore(sync.OnceFunc(func() {
		if out, err := exec.Command("icacls", path, "/remove:d", sid).CombinedOutput(); err != nil {
			s.t.Errorf("icacls: %v: %s", err, out)
		}
	}))
}
