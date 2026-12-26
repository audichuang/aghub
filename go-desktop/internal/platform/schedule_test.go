package platform

import (
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// recorded is a scheduler over a temporary home that runs nothing.
type recorded struct {
	Scheduler
	calls []string
	// answer is what a command says; the default succeeds, except those asking
	// whether a job is there.
	answer func(line string) (string, error)
}

var absent = errors.New("no such job")

func record(t *testing.T, goos string) *recorded {
	r := &recorded{}
	r.Scheduler = Scheduler{
		GOOS: goos, Home: t.TempDir(), User: "501",
		Now: func() time.Time { return time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC) },
		Run: func(program string, args ...string) (string, error) {
			line := program + " " + strings.Join(args, " ")
			r.calls = append(r.calls, line)
			if r.answer != nil {
				return r.answer(line)
			}
			if strings.Contains(line, " print ") || strings.Contains(line, "/Query") || strings.Contains(line, "is-enabled") {
				return "", absent
			}
			return "", nil
		},
	}
	return r
}

// cliAt is a file that stands for aghub-cli.
func cliAt(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), dir, "aghub-cli")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func job(t *testing.T, s Scheduler) Job {
	t.Helper()
	j, err := s.Job()
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestLaunchdJob(t *testing.T) {
	r := record(t, "darwin")
	name := "工具 & <100%>"
	if runtime.GOOS == "windows" {
		name = "工具 & 100%" // Windows has no < in a file name
	}
	cli := cliAt(t, name)
	sidecar := filepath.Join(t.TempDir(), "資料 & 50%", "skill-check-last.json")
	if j := job(t, r.Scheduler); j != (Job{}) || len(r.calls) != 0 {
		t.Fatalf("an empty home: %+v, %q", j, r.calls)
	}
	if err := r.Enable(cli, sidecar); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(r.Home, "Library", "LaunchAgents", "com.aghub.skillcheck.plist")
	want := []string{"launchctl bootout gui/501/com.aghub.skillcheck", "launchctl bootstrap gui/501 " + plist}
	if !slices.Equal(r.calls, want) {
		t.Errorf("ran %q", r.calls)
	}
	b, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"<key>Hour</key>\n\t\t<integer>9</integer>", "<key>RunAtLoad</key>\n\t<false/>"} {
		if !strings.Contains(string(b), part) {
			t.Errorf("no %q in\n%s", part, b)
		}
	}
	argv := []string{cli, "check", "skills", "--online", "-g", "--json", "--write-result", sidecar}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("plutil", "-lint", plist).CombinedOutput(); err != nil {
			t.Fatalf("plutil: %s", out)
		}
		for i, a := range argv {
			out, err := exec.Command("plutil", "-extract", "ProgramArguments."+string(rune('0'+i)), "raw", plist).Output()
			if err != nil || strings.TrimSuffix(string(out), "\n") != a {
				t.Errorf("argument %d is %q (%v), want %q", i, out, err, a)
			}
		}
	}
	if got := plistProgram(b); got != cli {
		t.Errorf("program %q", got)
	}
	r.answer = func(string) (string, error) { return "\tstate = not running\n\tlast exit code = 1\n", nil }
	if j := job(t, r.Scheduler); j != (Job{On: true, LastExit: 1}) {
		t.Errorf("after a failed run: %+v", j)
	}
	r.answer = func(string) (string, error) { return "\tlast exit code = (never exited)\n", nil }
	if j := job(t, r.Scheduler); j != (Job{On: true}) {
		t.Errorf("before the first run: %+v", j)
	}
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	if j := job(t, r.Scheduler); j != (Job{On: true, Gone: cli}) {
		t.Errorf("without its program: %+v", j)
	}
	// A job launchd keeps stays shown as on.
	if err := r.Disable(); err == nil {
		t.Error("a loaded job counted as removed")
	}
	if !job(t, r.Scheduler).On {
		t.Error("the plist is gone while the job runs")
	}
	r.answer, r.calls = nil, nil
	if err := r.Disable(); err != nil {
		t.Fatal(err)
	}
	if j := job(t, r.Scheduler); j != (Job{}) {
		t.Errorf("after removing: %+v", j)
	}
}

