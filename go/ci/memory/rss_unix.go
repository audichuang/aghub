//go:build !windows

package main

import (
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// measure runs cmd and returns its peak resident set and the peak sum over it
// and its descendants, in bytes.
func measure(cmd *exec.Cmd) (process, tree int64, err error) {
	if err := cmd.Start(); err != nil {
		return 0, 0, err
	}
	stop, sampled := make(chan struct{}), make(chan int64)
	go func() {
		var peak int64
		for {
			peak = max(peak, treeRSS(cmd.Process.Pid))
			select {
			case <-stop:
				sampled <- peak
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	err = cmd.Wait()
	close(stop)
	tree = <-sampled
	if usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		process = int64(usage.Maxrss)
		if runtime.GOOS != "darwin" { // kilobytes everywhere else
			process <<= 10
		}
	}
	return process, tree, err
}

func treeRSS(root int) int64 {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,rss=").Output()
	if err != nil {
		return 0
	}
	rss, children := map[int]int64{}, map[int][]int{}
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		parent, _ := strconv.Atoi(f[1])
		kb, _ := strconv.ParseInt(f[2], 10, 64)
		rss[pid], children[parent] = kb<<10, append(children[parent], pid)
	}
	var sum int64
	for queue := []int{root}; len(queue) > 0; queue = queue[1:] {
		sum += rss[queue[0]]
		queue = append(queue, children[queue[0]]...)
	}
	return sum
}
