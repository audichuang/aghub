package main

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

var getProcessMemoryInfo = syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

// PROCESS_MEMORY_COUNTERS
type memoryCounters struct {
	cb, pageFaultCount         uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPaged, quotaPaged uintptr
	quotaPeakNonPaged          uintptr
	quotaNonPaged              uintptr
	pagefile, peakPagefile     uintptr
}

// measure runs cmd and returns its own peak working set. The git processes it
// starts are not counted: tree is 0.
func measure(cmd *exec.Cmd) (process, tree int64, err error) {
	if os.Getenv("AGHUB_MEMORY_PROBE") != "" {
		return probe(cmd)
	}
	if err := cmd.Start(); err != nil {
		return 0, 0, err
	}
	const queryInformation, vmRead = 0x0400, 0x0010
	// Held across Wait, so the counters outlive the process.
	handle, err := syscall.OpenProcess(queryInformation|vmRead, false, uint32(cmd.Process.Pid))
	if err != nil {
		cmd.Wait()
		return 0, 0, err
	}
	defer syscall.CloseHandle(handle)
	if err := cmd.Wait(); err != nil {
		return 0, 0, err
	}
	var counters memoryCounters
	counters.cb = uint32(unsafe.Sizeof(counters))
	if ok, _, err := getProcessMemoryInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb)); ok == 0 {
		return 0, 0, err
	}
	return int64(counters.peakWorkingSetSize), 0, nil
}
