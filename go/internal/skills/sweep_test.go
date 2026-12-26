package skills

import (
	"os"
	"os/exec"
	"testing"
)

func TestProcessGone(t *testing.T) {
	if processGone(os.Getpid()) {
		t.Error("this process is said to be gone")
	}
	// Windows may give the id of one that ended to another at once.
	for range 5 {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		if processGone(cmd.Process.Pid) {
			return
		}
	}
	t.Error("no process that ended is said to be gone")
}
