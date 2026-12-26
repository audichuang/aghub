package parity

import (
	"strings"
	"testing"
)

const fileSecret = "sk-SEKRIT"

type secretCase struct {
	name, file, content string
	// api is the request that reads the file, under /api/v1.
	api  string
	args []string
}

// Every shape of a config file that does not parse, or has a value of the wrong
// type, where the Rust build answers with the text that may be a key.
var secretCases = []secretCase{
	{"codex toml", ".codex/config.toml", "experimental_bearer_token = \"" + fileSecret,
		"/agents/codex/mcps?scope=global", line("-g -a codex get mcps")},
	{"grok toml", ".grok/config.toml", "[mcp_servers.a]\nenv = { K = " + fileSecret + " }\n",
		"/agents/grok/mcps?scope=global", line("-g -a grok get mcps")},
	{"opencode wrong type", ".config/opencode/opencode.json", `{"mcp": "` + fileSecret + `"}`,
		"/agents/opencode/mcps?scope=global", line("-g -a opencode get mcps")},
	{"claude unknown transport", ".claude.json", `{"mcpServers": {"a": {"type": "` + fileSecret + `", "url": "u"}}}`,
		"/agents/claude/mcps?scope=global", line("-g -a claude get mcps")},
	{"claude wrong type", ".claude.json", `{"mcpServers": "` + fileSecret + `"}`,
		"/agents/claude/mcps?scope=global", line("-g -a claude get mcps")},
	{"claude env wrong type", ".claude.json", `{"mcpServers": {"a": {"command": "x", "env": "` + fileSecret + `"}}}`,
		"/agents/claude/mcps?scope=global", line("-g -a claude get mcps")},
	{"hermes yaml tag", ".hermes/config.yaml", "mcp_servers:\n  a:\n    command: !!int " + fileSecret + "\n",
		"/agents/hermes/mcps?scope=global", line("-g -a hermes get mcps")},
	{"hermes yaml syntax", ".hermes/config.yaml", "mcp_servers: \"" + fileSecret,
		"/agents/hermes/mcps?scope=global", line("-g -a hermes get mcps")},
	{"opencode jsonc", ".config/opencode/opencode.json", "{\"mcp\": {\"a\": " + fileSecret + "}}",
		"/agents/opencode/mcps?scope=global", line("-g -a opencode get mcps")},
	{"claude settings", ".claude/settings.json", `{"enabledPlugins": "` + fileSecret + `"}`,
		"/plugins", line("plugin list")},
}

func (c secretCase) seed(s *sandbox) { s.write(s.Home+"/"+c.file, c.content) }

func TestCasesWithoutSecrets(t *testing.T) {
	for _, c := range secretCases {
		t.Run(c.name, func(t *testing.T) {
			leaked := false
			for _, flags := range []string{"", "--json", "-v"} {
				args := append(line(flags), c.args...)
				check(t, parityCase{args: args, fixture: c.seed})
				base := tempBase(t)
				for _, bin := range []string{oracleBin, goBin} {
					s := newSandbox(t, base, "s")
					c.seed(s)
					r := s.exec(bin, args...)
					s.wipe()
					has := strings.Contains(r.stdout+r.stderr, fileSecret)
					if bin == goBin && has {
						t.Errorf("%q prints the secret:\n%s%s", args, r.stdout, r.stderr)
					}
					leaked = leaked || bin == oracleBin && has
				}
			}
			if !leaked {
				t.Log("the oracle does not print it either")
			}
		})
	}
}

func TestAPIWithoutSecrets(t *testing.T) {
	_, version := apiOracle(t)
	for _, c := range secretCases {
		t.Run(c.name, func(t *testing.T) {
			runAPICase(t, apiCase{seed: c.seed, calls: []apiCall{get(c.api)}})
			s := apiSandbox(t, tempBase(t), "g")
			c.seed(s)
			url, _ := startAPI(t, s, goBin, version)
			if body := ask(t, s, url, get(c.api)).body; strings.Contains(body, fileSecret) {
				t.Errorf("answers with the secret: %s", body)
			}
			s.wipe()
		})
	}
}
