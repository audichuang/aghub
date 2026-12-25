package api

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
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

// A link back to a folder on the way to it is left out: following it ends only
// where the system refuses the path, after trying every chain of links.
func TestSkillTreeSkipsLinkLoops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making a link needs a privilege there")
	}
	s, _ := testServer(t, nil)
	skills := filepath.Join(os.Getenv("HOME"), ".claude", "skills")
	for _, dir := range []string{"a/sub", "b"} {
		if err := os.MkdirAll(filepath.Join(skills, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"a/self": ".", "a/self2": ".", "a/up": "..", "a/sub/back": "..", "a/other": "../b", "b/back": "../a",
	} {
		if err := os.Symlink(target, filepath.Join(skills, link)); err != nil {
			t.Fatal(err)
		}
	}
	code, body := call(s, "GET", "/skills/tree?path="+url.QueryEscape(filepath.Join(skills, "a")), "")
	// Only "other", which leads elsewhere, is followed, and its way back is not.
	if code != 200 || !strings.Contains(body, `/a/sub"`) || !strings.Contains(body, `/a/other"`) ||
		strings.Contains(body, "self") || strings.Contains(body, "back") || strings.Contains(body, `/a/up"`) {
		t.Fatal(code, body)
	}
}
