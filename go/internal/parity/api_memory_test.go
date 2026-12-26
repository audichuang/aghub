//go:build !windows

package parity

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// residentKB is the process's resident memory now, or with "VmHWM" its peak.
func residentKB(t *testing.T, pid int, field string) int {
	t.Helper()
	var text string
	if runtime.GOOS == "linux" {
		status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
		if err != nil {
			t.Fatal(err)
		}
		_, text, _ = strings.Cut(string(status), field+":")
	} else {
		out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			t.Fatal(err)
		}
		text = string(out)
	}
	words := strings.Fields(text)
	kb, err := strconv.Atoi(words[0])
	if err != nil {
		t.Fatal(err)
	}
	return kb
}

// The server stays small under repeated reads, writes and oversized bodies.
// The test binary stands in for aghub-api, which links less.
func TestAPIMemory(t *testing.T) {
	// Resident size swings with GC timing; a leaked body per request would add
	// far more than growthKB.
	const limitKB, growthKB = 64 << 10, 24 << 10
	s := apiSandbox(t, tempBase(t), "mem")
	var servers []string
	for i := range 300 {
		servers = append(servers, fmt.Sprintf(`"s%d": {"command": "npx", "args": ["-y", "server-%d"], "env": {"K": "%s"}}`,
			i, i, strings.Repeat("v", 200)))
	}
	s.write(s.Home+"/.claude.json", `{"mcpServers": {`+strings.Join(servers, ",\n")+`}}`)
	url, cmd := startAPI(t, s, goBin, "0")
	url += "/api/v1"
	big := `{"agents":["` + strings.Repeat("x", 1<<20-20) + `"]}`
	do := func(method, path, body string) {
		req, err := http.NewRequest(method, url+path, strings.NewReader(body))
		if err != nil {
			t.Error(err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		io.Copy(io.Discard, res.Body)
		if res.StatusCode >= 500 {
			t.Error(method, path, res.Status)
		}
	}
	round := func() {
		var wg sync.WaitGroup
		for worker := range 8 {
			wg.Go(func() {
				name := "w" + strconv.Itoa(worker)
				for range 10 {
					do("GET", "/agents/claude/mcps", "")
					do("GET", "/agents/all/mcps?scope=all", "")
					do("GET", "/agents", "")
					do("GET", "/skills/coverage", "")
					do("POST", "/agents/claude/mcps", `{"name":"`+name+`","transport":{"type":"stdio","command":"x"}}`)
					do("DELETE", "/agents/claude/mcps/"+name+"?confirm=true", "")
				}
				do("PUT", "/agents/disabled", big)
				// Unknown members nested as deep as the body limit allows.
				do("POST", "/agents/claude/mcps", `{"zz":`+strings.Repeat("[", 1<<20-10))
			})
		}
		wg.Wait()
	}
	round()
	round()
	before := residentKB(t, cmd.Process.Pid, "VmRSS")
	for range 4 {
		round()
	}
	after := residentKB(t, cmd.Process.Pid, "VmRSS")
	var peak int
	if runtime.GOOS == "linux" {
		// wait4 would count this process's own peak, inherited through exec.
		peak = residentKB(t, cmd.Process.Pid, "VmHWM")
	}
	cmd.Process.Kill()
	cmd.Wait()
	if runtime.GOOS == "darwin" {
		peak = int(cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss >> 10)
	}
	t.Logf("resident after 2 rounds %d KB, after 6 %d KB, peak %d KB", before, after, peak)
	if peak > limitKB {
		t.Errorf("peak %d KB is over %d KB", peak, limitKB)
	}
	if after-before > growthKB {
		t.Errorf("grew from %d KB to %d KB", before, after)
	}
}
