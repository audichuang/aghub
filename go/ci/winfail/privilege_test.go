//go:build windows && winfail

package winfail

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// privileges turns the backup and restore privileges of this process, and so of
// its children, on or off, and lists those that changed.
func privileges(enabled bool) (changed []string) {
	var token windows.Token
	check(windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token))
	defer token.Close()
	var attributes uint32
	if enabled {
		attributes = windows.SE_PRIVILEGE_ENABLED
	}
	for _, name := range []string{"SeBackupPrivilege", "SeRestorePrivilege"} {
		state := windows.Tokenprivileges{PrivilegeCount: 1}
		wide, err := windows.UTF16PtrFromString(name)
		check(err)
		check(windows.LookupPrivilegeValue(nil, wide, &state.Privileges[0].Luid))
		state.Privileges[0].Attributes = attributes
		var previous windows.Tokenprivileges
		var size uint32
		check(windows.AdjustTokenPrivileges(token, false, &state, uint32(unsafe.Sizeof(previous)), &previous, &size))
		if previous.PrivilegeCount == 1 {
			changed = append(changed, name)
		}
	}
	return changed
}

// TestBackupPrivilege: with the backup privilege an administrator's shell may
// enable, an ACL that refuses Rust a config file or a SKILL.md refuses Go too.
func TestBackupPrivilege(t *testing.T) {
	r := newReport(t, "backup privilege enabled (elevated MSYS shell)")
	privileges(true)
	defer privileges(false)
	for _, c := range commands {
		var target string
		switch c.name {
		case "mcp add":
			target = "~/.claude.json"
		case "skill add from":
			target = "$S/pk/SKILL.md"
		default:
			continue
		}
		run := func(bin string) result {
			w := newWorld(t)
			defer w.close()
			w.setup(c)
			deny(w, w.path(target), "(RD)")
			return w.run(bin, c.args)
		}
		rust, ours := run(oracleBin), run(goBin)
		r.cases++
		if rust.code == 0 || rust != ours {
			r.fail(c.name+" | "+target, "differs from Rust\nrust %s\ngo %s", rust, ours)
		}
	}
}
