package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/testhome"
)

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
	// Nothing here may reach the real home or the real claude.
	gitBin, _ = exec.LookPath("git")
	testhome.Main(m, func(home string) {
		os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		os.Setenv("PATH", home)
	})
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
