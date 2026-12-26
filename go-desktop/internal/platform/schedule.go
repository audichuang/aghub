package platform

// The scheduled skill check, registered with the system under the very names,
// arguments and time of the Tauri build (src-tauri/src/commands/skill_check.rs),
// so an update from that build keeps one schedule. The job runs aghub-cli, never
// this app, and only ever checks.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	launchdLabel   = "com.aghub.skillcheck"
	windowsTask    = "aghub-skillcheck"
	systemdService = "aghub-skillcheck.service"
	systemdTimer   = "aghub-skillcheck.timer"
	// Not midnight: a laptop that is off overnight would miss it.
	scheduleHour = 9
)

// Job is the scheduled check as the system has it.
type Job struct {
	On bool // registered, and not switched off in the system
	// Gone is the program the job runs when that file no longer exists.
	Gone string
	// LastExit is the status of the last run, 0 when it went well or none ran.
	LastExit int
}

// Scheduler is the system's scheduler, with what it takes of the machine so that
// a test can stand in for it.
type Scheduler struct {
	GOOS string
	Home string
	User string // the uid launchd addresses; the SID on Windows
	Now  func() time.Time
	// Run runs a command and returns its output; the error carries what the
	// command said.
	Run func(program string, args ...string) (string, error)
}

// SystemScheduler is the scheduler of this machine.
func SystemScheduler() (Scheduler, error) {
	home, err := os.UserHomeDir()
	s := Scheduler{GOOS: runtime.GOOS, Home: home, User: strconv.Itoa(os.Getuid()), Now: time.Now, Run: runSystem}
	if err == nil && s.GOOS == "windows" {
		var u *user.User
		if u, err = user.Current(); err == nil {
			s.User = u.Uid
		}
	}
	return s, err
}

func runSystem(program string, args ...string) (string, error) {
	// A wedged scheduler would leave the switch disabled for good.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	noConsole(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		said := strings.TrimSpace(stderr.String())
		if said == "" {
			said = strings.TrimSpace(stdout.String())
		}
		if said == "" {
			said = err.Error()
		}
		// Not the arguments: they hold paths of ours.
		return stdout.String(), fmt.Errorf("%s failed: %s", program, said)
	}
	return stdout.String(), nil
}

// Supported reports that this system has a scheduler aghub knows.
func (s Scheduler) Supported() bool {
	return s.GOOS == "darwin" || s.GOOS == "windows" || s.GOOS == "linux"
}

// ResolveCLI checks a path the user gave; "" asks PATH.
func ResolveCLI(explicit string) (string, error) {
	if explicit == "" {
		path, err := exec.LookPath("aghub-cli")
		if err != nil {
			return "", errors.New("aghub-cli not on PATH; install the CLI or set an explicit path")
		}
		return path, nil
	}
	// The scheduler runs from a directory of its own.
	if !filepath.IsAbs(explicit) {
		return "", errors.New("the aghub-cli path must be absolute (the scheduler runs from a different directory)")
	}
	if !isFile(explicit) {
		return "", fmt.Errorf("aghub-cli not found at %s", explicit)
	}
	return explicit, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// checkArgs follow the program: a check of the global skills that applies
// nothing.
func checkArgs(sidecar string) []string {
	return []string{"check", "skills", "--online", "-g", "--json", "--write-result", sidecar}
}

// Enable registers the daily check, which writes its result to sidecar. A cli
// that is gone gives way to the one on PATH only to repair a job that no longer
// runs.
func (s Scheduler) Enable(cli, sidecar string) error {
	path, err := ResolveCLI(cli)
	if err != nil {
		if job, jobErr := s.Job(); jobErr != nil || job.Gone == "" {
			return err
		}
		found, foundErr := ResolveCLI("")
		if foundErr != nil {
			return err
		}
		path = found
	}
	if sidecar, err = filepath.Abs(sidecar); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(sidecar), 0o755); err != nil {
		return err
	}
	switch s.GOOS {
	case "darwin":
		return s.registerLaunchd(path, sidecar)
	case "windows":
		return s.registerTask(path, sidecar)
	case "linux":
		return s.registerSystemd(path, sidecar)
	}
	return errors.ErrUnsupported
}

// Disable removes the job. The verdict is what the system says afterwards.
func (s Scheduler) Disable() error {
	switch s.GOOS {
	case "darwin":
		return s.unregisterLaunchd()
	case "windows":
		return s.unregisterTask()
	case "linux":
		return s.unregisterSystemd()
	}
	return errors.ErrUnsupported
}

// Job reads the registration back.
func (s Scheduler) Job() (Job, error) {
	var job Job
	var program string
	var err error
	switch s.GOOS {
	case "darwin":
		job, program, err = s.launchdJob()
	case "windows":
		job, program = s.taskJob()
	case "linux":
		job, program = s.systemdJob()
	}
	// A bare name or one with variables is for the scheduler to resolve.
	if job.On && filepath.IsAbs(program) && !isFile(program) {
		job.Gone = program
	}
	return job, err
}

func xmlText(v string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(v)) // a Builder does not fail
	return b.String()
}

