//go:build windows && winfail

// Package winfail makes things go wrong while the CLI writes real user
// configuration on Windows. It owns the real profile of the account it runs
// under, so it only runs on a disposable CI runner:
//
//	go test -tags winfail -run '^TestHeld$' ./ci/winfail
//
// with CI, AGHUB_PARITY_REAL_HOME=1, AGHUB_ORACLE (the released Rust build) and
// AGHUB_GO (this build) set. Every scenario compares the two.
package winfail

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var (
	oracleBin, goBin string
	// base holds every world. Outside the profile, or the project root search
	// of a sandbox would climb into the real home.
	base string
	home string
)

func TestMain(m *testing.M) {
	// The same binary is the fake claude and the helper processes.
	if code, ok := helper(); ok {
		os.Exit(code)
	}
	fail := func(why string) {
		fmt.Fprintln(os.Stderr, "winfail: "+why)
		os.Exit(1)
	}
	if os.Getenv("CI") == "" || os.Getenv("AGHUB_PARITY_REAL_HOME") != "1" {
		fail("this rewrites the real user profile: set CI and AGHUB_PARITY_REAL_HOME=1 on a disposable runner only")
	}
	oracleBin, goBin = os.Getenv("AGHUB_ORACLE"), os.Getenv("AGHUB_GO")
	for _, bin := range []string{oracleBin, goBin} {
		if _, err := os.Stat(bin); err != nil {
			fail("AGHUB_ORACLE and AGHUB_GO must name the two binaries: " + err.Error())
		}
	}
	home = os.Getenv("USERPROFILE")
	base = filepath.Join(os.Getenv("RUNNER_TEMP"), "winfail")
	if os.Getenv("RUNNER_TEMP") == "" || home == "" {
		fail("RUNNER_TEMP and USERPROFILE must be set")
	}
	// A runner may start us with Ctrl+C ignored, which children inherit and
	// no signal would then reach.
	kernel32.NewProc("SetConsoleCtrlHandler").Call(0, 0)
	// An elevated MSYS shell hands down enabled backup privileges, and Go opens
	// files with backup semantics: with them on, no ACL or share mode stops it.
	// TestBackupPrivilege covers that case on purpose.
	if were := privileges(false); len(were) > 0 {
		fmt.Fprintln(os.Stderr, "winfail: disabled privileges the shell had enabled: "+strings.Join(were, ", "))
	}
	for _, path := range profilePaths() {
		if _, err := os.Lstat(path); err == nil {
			fail("refusing to use the real profile: " + path + " already exists")
		}
	}
	code := m.Run()
	wipeProfile()
	os.Exit(code)
}

// report collects one scenario's results: the failures as test errors, and a
// table row in the job summary.
type report struct {
	t              *testing.T
	name           string
	cases          int
	failed         []string
	notes          map[string]int // differences that are not failures, with how often
	examples       map[string]string
	logged         map[string]bool
	unported       []string
	extraSummaries []string
}

func newReport(t *testing.T, name string) *report {
	r := &report{t: t, name: name, notes: map[string]int{}, examples: map[string]string{}, logged: map[string]bool{}}
	t.Cleanup(r.flush)
	return r
}

// shown is how many failures are printed in full; the rest only count.
const shown = 60

func (r *report) fail(where, format string, args ...any) {
	r.t.Helper()
	text := where + ": " + fmt.Sprintf(format, args...)
	if reason := knownShared(text); reason != "" {
		r.note("shared with Rust: "+reason, where)
		r.example(reason, "%s", text)
		return
	}
	r.failed = append(r.failed, text)
	if len(r.failed) <= shown {
		r.t.Error(text)
	} else {
		r.t.Fail()
	}
}

// example puts both builds' output of the first case of a tolerated difference
// into the log.
func (r *report) example(reason, format string, args ...any) {
	if !r.logged[reason] {
		r.logged[reason] = true
		r.t.Logf("tolerated: "+reason+"\n"+format, args...)
	}
}

func (r *report) note(what, where string) {
	if r.notes[what] == 0 {
		r.examples[what] = where
	}
	r.notes[what]++
}

func (r *report) flush() {
	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n\ncases: %d, failures: %d\n\n", r.name, r.cases, len(r.failed))
	for _, f := range r.failed[:min(len(r.failed), shown)] {
		first, _, _ := strings.Cut(f, "\n")
		fmt.Fprintf(&b, "- FAIL %s\n", first)
	}
	var notes []string
	for what, n := range r.notes {
		notes = append(notes, fmt.Sprintf("- %s: %d, first at `%s`", what, n, r.examples[what]))
	}
	slices.Sort(notes)
	b.WriteString(strings.Join(notes, "\n") + "\n")
	if len(r.unported) > 0 {
		fmt.Fprintf(&b, "- not ported, only checked to refuse and write nothing: %s\n", strings.Join(r.unported, ", "))
	}
	b.WriteString(strings.Join(r.extraSummaries, "\n") + "\n")
	r.t.Log("\n" + b.String())
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.WriteString(b.String() + "\n")
			f.Close()
		}
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
