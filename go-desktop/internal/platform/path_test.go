//go:build !windows

package platform_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/platform"
)

// A stand-in for the login shell, so that no real profile runs.
func TestFixPath(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		// A profile may print before and after, and end badly.
		{"noise", `echo hello; PATH="/opt/tools/bin:$PATH" /bin/sh -c "$2"; echo bye; exit 1`, "/opt/tools/bin:/usr/bin:/bin"},
		{"no output", "exit 0", "/usr/bin:/bin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			shell := filepath.Join(t.TempDir(), "shell")
			if err := os.WriteFile(shell, []byte("#!/bin/sh\n"+c.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("SHELL", shell)
			t.Setenv("PATH", "/usr/bin:/bin")
			err := platform.FixPath()
			if got := os.Getenv("PATH"); got != c.want {
				t.Errorf("PATH = %q, want %q (%v)", got, c.want, err)
			}
			if (err != nil) != (c.name == "no output") {
				t.Errorf("err = %v", err)
			}
		})
	}
}
