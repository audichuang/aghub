package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rust answers 201 here and keeps the old text, so the new one is lost.
func TestCreateSkillNeverDropsTheNewText(t *testing.T) {
	s, _ := testServer(t, nil)
	home := os.Getenv("HOME")
	master := filepath.Join(home, ".aghub", "made", "SKILL.md")
	const first = `{"name":"made","content":"first\n"}`

	if code, body := call(s, "POST", "/agents/claude/skills", first); code != 201 {
		t.Fatal(code, body)
	}
	before, err := os.ReadFile(master)
	if err != nil {
		t.Fatal(err)
	}
	code, body := call(s, "POST", "/agents/cursor/skills", `{"name":"made","content":"second\n"}`)
	if code != 409 || !strings.Contains(body, `"code":"RESOURCE_EXISTS"`) || !strings.Contains(body, "different content") {
		t.Fatal(code, body)
	}
	if after, err := os.ReadFile(master); err != nil || string(after) != string(before) {
		t.Fatalf("master changed: %v %q", err, after)
	}
	link := filepath.Join(home, ".cursor", "skills", "made")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("refused create still granted cursor: ", err)
	}
	// The desktop creates once per picked agent with the same text.
	if code, body := call(s, "POST", "/agents/cursor/skills", first); code != 201 {
		t.Fatal(code, body)
	}
	if _, err := os.Stat(filepath.Join(link, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}
