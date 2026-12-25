package logic

import "testing"

func TestDir(t *testing.T) {
	for in, want := range map[string]string{
		"/home/a/.claude/skills/x/SKILL.md": "/home/a/.claude/skills/x",
		`C:\Users\a\skills\x`:               "C:/Users/a/skills",
		`~/.claude\skills\x`:                "~/.claude/skills",
	} {
		if got := Dir(in); got != want {
			t.Errorf("Dir(%q) = %q, want %q", in, got, want)
		}
	}
}