// The plist the Tauri build wrote, byte for byte but the paths.
func TestLaunchdPlistIsTheTauriBuilds(t *testing.T) {
	rust := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n" +
		"<plist version=\"1.0\">\n<dict>\n\t<key>Label</key>\n\t<string>com.aghub.skillcheck</string>\n" +
		"\t<key>ProgramArguments</key>\n\t<array>\n\t\t<string>/c</string>\n\t\t<string>check</string>\n\t\t<string>skills</string>\n" +
		"\t\t<string>--online</string>\n\t\t<string>-g</string>\n\t\t<string>--json</string>\n\t\t<string>--write-result</string>\n" +
		"\t\t<string>/s</string>\n\t</array>\n\t<key>StartCalendarInterval</key>\n\t<dict>\n\t\t<key>Hour</key>\n\t\t<integer>9</integer>\n" +
		"\t\t<key>Minute</key>\n\t\t<integer>0</integer>\n\t</dict>\n\t<key>RunAtLoad</key>\n\t<false/>\n</dict>\n</plist>\n"
	if got := launchdPlist("/c", "/s"); got != rust {
		t.Errorf("%s", got)
	}
}

// A registration that fails leaves the one before it, and none where there was
// none.
func TestFailedLaunchdRegistrationKeepsWhatWorked(t *testing.T) {
	r := record(t, "darwin")
	sidecar := filepath.Join(t.TempDir(), "s.json")
	refuse := func(line string) (string, error) {
		if strings.Contains(line, " bootstrap ") {
			return "", errors.New("launchctl failed: 5: Input/output error")
		}
		return "", absent
	}
	r.answer = refuse
	if err := r.Enable(cliAt(t, "a"), sidecar); err == nil || job(t, r.Scheduler).On {
		t.Fatalf("%v, %+v", err, job(t, r.Scheduler))
	}
	old := cliAt(t, "old")
	r.answer = nil
	if err := r.Enable(old, sidecar); err != nil {
		t.Fatal(err)
	}
	r.answer, r.calls = refuse, nil
	if err := r.Enable(cliAt(t, "new"), sidecar); err == nil {
		t.Fatal("the refusal was lost")
	}
	b, _ := os.ReadFile(r.plistPath())
	if got := plistProgram(b); got != old {
		t.Errorf("runs %q, want %q", got, old)
	}
	if n := len(r.calls); n != 3 || !strings.Contains(r.calls[2], " bootstrap ") {
		t.Errorf("the old job was not loaded again: %q", r.calls)
	}
}

