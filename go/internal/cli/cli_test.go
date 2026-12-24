package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// The Go form of Rust's exhaustive scope_policy match: a new command fails here
// until it is classified.
func TestEveryCommandHasAScopePolicy(t *testing.T) {
	seen := map[string]bool{}
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		leaf := true
		for _, sub := range cmd.Commands() {
			if sub.Name() != "help" {
				leaf = false
				walk(sub)
			}
		}
		if !leaf {
			return
		}
		path := commandPath(cmd)
		seen[path] = true
		if _, ok := scopePolicies[path]; !ok {
			t.Errorf("%q is not in scopePolicies", path)
		}
	}
	walk((&app{}).newRoot())
	for path := range scopePolicies {
		if !seen[path] {
			t.Errorf("scopePolicies names %q, which is not a command", path)
		}
	}
}

// Not comparable with the oracle: it has these commands implemented.
func TestUnportedCommandsFail(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{
		{"get", "skills"}, {"-a", "all", "get", "mcps"}, {"-a", "claude,codex", "add", "mcps", "-n", "x", "-c", "y"},
		{"check", "skills", "--write-result"}, {"check", "skills", "--write-result", "out.json", "--check-remote"},
		{"apply-update", "skills", "--outdated"}, {"-g", "source", "install", "o/r", "--git-ref", "v1", "--skill", "a", "--skill", "b"},
		{"inference", "add", "--latin-name", "n", "--display-name", "d", "--format", " OpenAI_Completion", "--api-base-url", "u"},
		{"transfer", "sub-agent", "--from-agent", "jb", "--name", "x", "--to", "codex", "cursor"},
		{"reconcile", "mcp", "--from-agent", "claude", "--name", "x", "--add", "codex,cursor", "--add", "kiro"},
		{"plugin", "marketplace", "add", "o/r", "--sparse", "a", "b"}, {"agents", "enable", "codex"}, {"migrate"},
	} {
		var stdout, stderr bytes.Buffer
		code := Run(append([]string{"--json"}, args...), &stdout, &stderr)
		if code != 1 || !strings.Contains(stdout.String(), "not implemented in the Go build yet") {
			t.Errorf("%v: exit %d\n%s%s", args, code, &stdout, &stderr)
		}
	}
}
