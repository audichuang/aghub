//go:build !windows

package git

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A cancel ends the children of the children too, and cmd stays in the group of
// the terminal, where Ctrl-C reaches it.
func TestKillDescendants(t *testing.T) {
	file := t.TempDir() + "/pids"
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `sh -c 'sleep 60 & echo $! >> "$1"; wait' sh "$1" & echo $! >> "$1"; wait`, "sh", file)
	KillDescendants(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if group, _ := syscall.Getpgid(cmd.Process.Pid); group != syscall.Getpgrp() {
		t.Error("a group of its own")
	}
	var pids []string
	for range 100 {
		data, _ := os.ReadFile(file)
		if pids = strings.Fields(string(data)); len(pids) == 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	cmd.Wait()
	if len(pids) != 2 {
		t.Fatal(pids)
	}
	for _, s := range pids {
		pid, _ := strconv.Atoi(s)
		for i := 0; syscall.Kill(pid, 0) == nil; i++ {
			if i == 100 {
				t.Fatal(pid, " still runs")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}
