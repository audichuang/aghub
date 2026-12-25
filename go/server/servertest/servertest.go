// Package servertest isolates the tests of another module that embeds the
// server, as internal/testhome does for this one's. Only test files import it.
package servertest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/cli"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// Main is a TestMain: it runs the tests with a throwaway home, on Windows too,
// and fails the package if agent state appeared in the real one. setup runs
// with the home in place.
func Main(m *testing.M, setup ...func(home string)) { testhome.Main(m, setup...) }

// Guard notes which agent state the real home lacks now; the returned check
// turns code into a failure when any of it has appeared since. It is for a
// TestMain that runs its tests some other way, and moves no home.
func Guard() func(code int) int { return testhome.Guard() }

// RunCLI runs aghub-cli in a test binary started under that name, and exits. A
// binary built from cmd/aghub-cli would not do: on Windows it asks the system
// for the profile, which no variable moves away from the real one.
func RunCLI() {
	paths.FoldersFromEnv = true
	cli.Program = filepath.Base(os.Args[0])
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
