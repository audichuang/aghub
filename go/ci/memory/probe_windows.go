package main

// Temporary: where does the peak come from with Defender fully on?

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"time"
	"unsafe"
)

var (
	queryWorkingSet = syscall.NewLazyDLL("psapi.dll").NewProc("QueryWorkingSet")
	mappedFileName  = syscall.NewLazyDLL("psapi.dll").NewProc("GetMappedFileNameW")
	virtualQueryEx  = syscall.NewLazyDLL("kernel32.dll").NewProc("VirtualQueryEx")
)

type region struct {
	base, allocationBase uintptr
	allocationProtect    uint32
	partition            uint16
	size                 uintptr
	state, protect, kind uint32
}

func snapshot(handle syscall.Handle) string {
	buf := make([]uintptr, 1<<18)
	if ok, _, err := queryWorkingSet.Call(uintptr(handle), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))*unsafe.Sizeof(buf[0])); ok == 0 {
		return err.Error()
	}
	pages := slices.Clone(buf[1 : 1+min(int(buf[0]), len(buf)-1)])
	slices.SortFunc(pages, func(a, b uintptr) int { return int(int64(a>>12) - int64(b>>12)) })
	sum := map[string]int{}
	var r region
	name := ""
	for _, p := range pages {
		addr := p &^ 0xfff
		if r.size == 0 || addr < r.base || addr >= r.base+r.size {
			virtualQueryEx.Call(uintptr(handle), addr, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r))
			switch r.kind {
			case 0x20000:
				name = fmt.Sprintf("private alloc %#x", r.allocationBase)
			default:
				wide := make([]uint16, 512)
				n, _, _ := mappedFileName.Call(uintptr(handle), addr, uintptr(unsafe.Pointer(&wide[0])), 512)
				name = map[uint32]string{0x40000: "mapped ", 0x1000000: "image "}[r.kind] + filepath.Base(syscall.UTF16ToString(wide[:n]))
			}
		}
		sum[name] += 4
	}
	type row struct {
		name string
		kb   int
	}
	var rows []row
	totals := map[string]int{}
	for n, kb := range sum {
		rows = append(rows, row{n, kb})
		totals[n[:5]] += kb
	}
	slices.SortFunc(rows, func(a, b row) int { return b.kb - a.kb })
	out := fmt.Sprintf("totals KB %v; top:", totals)
	for _, r := range rows[:min(8, len(rows))] {
		out += fmt.Sprintf(" [%s %d]", r.name, r.kb)
	}
	return out
}

func probe(cmd *exec.Cmd) (int64, int64, error) {
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return 0, 0, err
	}
	handle, err := syscall.OpenProcess(0x0400|0x0010, false, uint32(cmd.Process.Pid))
	if err != nil {
		cmd.Wait()
		return 0, 0, err
	}
	defer syscall.CloseHandle(handle)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var counters memoryCounters
	counters.cb = uint32(unsafe.Sizeof(counters))
	var seen uintptr
	for {
		getProcessMemoryInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb))
		if counters.workingSetSize > seen+6<<20 {
			seen = counters.workingSetSize
			fmt.Printf("  %6.2fs ws %.1f MB commit %.1f MB faults %d: %s\n", time.Since(start).Seconds(),
				mb(int64(seen)), mb(int64(counters.pagefile)), counters.pageFaultCount, snapshot(handle))
		}
		select {
		case err := <-done:
			getProcessMemoryInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb))
			fmt.Printf("  end %.2fs peak ws %.1f MB peak commit %.1f MB faults %d\n", time.Since(start).Seconds(),
				mb(int64(counters.peakWorkingSetSize)), mb(int64(counters.peakPagefile)), counters.pageFaultCount)
			return int64(counters.peakWorkingSetSize), 0, err
		case <-time.After(3 * time.Millisecond):
		}
	}
}
