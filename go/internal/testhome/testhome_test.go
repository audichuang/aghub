package testhome

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	// go list below would download every module into the throwaway home, as
	// read-only directories that Main cannot remove.
	if dir, err := exec.Command("go", "env", "GOMODCACHE").Output(); err == nil {
		os.Setenv("GOMODCACHE", strings.TrimSpace(string(dir)))
	}
	Main(m)
}

func TestGuardFailsOnNewAgentState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	check := Guard()
	// The second check reports on stderr, which is noise here.
	stderr := os.Stderr
	os.Stderr, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	defer func() { os.Stderr = stderr }()
	if code := check(0); code != 0 {
		t.Fatalf("untouched home: code %d", code)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := check(0); code != 1 {
		t.Fatalf("leaked ~/.claude: code %d", code)
	}
}

// A package whose tests can reach paths can reach the home. The three that
// only look paths up cannot import this package: it imports them.
func TestEveryPackageIsGuarded(t *testing.T) {
	const module = "github.com/audichuang/aghub/go/"
	exempt := []string{module + "internal/agents", module + "internal/model", module + "internal/paths"}
	cmd := exec.Command("go", "list", "-test", "-f",
		`{{if .ForTest}}{{.ForTest}}|{{.Dir}}|{{join .Deps " "}}{{end}}`, "./...")
	cmd.Dir = filepath.Join("..", "..")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, &stderr)
	}
	reach := map[string]string{} // package to its directory
	for line := range strings.Lines(string(out)) {
		fields := strings.SplitN(strings.TrimSpace(line), "|", 3)
		if len(fields) == 3 && slices.Contains(strings.Fields(fields[2]), module+"internal/paths") {
			reach[fields[0]] = fields[1]
		}
	}
	if len(reach) == 0 {
		t.Fatal("go list named no test package")
	}
	for pkg, dir := range reach {
		if slices.Contains(exempt, pkg) {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*_test.go"))
		if !slices.ContainsFunc(files, func(file string) bool {
			text, err := os.ReadFile(file)
			return err == nil && (bytes.Contains(text, []byte("testhome.Main(")) ||
				bytes.Contains(text, []byte("testhome.Guard()")) || bytes.Contains(text, []byte("{ Main(m) }")))
		}) {
			t.Errorf("%s: its tests can reach the home; add a TestMain that calls testhome.Main", pkg)
		}
	}
}
