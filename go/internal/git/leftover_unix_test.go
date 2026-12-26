//go:build !windows

package git

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func processesNaming(t *testing.T, word string) string {
	t.Helper()
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,state=,args=").Output()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, word) {
			found = append(found, line)
		}
	}
	return strings.Join(found, "")
}

// The second git beside a slow one is gone when the command returns: the program
// may end right after.
func TestNoGitOutlivesTheCommand(t *testing.T) {
	address := reachServer(t, 300*time.Millisecond, func() bool { return false })
	g := NewGitShallow(time.Minute)
	defer g.Close()
	for range 5 {
		if _, err := g.AdvertiseTip(SourceRef{URL: address}, nil); err != nil {
			t.Fatal(err)
		}
		if left := processesNaming(t, address); left != "" {
			t.Fatal("still there:\n" + left)
		}
	}
}
