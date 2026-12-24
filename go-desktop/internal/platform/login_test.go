package platform

import "testing"

func TestStarts(t *testing.T) {
	const exe = `C:\Program Files\aghub\aghub.exe`
	for command, want := range map[string]bool{
		`C:\Program Files\aghub\aghub.exe --minimized`:   true,
		`"c:\program files\aghub\aghub.exe" --minimized`: true,
		`C:\Program Files\aghub\aghub.exe`:               true,
		`C:\Program Files\aghub\aghub.exe.old --x`:       false,
		`D:\aghub\aghub.exe --minimized`:                 false,
	} {
		if got := starts(command, exe); got != want {
			t.Errorf("%s: %v", command, got)
		}
	}
}
