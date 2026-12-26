package testhome

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeClaude, when set, makes a test binary run as claude and print it.
const fakeClaude = "AGHUB_TEST_CLAUDE_STDOUT"

func actAsClaude() {
	actInPluginWorld()
	if out, ok := os.LookupEnv(fakeClaude); ok && strings.HasPrefix(filepath.Base(os.Args[0]), "claude") {
		os.Stdout.WriteString(out)
		os.Exit(0)
	}
}

// InstallClaude puts a claude that prints stdout first on PATH. It is this test
// binary under that name, so it runs on every OS; Main answers for it.
func InstallClaude(t *testing.T, stdout string) string {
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
