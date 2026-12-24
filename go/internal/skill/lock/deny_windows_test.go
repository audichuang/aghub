package lock

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// denyRead takes read access to path away until the returned func runs: by an
// ACL entry, as Windows has no mode bits for it.
func denyRead(t *testing.T, path string) func() {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	must(t, err)
	sid := "*" + user.User.Sid.String()
	icacls := func(args ...string) {
		if out, err := exec.Command("icacls", args...).CombinedOutput(); err != nil {
			t.Errorf("icacls: %v: %s", err, out)
		}
	}
	icacls(path, "/deny", sid+":(RD)")
	restore := func() { icacls(path, "/remove:d", sid) }
	t.Cleanup(restore)
	return restore
}
