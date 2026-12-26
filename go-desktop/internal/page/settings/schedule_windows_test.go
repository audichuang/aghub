package settings_test

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go-desktop/internal/page/settings"
)

const task = "aghub-skillcheck"

func schtasks(args ...string) (string, error) {
	out, err := exec.Command("schtasks", args...).CombinedOutput()
	return string(out), err
}

// lastRun is the state and the last result of the task.
func lastRun(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"$s=New-Object -ComObject Schedule.Service;$s.Connect();$t=$s.GetFolder('\\').GetTask('"+task+"');''+$t.State+' '+$t.LastTaskResult").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Minute); !ok(); time.Sleep(time.Second) {
		if time.Now().After(deadline) {
			t.Fatalf("never %s: %s", what, lastRun(t))
		}
	}
}

func put(t *testing.T, from, to string) string {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return to
}

// tauriCreate registers as schtasks_create_args of the Tauri build does.
func tauriCreate(cli, sidecar string) (string, error) {
	run := ""
	for _, a := range []string{cli, "check", "skills", "--online", "-g", "--json", "--write-result", sidecar} {
		run += `"` + a + `" `
	}
	return schtasks("/Create", "/TN", task, "/TR", strings.TrimSpace(run), "/SC", "DAILY", "/ST", "09:00", "/F")
}

// TestRealSchedule drives the settings' desktop against this machine's Task
// Scheduler, for a throwaway runner: ci/env/schedule.ps1.
func TestRealSchedule(t *testing.T) {
	built := os.Getenv("AGHUB_SCHEDULE_CLI")
	if built == "" {
		t.Skip("registers a task on this machine: set AGHUB_SCHEDULE_CLI")
	}
	if _, err := schtasks("/Query", "/TN", task); err == nil {
		t.Fatal("refusing to run: this machine already has the task")
	}
	// Short: the Tauri build's registration takes 261 characters at most.
	root, err := os.MkdirTemp(os.Getenv("SystemDrive")+`\`, "ag")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = schtasks("/Delete", "/TN", task, "/F")
		_ = os.RemoveAll(root)
	})
	cli := put(t, built, filepath.Join(root, "工具 & 100% 測試", "aghub-cli.exe"))
	data := filepath.Join(root, "資料 & 50%")
	sidecar := filepath.Join(data, "skill-check-last.json")
	t.Setenv("AGHUB_DATA_DIR", data)
	host := settings.Default

	read := func() settings.Schedule {
		t.Helper()
		s, err := host.Schedule()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	set := func(on bool, cli string) settings.Schedule {
		t.Helper()
		s, err := host.SetSchedule(on, cli)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	run := func() {
		t.Helper()
		_ = os.Remove(sidecar)
		if out, err := schtasks("/Run", "/TN", task); err != nil {
			t.Fatal(out)
		}
		// State 3 is ready: the run is over.
		wait(t, "ran", func() bool { return read().Last.FinishedAt != "" && lastRun(t) == "3 0" })
	}
	gone := func() {
		t.Helper()
		if _, err := schtasks("/Query", "/TN", task); err == nil || read().Enabled {
			t.Fatal("the task is still there")
		}
	}

	if s := set(true, cli); !s.Enabled || s.Gone != "" || s.LastExit != 0 {
		t.Fatalf("registered: %+v", s)
	}
	xml, _ := schtasks("/Query", "/TN", task, "/XML")
	t.Logf("the task:\n%s", xml)
	run()
	if s := read(); s.LastExit != 0 || s.Unread != "" {
		t.Fatalf("after a run: %+v", s)
	}
	result, _ := os.ReadFile(sidecar)
	t.Logf("%s wrote: %s", cli, result)

	// A run that cannot write its result.
	if err := os.Remove(sidecar); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sidecar, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := schtasks("/Run", "/TN", task); err != nil {
		t.Fatal(out)
	}
	wait(t, "failed", func() bool { return read().LastExit != 0 })
	t.Logf("a failed run: exit %d", read().LastExit)
	if err := os.Remove(sidecar); err != nil {
		t.Fatal(err)
	}
	set(false, "")
	gone()

	// What the Tauri build left.
	if out, err := tauriCreate(cli, sidecar); err != nil {
		t.Fatal(out)
	}
	xml, _ = schtasks("/Query", "/TN", task, "/XML")
	t.Logf("the Tauri build's task:\n%s", xml)
	if s := read(); !s.Enabled || s.Gone != "" {
		t.Fatalf("the old registration: %+v", s)
	}
	run()
	set(false, "")
	gone()

	// The same, its aghub-cli gone since: repaired with the one on PATH.
	if out, err := tauriCreate(cli, sidecar); err != nil {
		t.Fatal(out)
	}
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	if s := read(); s.Gone != cli {
		t.Fatalf("gone %q, want %q", s.Gone, cli)
	}
	t.Setenv("PATH", filepath.Dir(built)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if s := set(true, cli); !s.Enabled || s.Gone != "" {
		t.Fatalf("repaired: %+v", s)
	}
	run()
	set(false, "")
	gone()

	// Paths too long for the Tauri build's way of registering.
	long := filepath.Join(root, strings.TrimSpace(strings.Repeat("long folder ", 8)))
	cli = put(t, built, filepath.Join(long, "aghub-cli.exe"))
	data = filepath.Join(long, "data")
	sidecar = filepath.Join(data, "skill-check-last.json")
	t.Setenv("AGHUB_DATA_DIR", data)
	out, err := tauriCreate(cli, sidecar)
	t.Logf("the Tauri build's registration of %d characters of paths: %v %s", len(cli)+len(sidecar), err, out)
	if err == nil {
		set(false, "")
	}
	if s := set(true, cli); !s.Enabled || s.Gone != "" {
		t.Fatalf("long paths: %+v", s)
	}
	run()
	set(false, "")
	gone()
}