// --- macOS: a launchd user agent ---------------------------------------------

func (s Scheduler) plistPath() string {
	return filepath.Join(s.Home, "Library", "LaunchAgents", launchdLabel+".plist")
}

func launchdPlist(cli, sidecar string) string {
	var args strings.Builder
	for _, a := range append([]string{cli}, checkArgs(sidecar)...) {
		args.WriteString("\t\t<string>" + xmlText(a) + "</string>\n")
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchdLabel + `</string>
	<key>ProgramArguments</key>
	<array>
` + args.String() + `	</array>
	<key>StartCalendarInterval</key>
	<dict>
		<key>Hour</key>
		<integer>` + strconv.Itoa(scheduleHour) + `</integer>
		<key>Minute</key>
		<integer>0</integer>
	</dict>
	<key>RunAtLoad</key>
	<false/>
</dict>
</plist>
`
}

func (s Scheduler) registerLaunchd(cli, sidecar string) error {
	path := s.plistPath()
	before, readErr := os.ReadFile(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(launchdPlist(cli, sidecar)), 0o644); err != nil {
		return err
	}
	domain := "gui/" + s.User
	// Fails on a first registration, when nothing is loaded.
	_, _ = s.Run("launchctl", "bootout", domain+"/"+launchdLabel)
	_, err := s.Run("launchctl", "bootstrap", domain, path)
	if err == nil {
		return nil
	}
	// The plist is what "on" is read from: leave what worked before, or nothing.
	if readErr != nil {
		return errors.Join(err, os.Remove(path))
	}
	if writeErr := os.WriteFile(path, before, 0o644); writeErr != nil {
		return errors.Join(err, writeErr)
	}
	_, _ = s.Run("launchctl", "bootstrap", domain, path)
	return err
}

func (s Scheduler) unregisterLaunchd() error {
	job := "gui/" + s.User + "/" + launchdLabel
	_, _ = s.Run("launchctl", "bootout", job)
	// Asked before the plist goes: deleting it unloads nothing, and the job would
	// run on while shown as off.
	if _, err := s.Run("launchctl", "print", job); err == nil {
		return errors.New("launchd still has the job loaded after removing it")
	}
	if err := os.Remove(s.plistPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

var lastExitLine = regexp.MustCompile(`(?m)^\s*last exit code = (-?\d+)`)

// launchdJob takes the plist for the registration: launchd loads it at every
// login.
func (s Scheduler) launchdJob() (Job, string, error) {
	plist, err := os.ReadFile(s.plistPath())
	if errors.Is(err, fs.ErrNotExist) {
		return Job{}, "", nil
	}
	if err != nil {
		return Job{}, "", err
	}
	job := Job{On: true}
	if out, err := s.Run("launchctl", "print", "gui/"+s.User+"/"+launchdLabel); err == nil {
		if m := lastExitLine.FindStringSubmatch(out); m != nil {
			job.LastExit, _ = strconv.Atoi(m[1])
		}
	}
	return job, plistProgram(plist), nil
}

// plistProgram is the first of ProgramArguments, "" when the file is not XML.
func plistProgram(plist []byte) string {
	d := xml.NewDecoder(bytes.NewReader(plist))
	var key string
	for {
		token, err := d.Token()
		if err != nil {
			return ""
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" && start.Name.Local != "string" {
			continue
		}
		var text string
		if d.DecodeElement(&text, &start) != nil {
			return ""
		}
		switch {
		case start.Name.Local == "key":
			key = text
		case key == "ProgramArguments":
			return text
		}
	}
}

// --- Windows: a daily task ----------------------------------------------------

// taskXML defines the task in full. schtasks' own switches limit the command
// line to 261 characters, and give a task that never starts on battery and
// drops a day the machine was off at 9.
func (s Scheduler) taskXML(cli, sidecar string) string {
	now := s.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), scheduleHour, 0, 0, 0, now.Location())
	// A start in the past would count as missed and run at once.
	if !start.After(now) {
		start = start.AddDate(0, 0, 1)
	}
	args := checkArgs(sidecar)
	for i, a := range args {
		args[i] = `"` + a + `"` // no path of Windows holds a quote
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers>
    <CalendarTrigger>
      <StartBoundary>` + start.Format("2006-01-02T15:04:05") + `</StartBoundary>
      <ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay>
    </CalendarTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + xmlText(s.User) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + xmlText(cli) + `</Command>
      <Arguments>` + xmlText(strings.Join(args, " ")) + `</Arguments>
    </Exec>
  </Actions>
</Task>
`
}

func (s Scheduler) registerTask(cli, sidecar string) (err error) {
	f, err := os.CreateTemp("", "aghub-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// UTF-16 with its mark, the one encoding schtasks reads reliably.
	err = binary.Write(f, binary.LittleEndian, utf16.Encode([]rune("\ufeff"+s.taskXML(cli, sidecar))))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	_, err = s.Run("schtasks", "/Create", "/TN", windowsTask, "/XML", f.Name(), "/F")
	return err
}

func (s Scheduler) taskExists() bool {
	_, err := s.Run("schtasks", "/Query", "/TN", windowsTask)
	return err == nil
}

func (s Scheduler) unregisterTask() error {
	_, err := s.Run("schtasks", "/Delete", "/TN", windowsTask, "/F")
	if s.taskExists() {
		return errors.Join(errors.New("the scheduled task still exists after deleting it"), err)
	}
	return nil
}

// taskScript prints the last result and the definition of the task: schtasks
// gives the result only under headings in the system's language. UTF-8, so that
// no console code page reaches a path.
const taskScript = "$s=New-Object -ComObject Schedule.Service;$s.Connect();$t=$s.GetFolder('\\').GetTask('" + windowsTask + "');" +
	"[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false);[Console]::Out.Write(''+$t.LastTaskResult+[char]10+$t.Xml)"

func (s Scheduler) taskJob() (Job, string) {
	if !s.taskExists() {
		return Job{}, ""
	}
	job := Job{On: true}
	// Without PowerShell the task still shows as on, its program unread.
	out, err := s.Run("powershell", "-NoProfile", "-NonInteractive", "-Command", taskScript)
	if err != nil {
		return job, ""
	}
	result, definition, _ := strings.Cut(out, "\n")
	var task struct {
		Enabled string `xml:"Settings>Enabled"`
		Command string `xml:"Actions>Exec>Command"`
	}
	d := xml.NewDecoder(strings.NewReader(definition))
	// It declares UTF-16 and arrives as UTF-8.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if d.Decode(&task) != nil {
		return job, ""
	}
	job.On = task.Enabled != "false"
	// 0x41300 to 0x413FF are the scheduler's states, as "has not run yet".
	if n, err := strconv.Atoi(strings.TrimSpace(result)); err == nil && (n < 0x41300 || n > 0x413ff) {
		job.LastExit = n
	}
	return job, strings.Trim(task.Command, `"`)
}

// --- Linux: a systemd user timer ----------------------------------------------

func (s Scheduler) systemdDir() string { return filepath.Join(s.Home, ".config", "systemd", "user") }

// systemdWord quotes an argument of ExecStart, where % starts a specifier and $
// a variable.
func systemdWord(v string, argument bool) string {
	v = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(v)
	if argument {
		v = strings.ReplaceAll(v, "$", "$$")
	}
	return `"` + v + `"`
}

func systemdServiceUnit(cli, sidecar string) string {
	words := []string{systemdWord(cli, false)}
	for _, a := range checkArgs(sidecar) {
		words = append(words, systemdWord(a, true))
	}
	return "[Unit]\nDescription=aghub skill update check (read-only)\n\n[Service]\nType=oneshot\nExecStart=" +
		strings.Join(words, " ") + "\n"
}

var systemdTimerUnit = fmt.Sprintf("[Unit]\nDescription=Daily aghub skill update check\n\n[Timer]\nOnCalendar=*-*-* %02d:00:00\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n", scheduleHour)

// firstWord unquotes the first word of an ExecStart line, the Tauri build's
// single quotes included.
func firstWord(line string) string {
	var word strings.Builder
	var quote, escaped bool
	var mark rune
	for _, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && (!quote || mark == '"'):
			escaped = true
		case quote && r == mark:
			quote = false
		case !quote && (r == '"' || r == '\''):
			quote, mark = true, r
		case !quote && r == ' ':
			return strings.ReplaceAll(word.String(), "%%", "%")
		default:
			word.WriteRune(r)
		}
	}
	return strings.ReplaceAll(word.String(), "%%", "%")
}

