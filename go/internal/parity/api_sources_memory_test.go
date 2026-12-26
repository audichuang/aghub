//go:build !windows

package parity

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The server stays small while it checks and compares 13 sources, over and over.
// The test binary stands in for aghub-api, which links less.
func TestAPISourcesMemory(t *testing.T) {
	const sources, limitKB, growthKB = 13, 64 << 10, 16 << 10
	served, work := t.TempDir(), t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	for i := range 40 {
		dir := filepath.Join(work, "skills", fmt.Sprint("s", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := skillMD(fmt.Sprint("s", i), strings.Repeat("text ", 4000))
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "-A")
	run("commit", "-qm", "commit")
	tokens := map[string]any{}
	var entries []locked
	for i := range sources {
		repo := fmt.Sprint("r", i)
		run("clone", "-q", "--bare", work, filepath.Join(served, "o", repo+".git"))
		e := entry("s0", repo)
		e.name, e.path = fmt.Sprint("n", i), "skills/s0/SKILL.md"
		entries = append(entries, e)
		tokens[e.url] = map[string]string{"token": "fixture-token"}
	}
	raw, _ := json.Marshal(tokens)

	s := apiSandbox(t, tempBase(t), "mem")
	gitSandbox(s, map[string]string{"https://fixture.invalid/": serveGit(t, served)})
	lockGlobal(s, entries...)
	url, cmd := startAPI(t, s, goBin, "0")
	do := func(path string) string {
		req, err := http.NewRequest("GET", url+"/api/v1"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Aghub-Git-Tokens", base64.StdEncoding.EncodeToString(raw))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(path, res.Status, string(body), err)
		}
		return string(body)
	}
	round := func() {
		if body := do("/skills/check-updates"); strings.Count(body, `"judgedCommit"`) != sources {
			t.Fatal("not every source was fetched: ", body)
		}
		do("/skills/sources/diff?source=https://fixture.invalid/o/r0.git")
	}
	round()
	round()
	before := residentKB(t, cmd.Process.Pid, "VmRSS")
	for range 20 {
		round()
	}
	after := residentKB(t, cmd.Process.Pid, "VmRSS")
	var peak int
	if runtime.GOOS == "linux" {
		peak = residentKB(t, cmd.Process.Pid, "VmHWM")
	}
	t.Logf("resident after 2 checks %d KB, after 22 %d KB, peak %d KB", before, after, peak)
	if peak > limitKB {
		t.Errorf("peak %d KB is over %d KB", peak, limitKB)
	}
	if after-before > growthKB {
		t.Errorf("grew from %d KB to %d KB", before, after)
	}
}
