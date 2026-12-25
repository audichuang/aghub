//go:build !windows

package git

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// KillDescendants makes a cancel end what cmd started too, such as the git of a
// claude. Not through a process group of its own, which Ctrl-C would miss.
func KillDescendants(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		_ = cmd.Process.Signal(syscall.SIGSTOP) // it starts nothing more
		children := map[int][]int{}
		all, _ := exec.Command("/bin/ps", "-A", "-o", "pid=,ppid=").Output()
		for line := range strings.Lines(string(all)) {
			var pid, parent int
			if n, _ := fmt.Sscan(line, &pid, &parent); n == 2 {
				children[parent] = append(children[parent], pid)
			}
		}
		tree := children[cmd.Process.Pid]
		for i := 0; i < len(tree); i++ {
			tree = append(tree, children[tree[i]]...)
		}
		err := cmd.Process.Kill()
		for _, pid := range tree {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		return err
	}
}
