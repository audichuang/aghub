package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolate points every home and state variable at a temp dir.
func isolate(t *testing.T) (home, data string) {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root) // or the repository's own project lock is read
	home, data = filepath.Join(root, "home"), filepath.Join(root, "app")
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "XDG_STATE_HOME": filepath.Join(root, "state"),
		"XDG_DATA_HOME": filepath.Join(root, "data"), "AGHUB_DATA_DIR": data,
		"GIT_CONFIG_GLOBAL": filepath.Join(root, "gitconfig"), "GIT_CONFIG_NOSYSTEM": "1",
		"GITHUB_TOKEN": "", "GIT_PASSWORD": "",
	} {
		t.Setenv(key, value)
	}
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	if err := os.MkdirAll(filepath.Join(root, "state", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, data
}

func writeGlobalLock(t *testing.T, sourceURL string) {
	t.Helper()
	lock := `{"version":3,"skills":{"alpha":{"source":"o/r","sourceType":"git","sourceUrl":"` + sourceURL +
		`","skillPath":"skills/alpha/SKILL.md","skillFolderHash":"","installedAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}}}`
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_STATE_HOME"), "skills", ".skill-lock.json"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runCLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// Issue #116: the bare flag writes to the default place. Rust exits 2.
func TestWriteResultDefaultPath(t *testing.T) {
	_, data := isolate(t)
	writeGlobalLock(t, "https://example.invalid/o/r.git")
	sidecar := filepath.Join(data, "skill-check-last.json")
	for _, args := range [][]string{
		{"check", "skills", "--write-result"},
		{"check", "skills", "--write-result", "--json", "-g"},
		{"check", "--write-result", "--", "skills"},
	} {
		os.Remove(sidecar)
		code, _, stderr := runCLI(args...)
		content, err := os.ReadFile(sidecar)
		if code != 0 || err != nil || !strings.Contains(string(content), `"skipped": 1`) {
			t.Errorf("%v: exit %d, %v: %s%s", args, code, err, stderr, content)
		}
	}
	// Both spellings of a PATH still go there.
	for _, args := range [][]string{{"--write-result", "a.json"}, {"--write-result=b.json"}} {
		dir := t.TempDir()
		t.Chdir(dir)
		if code, _, stderr := runCLI(append([]string{"check", "skills", "-g"}, args...)...); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, stderr)
		}
		name := strings.TrimPrefix(args[len(args)-1], "--write-result=")
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// With an optional value, a following flag is still a flag.
func TestWriteResultBeforeHelp(t *testing.T) {
	isolate(t)
	if code, stdout, stderr := runCLI("check", "skills", "--write-result", "-h"); code != 0 || !strings.Contains(stdout, "--write-result [<PATH>]") {
		t.Errorf("exit %d: %s%s", code, stdout, stderr)
	}
}

// A token is sent to the server and printed nowhere.
func TestSourceCredentialsAreNotPrinted(t *testing.T) {
	isolate(t)
	sent := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case sent <- r.Header.Get("Authorization"):
		default:
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	config := "[url \"" + server.URL + "/\"]\n\tinsteadOf = https://private.invalid/\n"
	if err := os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_PASSWORD", "hunter2-secret")
	const url = "https://u:hunter2-secret@private.invalid/o/r.git"
	writeGlobalLock(t, url)
	for _, args := range [][]string{
		{"-v", "check", "skills", "--online", "--json", "-g"},
		{"-v", "source", "diff", url, "-g", "--json"},
		{"-v", "source", "diff", "o/r", "-g"},
	} {
		code, stdout, stderr := runCLI(args...)
		if all := stdout + stderr; strings.Contains(all, "hunter2") {
			t.Errorf("%v printed the credential:\n%s", args, all)
		}
		if args[1] == "check" && (code != 0 || !strings.Contains(stdout, `"reason": "auth"`)) {
			t.Errorf("%v: exit %d: %s%s", args, code, stdout, stderr)
		}
	}
	if len(sent) == 0 {
		t.Error("the server was never asked")
	}
}
