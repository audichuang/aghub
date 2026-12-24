//go:build windows && winfail

package winfail

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// sid is the account the runner and the binaries under test run as.
var sid = func() string {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	check(err)
	return "*" + user.User.Sid.String()
}()

func icacls(args ...string) {
	out, err := exec.Command("icacls", args...).CombinedOutput()
	if err != nil {
		panic("icacls " + strings.Join(args, " ") + ": " + string(out))
	}
}

// deny adds a deny entry for this account, which applies to administrators too.
func deny(w *world, path, rights string) {
	icacls(path, "/deny", sid+":"+rights)
	w.undo = append(w.undo, func() {
		// The run may have deleted the file.
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			icacls(path, "/remove:d", sid)
		}
	})
}

func denied(rights string) fault {
	return fault{"denied " + rights, func(w *world, path string) { deny(w, path, rights) }}
}

func attribute(name string, bits uint32) fault {
	return fault{"attribute " + name, func(w *world, path string) {
		p, err := windows.UTF16PtrFromString(path)
		check(err)
		old, err := windows.GetFileAttributes(p)
		check(err)
		check(windows.SetFileAttributes(p, old|bits))
		w.undo = append(w.undo, func() {
			// The run may have replaced or removed the file.
			if now, err := windows.GetFileAttributes(p); err == nil {
				check(windows.SetFileAttributes(p, now&^bits|windows.FILE_ATTRIBUTE_NORMAL&^old))
			}
		})
	}}
}

var fileDenials = []fault{
	denied("(RD)"), denied("(WD,AD)"), denied("(D)"), denied("(WA,WEA)"), denied("(F)"),
	{"denied delete, and delete child in its folder", func(w *world, path string) {
		deny(w, path, "(D)")
		deny(w, path[:strings.LastIndex(path, `\`)], "(DC)")
	}},
	attribute("read-only", windows.FILE_ATTRIBUTE_READONLY),
	attribute("hidden", windows.FILE_ATTRIBUTE_HIDDEN),
	attribute("system", windows.FILE_ATTRIBUTE_SYSTEM),
	attribute("read-only hidden system", windows.FILE_ATTRIBUTE_READONLY|windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM),
}

var dirDenials = []fault{
	denied("(RD)"), denied("(WD)"), denied("(AD)"), denied("(DC)"), denied("(WD,AD,DC)"), denied("(OI)(CI)(WD,AD,DC)"),
	denied("(OI)(CI)(F)"),
	attribute("read-only", windows.FILE_ATTRIBUTE_READONLY),
	attribute("hidden system", windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM),
}

// TestDenied: ACLs and attributes refuse part of a write.
func TestDenied(t *testing.T) {
	r := newReport(t, "access denied by ACL, and attributes")
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			ref := clean(t, r, c)
			if !ref.ported {
				return
			}
			files, dirs := targets(ref)
			for _, target := range files {
				for _, f := range fileDenials {
					scenario(t, r, c, ref, f, target)
				}
			}
			for _, target := range dirs {
				for _, f := range dirDenials {
					scenario(t, r, c, ref, f, target)
				}
			}
		})
	}
	r.t = t
}