func TestEnableRepairsOnlyAJobThatNoLongerRuns(t *testing.T) {
	r := record(t, "darwin")
	found := cliAt(t, "bin")
	if err := os.Rename(found, found+exeSuffix()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(found))
	found += exeSuffix()
	sidecar := filepath.Join(t.TempDir(), "s.json")
	gone := cliAt(t, "gone")
	if err := r.Enable(gone, sidecar); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if err := r.Enable(gone, sidecar); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.plistPath())
	if got := plistProgram(b); got != found {
		t.Errorf("repaired with %q, want %q", got, found)
	}
	// Nothing to repair: the path the user gave is reported.
	if err := record(t, "darwin").Enable(gone, sidecar); err == nil || !strings.Contains(err.Error(), "not found at "+gone) {
		t.Errorf("%v", err)
	}
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func TestResolveCLI(t *testing.T) {
	cli := cliAt(t, "with space 中文 & %")
	if got, err := ResolveCLI(cli); got != cli || err != nil {
		t.Errorf("%q, %v", got, err)
	}
	for path, want := range map[string]string{"bin/aghub-cli": "absolute", filepath.Dir(cli): "not found", cli + "x": "not found"} {
		if _, err := ResolveCLI(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", path, err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if got, err := ResolveCLI(""); err == nil {
		t.Errorf("found %q on an empty PATH", got)
	}
}

func TestWindowsTask(t *testing.T) {
	r := record(t, "windows")
	cli := cliAt(t, "Program Files & 中文 100%")
	sidecar := filepath.Join(t.TempDir(), "First Last", "s.json")
	var definition string
	r.answer = func(line string) (string, error) {
		if _, file, ok := strings.Cut(line, "/XML "); ok {
			b, err := os.ReadFile(strings.TrimSuffix(file, " /F"))
			if err != nil {
				t.Fatal(err)
			}
			units := make([]uint16, len(b)/2)
			for i := range units {
				units[i] = binary.LittleEndian.Uint16(b[2*i:])
			}
			definition = strings.TrimPrefix(string(utf16.Decode(units)), "\ufeff")
		}
		return "", nil
	}
	if err := r.Enable(cli, sidecar); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(r.calls[0], "schtasks /Create /TN aghub-skillcheck /XML ") || !strings.HasSuffix(r.calls[0], " /F") {
		t.Errorf("ran %q", r.calls)
	}
	for _, part := range []string{
		"<StartBoundary>2026-12-27T09:00:00</StartBoundary>", "<DaysInterval>1</DaysInterval>",
		"<DisallowStartIfOnBatteries>false<", "<StartWhenAvailable>true<", "Program Files &amp; 中文 100%",
		"<Arguments>&#34;check&#34; &#34;skills&#34; &#34;--online&#34; &#34;-g&#34; &#34;--json&#34; &#34;--write-result&#34; &#34;" + sidecar + "&#34;</Arguments>",
	} {
		if !strings.Contains(definition, part) {
			t.Errorf("no %q in\n%s", part, definition)
		}
	}
	// What the system answers for a task, the Tauri build's quoted program too.
	answer := func(result, enabled string) {
		r.answer = func(line string) (string, error) {
			if !strings.HasPrefix(line, "powershell ") {
				return "", nil
			}
			return result + "\n<?xml version=\"1.0\" encoding=\"UTF-16\"?><Task xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">" +
				"<Settings>" + enabled + "</Settings><Actions><Exec><Command>\"" + xmlText(cli) + "\"</Command></Exec></Actions></Task>", nil
		}
	}
	for _, c := range []struct {
		result, enabled string
		want            Job
	}{
		{"0", "", Job{On: true}},
		{"267011", "", Job{On: true}}, // has not run yet
		{"1", "<Enabled>true</Enabled>", Job{On: true, LastExit: 1}},
		{"-2147024894", "", Job{On: true, LastExit: -2147024894}},
		{"0", "<Enabled>false</Enabled>", Job{}},
	} {
		answer(c.result, c.enabled)
		if got := job(t, r.Scheduler); got != c.want {
			t.Errorf("%s %s: %+v", c.result, c.enabled, got)
		}
	}
	answer("0", "")
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	if got := job(t, r.Scheduler); got != (Job{On: true, Gone: cli}) {
		t.Errorf("%+v", got)
	}
	// A task that survives its removal is not off.
	r.answer = func(string) (string, error) { return "", nil }
	if err := r.Disable(); err == nil {
		t.Error("counted as removed")
	}
	r.answer, r.calls = nil, nil
	if err := r.Disable(); err != nil || job(t, r.Scheduler) != (Job{}) {
		t.Errorf("%v", err)
	}
	if r.calls[0] != "schtasks /Delete /TN aghub-skillcheck /F" {
		t.Errorf("ran %q", r.calls)
	}
}

func TestSystemdTimer(t *testing.T) {
	r := record(t, "linux")
	cli := cliAt(t, "a b's $x 100%")
	r.answer = func(line string) (string, error) {
		if strings.Contains(line, " show ") {
			return "2\n", nil
		}
		return "", nil
	}
	if err := r.Enable(cli, filepath.Join(t.TempDir(), "s.json")); err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(filepath.Join(r.Home, ".config", "systemd", "user", "aghub-skillcheck.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "100%%") || !strings.Contains(string(unit), `"check" "skills" "--online"`) {
		t.Errorf("%s", unit)
	}
	if got := job(t, r.Scheduler); got != (Job{On: true, LastExit: 2}) {
		t.Errorf("%+v", got)
	}
	// The unit the Tauri build wrote.
	if got := firstWord(`'/opt/it'\''s here/aghub-cli' 'check'`); got != "/opt/it's here/aghub-cli" {
		t.Errorf("%q", got)
	}
	if got := firstWord(systemdWord(cli, false) + " x"); got != cli {
		t.Errorf("%q", got)
	}
	r.answer = nil
	if err := r.Disable(); err != nil || job(t, r.Scheduler) != (Job{}) {
		t.Errorf("%v", err)
	}
}
