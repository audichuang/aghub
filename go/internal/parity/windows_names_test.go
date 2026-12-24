package parity

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Names Windows treats specially: device names, trailing dots and spaces, and
// characters cmd.exe splits on (the junction fallback goes through cmd /C).
// The names are valid elsewhere, so every OS runs them against its oracle.
func TestWindowsNames(t *testing.T) {
	var cases []skillWriteCase
	for _, name := range []string{
		"con", "CON", "nul.txt", "aux", "com1", "lpt9.md", "conin$",
		"trail.", "trail..", "trail ", ".lead", "a.b.", "R&D", "100%25", "a^b", "bang!", "(x)",
	} {
		cases = append(cases, skillWriteCase{name: "skill " + name, steps: []skillStep{
			{argv: []string{"add", "skills", "--name", name, "-d", "d", "--json"}},
			{argv: []string{"get", "skills", "--json"}},
			{argv: []string{"-a", "cursor", "add", "skills", "--name", name, "--json"}},
			{argv: []string{"update", "skills", name, "-d", "e", "--json"}},
			{argv: []string{"describe", "skills", name, "--json"}},
			{argv: []string{"get", "skills", "-a", "all", "--json"}},
		}})
	}
	// A project folder of each kind, with no space in the path to quote it.
	for _, dir := range []string{"R&D", "a^b", "100%25", "(x)", "trail..x", "con.d", "测試 專案"} {
		cases = append(cases, skillWriteCase{
			name: "project " + dir,
			fixture: func(s *sandbox) {
				s.Dir = filepath.Join(s.Project, dir)
				s.mkdir(filepath.Join(s.Dir, ".git"))
				s.mkdir(filepath.Join(s.Dir, ".claude"))
			},
			steps: []skillStep{
				{args: "-p add skills --name one --json"},
				{args: "-p get skills --json"},
				{args: "-p update skills one -d e --json"},
			},
		})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkWrite(t, c) })
	}
}

// The Go build fetches with the git program, where the Rust build has gix built
// in, so there is no oracle here: without git it must say what is missing.
func TestNoGit(t *testing.T) {
	for _, args := range []string{
		"source diff https://example.invalid/o/r.git -g",
		"source diff https://example.invalid/o/r.git -g --json",
	} {
		t.Run(args, func(t *testing.T) {
			s := newSandbox(t, tempBase(t), "g")
			s.Vars["PATH"] = filepath.Join(s.Root, "bin")
			if runtime.GOOS == "windows" {
				s.Vars["PATH"] += ";" + filepath.Join(s.Vars["SystemRoot"], "System32")
			}
			r := s.exec(goBin, line(args)...)
			t.Log(r.stdout + r.stderr)
			if r.code != 1 || !strings.Contains(r.stderr, `Failed to run git: exec: "git": executable file not found`) {
				t.Errorf("exit %d, want 1 and a message naming git:\n%s", r.code, r.stderr)
			}
		})
	}
}
