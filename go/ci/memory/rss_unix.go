//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Linux counts the memory of the process that forks as the child's own peak, and
// this one holds every fixture. So a small copy of it starts the command and
// reports the peak on descriptor 3.
const relay = "measure-relay"

func init() {
	if len(os.Args) < 3 || os.Args[1] != relay {
		return
	}
	cmd := exec.Command(os.Args[2], os.Args[3:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		check(err)
	}
	fmt.Fprint(os.NewFile(3, "peak"), cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss)
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// measure runs cmd and returns its peak resident set and the peak sum over it
// and its descendants, in bytes.
func measure(cmd *exec.Cmd) (process, tree int64, err error) {
	self, err := os.Executable()
	if err != nil {
		return 0, 0, err
	}
	report, peakOut, err := os.Pipe()
	if err != nil {
		return 0, 0, err
	}
	defer report.Close()
	cmd.Path, cmd.Args = self, append([]string{self, relay}, cmd.Args...)
	cmd.ExtraFiles = []*os.File{peakOut}
	err = cmd.Start()
	peakOut.Close()
	if err != nil {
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
	if _, scanErr := fmt.Fscan(report, &process); scanErr != nil && err == nil {
		err = scanErr
	}
	if runtime.GOOS != "darwin" { // kilobytes everywhere else
		process <<= 10
	}
	return process, tree, err
}

// treeRSS sums the descendants of root, which is the relay.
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
	for queue := children[root]; len(queue) > 0; queue = queue[1:] {
		sum += rss[queue[0]]
		queue = append(queue, children[queue[0]]...)
	}
	return sum
}
