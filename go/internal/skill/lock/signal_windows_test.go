package lock

import (
	"os"

	"golang.org/x/sys/windows"
)

// Windows has no SIGSTOP; these ntdll calls suspend every thread.
func freeze(p *os.Process) error { return ntProcess("NtSuspendProcess", p) }
func thaw(p *os.Process) error   { return ntProcess("NtResumeProcess", p) }

func ntProcess(call string, p *os.Process) error {
	handle, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(p.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	if status, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc(call).Call(uintptr(handle)); status != 0 {
		return windows.NTStatus(status)
	}
	return nil
}
