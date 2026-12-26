package sanitize

import (
	"strings"
	"testing"
)

func TestName(t *testing.T) {
	for in, want := range map[string]string{
		"MySkill": "myskill", "UPPERCASE": "uppercase", "my skill": "my-skill",
		"Convex Best Practices": "convex-best-practices", "my   skill": "my-skill",
		"bun.sh": "bun.sh", "my_skill": "my_skill", "skill.v2_beta": "skill.v2_beta",
		"skill123": "skill123", "v2.0": "v2.0",
		"skill@name": "skill-name", "skill#name": "skill-name", "skill$name": "skill-name", "skill!name": "skill-name",
		"skill@#$name": "skill-name", "a!!!b": "a-b",
		"../etc/passwd": "etc-passwd", "../../secret": "secret", "..\\..\\secret": "secret",
		"/etc/passwd": "etc-passwd", "C:\\Windows\\System32": "c-windows-system32",
		".hidden": "hidden", "..hidden": "hidden", "...skill": "skill",
		"skill.": "skill", "skill..": "skill", "-skill": "skill", "--skill": "skill",
		"skill-": "skill", "skill--": "skill", ".-.-skill": "skill", "-.-.skill": "skill",
		"": "unnamed-skill", "...": "unnamed-skill", "---": "unnamed-skill", "@#$%": "unnamed-skill",
		strings.Repeat("a", 300): strings.Repeat("a", 255),
		"skill日本語":               "skill", "émoji🎉skill": "moji-skill",
		"İstanbul": "i-stanbul", "\u212Aelvin": "kelvin", "ẞeta": "eta",
		"vercel/next.js": "vercel-next.js", "owner/repo-name": "owner-repo-name",
		"https://example.com": "https-example.com", "docs.example.com": "docs.example.com",
	} {
		if got := Name(in); got != want {
			t.Errorf("Name(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLegacy(t *testing.T) {
	for in, want := range map[string]string{
		"İstanbul": "stanbul", "ẞeta": "eta",
		"My Skill": Name("My Skill"), "vercel/next.js": Name("vercel/next.js"), "skill日本語": Name("skill日本語"),
	} {
		if got := Legacy(in); got != want {
			t.Errorf("Legacy(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPresentOnDisk(t *testing.T) {
	for _, dir := range []string{"i-stanbul", "stanbul", "İstanbul"} {
		if !PresentOnDisk("İstanbul", map[string]bool{dir: true}) {
			t.Errorf("İstanbul not found as %q", dir)
		}
	}
}
