//go:build !windows

package parity

// A command or server that is told to stop takes its git and its temp folders
// along. Rust's CLI leaves the folder, its server finishes the work first.

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// silentSource is a source that accepts and never answers.
func silentSource(t *testing.T) (url string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	t.Cleanup(func() {
		l.Close()
		<-done
		for _, c := range held {
			c.Close()
		}
	})
	return "https://" + l.Addr().String() + "/o/r"
}

func processesOf(t *testing.T, url string) (found []string) {
	t.Helper()
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,state=,args=").Output()
	if err != nil {
		t.Error(err)
	}
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, url) {
			found = append(found, line)
		}
	}
	return found
}

func waitForGit(t *testing.T, url string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); len(processesOf(t, url)) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Error("git was not started")
			return
		}
	}
}

func nothingLeft(t *testing.T, s *sandbox, url string) {
	t.Helper()
	if found := processesOf(t, url); len(found) > 0 {
		t.Error("still running: ", found)
	}
	left, _ := filepath.Glob(filepath.Join(s.Vars["TMPDIR"], ".tmp*"))
	zips, _ := filepath.Glob(filepath.Join(s.Vars["TMPDIR"], "aghub-*"))
	if left = append(left, zips...); len(left) > 0 {
		t.Error("left in the temp directory: ", left)
	}
}

func withGit(t *testing.T, s *sandbox) {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	s.Vars["PATH"] += ":" + filepath.Dir(path)
	s.Vars["TMPDIR"] = filepath.Join(s.Root, "temp")
	s.mkdir(s.Vars["TMPDIR"])
}

func TestInterruptedCommandLeavesNothing(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		s := newSandbox(t, tempBase(t), "g")
		withGit(t, s)
		url := silentSource(t)
		cmd := s.command(goBin, line("source sync "+url+" -g --install-missing --yes --json")...)
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		cmd.WaitDelay = time.Second // a git left behind holds them open
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitForGit(t, url)
		cmd.Process.Signal(sig)
		cmd.Wait()
		// As a program that does not catch the signal: the shell stops its script.
		if status := cmd.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != sig {
			t.Errorf("%v: ended with %v", sig, cmd.ProcessState)
		}
		if out.Len() != 0 {
			t.Errorf("%v: %s", sig, out.String())
		}
		nothingLeft(t, s, url)
	}
}

// Ctrl-C while another process holds the lock: what was fetched is not written, and
// the command does not wait for the lock.
func TestInterruptedWhileItWaitsForTheLock(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	rewrite := guardUpstream(t)
	for _, args := range []string{"apply-update skills one -g --yes", "apply-update skills --outdated -g --yes", guardSync + " -g --update --yes",
		guardSync + " -g --install-missing --skill fresh --yes", "source accept-rename one renamed -g --yes"} {
		t.Run(args, func(t *testing.T) {
			t.Parallel()
			s := newSandbox(t, tempBase(t), "g")
			guarded(rewrite, []string{"one"})(s)
			held, err := os.OpenFile(s.at("state/skills/.aghub-mutation.lock"), os.O_CREATE|os.O_RDWR, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			before := tree(s)
			cmd := s.command(goBin, line(args)...)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(6 * time.Second) // past skills.Recover, which waits 1 s, and the fetch
			cmd.Process.Signal(syscall.SIGINT)
			time.AfterFunc(2*time.Second, func() { held.Close() })
			stopped := time.Now()
			cmd.Wait()
			if status := cmd.ProcessState.Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGINT || time.Since(stopped) > 1500*time.Millisecond {
				t.Errorf("%v after %v", cmd.ProcessState, time.Since(stopped))
			}
			if after := tree(s); after != before {
				t.Error(lineDiff(before, after))
			}
		})
	}
}

func TestStoppedServerLeavesNothing(t *testing.T) {
	apiOracle(t)
	s := apiSandbox(t, tempBase(t), "g")
	withGit(t, s)
	delete(s.Vars, "HTTPS_PROXY")
	url, server := startAPI(t, s, goBin, "dev")
	source := silentSource(t)
	answered := make(chan int, 1)
	go func() {
		defer close(answered)
		answered <- ask(t, s, url, send("POST /skills/git/scan", `{"url":"`+source+`"}`, tokens())).status
	}()
	waitForGit(t, source)
	server.Process.Signal(syscall.SIGTERM)
	started := time.Now()
	server.Wait()
	if code := server.ProcessState.ExitCode(); code != 0 || time.Since(started) > 20*time.Second {
		t.Errorf("exit %d after %v", code, time.Since(started))
	}
	if status := <-answered; status != http.StatusBadRequest {
		t.Errorf("answered %d", status)
	}
	nothingLeft(t, s, source)
}
