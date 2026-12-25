// Package testhome keeps test binaries out of the real home. Every package whose
// tests can resolve a home runs them through Main; testhome_test.go checks that.
package testhome

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// marker holds the home of an outer Main: a test binary re-run as a helper
// process must keep the home its parent's locks and files are in.
const marker = "AGHUB_TEST_HOME"

// AgentState is every place under home where an agent keeps its own state.
func AgentState(home string) []string {
	var out []string
	for _, dir := range []string{".aghub", ".agents", ".clawdbot", ".moltbot"} {
		out = append(out, paths.Join(home, dir))
	}
	for _, d := range agents.All {
		out = append(out, d.DataDir(), d.MCPPath("", model.GlobalOnly), d.SubAgentDir("", model.GlobalOnly))
		out = append(out, d.SkillReadPaths("", model.GlobalOnly)...)
	}
	return slices.DeleteFunc(out, func(p string) bool { return !strings.HasPrefix(p, home) })
}

// Guard notes which agent state the real home lacks now. The returned check
// turns code into a failure when any of it has appeared since.
func Guard() func(code int) int {
	var absent []string
	for _, path := range AgentState(paths.Home()) {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			absent = append(absent, path)
		}
	}
	return func(code int) int {
		for _, path := range absent {
			if _, err := os.Lstat(path); err == nil {
				fmt.Fprintf(os.Stderr, "testhome: the tests created %s in the real home\n", path)
				code = 1
			}
		}
		return code
	}
}

// Main is a TestMain: it runs the tests with a throwaway home, on Windows too,
// and fails the package if agent state appeared in the real one. setup runs
// with the home in place.
func Main(m *testing.M, setup ...func(home string)) {
	actAsClaude()
	check := Guard()
	paths.FoldersFromEnv = true
	home, inherited := os.LookupEnv(marker)
	if !inherited {
		var err error
		if home, err = os.MkdirTemp("", "testhome"); err != nil {
			panic(err)
		}
		os.Setenv(marker, home)
		os.Setenv("HOME", home)
		os.Setenv("USERPROFILE", home)
		for _, key := range append([]string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", paths.DataDirEnv}, agents.PathOverrideVars...) {
			os.Unsetenv(key)
		}
	}
	for _, f := range setup {
		f(home)
	}
	code := m.Run()
	if !inherited {
		if err := os.RemoveAll(home); err != nil {
			fmt.Fprintln(os.Stderr, "testhome: left behind:", err)
		}
	}
	os.Exit(check(code))
}
