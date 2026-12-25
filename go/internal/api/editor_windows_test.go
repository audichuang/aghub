package api

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEditorScriptHelper is the program behind the fake code.cmd.
func TestEditorScriptHelper(t *testing.T) {
	if out := os.Getenv("AGHUB_EDITOR_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(os.Args[len(os.Args)-1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// An editor that is a .cmd, as VS Code's, gets the path as it is, and nothing
// in the path runs.
func TestEditorScriptGetsThePathAsItIs(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "Code & (100%) bin")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// code.cmd's shape: it hands its arguments on with %*. cmd.exe reads the file
	// in the console's code page, so a path in it may not be the one written.
	t.Setenv("AGHUB_EDITOR_SELF", self)
	script := "@echo off\r\nsetlocal\r\n\"%AGHUB_EDITOR_SELF%\" -test.run=TestEditorScriptHelper -- %*\r\n"
	if err := os.WriteFile(filepath.Join(dir, "aghub-fake-editor.cmd"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out := filepath.Join(t.TempDir(), "got")
	t.Setenv("AGHUB_EDITOR_OUT", out)

	for _, name := range []string{
		"plain", "a&calc", "a & echo injected", "100% done", "%PATH%", "%AGHUB_EDITOR_OUT%",
		"x^y!z!", "(p) q;r,s=t", "技能 & 100%",
	} {
		path := filepath.Join(t.TempDir(), name)
		cmd, err := editorCommand("aghub-fake-editor", path)
		if err != nil {
			t.Fatal(err)
		}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", name, err, output)
		}
		got, err := os.ReadFile(out)
		if err != nil || string(got) != path {
			t.Errorf("%s: the editor got %q (%v), want %q", name, got, err, path)
		}
		_ = os.Remove(out)
	}
	for _, path := range []string{`a" & calc & "`, "a\r\nb"} {
		if _, err := editorCommand("aghub-fake-editor", path); err == nil {
			t.Errorf("%q was passed to cmd.exe", path)
		}
	}
}
