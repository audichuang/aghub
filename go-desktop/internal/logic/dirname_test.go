package logic

import "testing"

func TestDirOfWindowsPaths(t *testing.T) {
	for in, want := range map[string]string{
		`~/.codex\skills\alpha`:      "~/.codex/skills",
		`~/.claude/skills\alpha`:     "~/.claude/skills",
		`C:\Users\me\.aghub\alpha`:  "C:/Users/me/.aghub",
		"/home/me/.claude/skills/a": "/home/me/.claude/skills",
	} {
		if got := Dir(in); got != want {
			t.Errorf("Dir(%q) = %q, want %q", in, got, want)
		}
	}
}
