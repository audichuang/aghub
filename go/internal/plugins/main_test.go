package plugins

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeClaude, when set, makes this test binary run as claude and print it.
const fakeClaude = "AGHUB_TEST_CLAUDE_STDOUT"

var gitBin string // found before PATH is emptied

// testGit runs the real git and stands in for go/internal/git's parsing, for
// the few reference shapes the tests use.
var testGit = SystemGit{Resolve: func(reference string) (Remote, bool) {
	rest, host := reference, "github.com"
	if after, ok := strings.CutPrefix(rest, "git@"); ok {
		host, rest, _ = strings.Cut(after, ":")
	} else if after, ok := strings.CutPrefix(rest, "https://"); ok {
		host, rest, _ = strings.Cut(after, "/")
	} else if strings.Contains(rest, ":") || strings.HasPrefix(rest, "/") || strings.Count(rest, "/") != 1 {
		return Remote{}, false
	}
	source := strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	return Remote{Source: source, URL: "https://" + host + "/" + rest, GitHub: host == "github.com"}, true
}}

func TestMain(m *testing.M) {
	if out, ok := os.LookupEnv(fakeClaude); ok && strings.HasPrefix(filepath.Base(os.Args[0]), "claude") {
		os.Stdout.WriteString(out)
		os.Exit(0)
	}
	// Nothing here may reach the real home or the real claude.
	home, err := os.MkdirTemp("", "plugins-home")
	if err != nil {
		panic(err)
	}
	for _, key := range []string{"HOME", "USERPROFILE"} {
		os.Setenv(key, home)
	}
	if runtime.GOOS == "windows" {
		userHome = func() string { return os.Getenv("USERPROFILE") }
	}
	gitBin, _ = exec.LookPath("git")
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Setenv("PATH", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// installClaude puts a claude that prints stdout first on PATH.
func installClaude(t *testing.T, stdout string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if os.Link(self, bin) != nil {
		in, err := os.Open(self)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		out, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY, 0o755)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(out, in); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv(fakeClaude, stdout)
	return bin
}

func setHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func value(t *testing.T, text string) any {
	t.Helper()
	v, err := parseJSON([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return v
}