func (s Scheduler) registerSystemd(cli, sidecar string) error {
	dir := s.systemdDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, systemdService), []byte(systemdServiceUnit(cli, sidecar)), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, systemdTimer), []byte(systemdTimerUnit), 0o644); err != nil {
		return err
	}
	if _, err := s.Run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	_, err := s.Run("systemctl", "--user", "enable", "--now", systemdTimer)
	return err
}

func (s Scheduler) systemdEnabled() bool {
	_, err := s.Run("systemctl", "--user", "is-enabled", systemdTimer)
	return err == nil
}

func (s Scheduler) unregisterSystemd() error {
	// Fails when nothing was registered.
	_, _ = s.Run("systemctl", "--user", "disable", "--now", systemdTimer)
	for _, name := range []string{systemdTimer, systemdService} {
		if err := os.Remove(filepath.Join(s.systemdDir(), name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if s.systemdEnabled() {
		return errors.New("the systemd timer is still enabled after removing it")
	}
	return nil
}

func (s Scheduler) systemdJob() (Job, string) {
	if !s.systemdEnabled() {
		return Job{}, ""
	}
	job := Job{On: true}
	if out, err := s.Run("systemctl", "--user", "show", systemdService, "-p", "ExecMainStatus", "--value"); err == nil {
		job.LastExit, _ = strconv.Atoi(strings.TrimSpace(out))
	}
	unit, _ := os.ReadFile(filepath.Join(s.systemdDir(), systemdService))
	_, line, _ := strings.Cut(string(unit), "\nExecStart=")
	line, _, _ = strings.Cut(line, "\n")
	return job, firstWord(line)
}
