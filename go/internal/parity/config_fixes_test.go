package parity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const byteOrderMark = "\ufeff"

// sideBySide runs steps with the oracle on one config and with the Go build on
// another, and expects the same answers. after gets both files after each step.
func sideBySide(t *testing.T, path, oracle, got string, steps []string, after func(step, oracle, got string)) {
	t.Helper()
	base := tempBase(t)
	type answer struct {
		result
		file string
	}
	run := func(dir, bin, content string) (out []answer) {
		s := newSandbox(t, base, dir)
		defer s.wipe()
		file := filepath.Join(s.Home, filepath.FromSlash(path))
		s.write(file, content)
		s.write(filepath.Join(s.Home, ".claude", "skills", "a", "SKILL.md"), "---\nname: a\ndescription: d\n---\n")
		for _, step := range steps {
			r := s.exec(bin, words(step)...)
			r.stdout, r.stderr = s.printed(r.stdout), s.printed(r.stderr)
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, answer{r, string(data)})
		}
		return out
	}
	want, have := run("o", oracleBin, oracle), run("g", goBin, got)
	for i, step := range steps {
		if have[i].result != want[i].result {
			t.Errorf("%s:\ngot  %+v\nwant %+v", step, have[i].result, want[i].result)
		}
		after(step, want[i].file, have[i].file)
	}
}

// Rust refuses a JSON config that starts with a byte order mark, as Windows
// PowerShell and older editors write it. Here it reads and writes like the same
// file without one, and keeps the mark.
func TestJSONConfigByteOrderMark(t *testing.T) {
	servers := func(entry string) string { return "{\n  \"mcpServers\": {\n    \"old\": " + entry + "\n  }\n}\n" }
	stdio := "{\n      \"type\": \"stdio\",\n      \"command\": \"old\"\n    }"
	for id, c := range map[string]struct{ path, content string }{
		"claude": {".claude.json", servers(stdio)},
		"cursor": {".cursor/mcp.json", servers(stdio)},
		"opencode": {".config/opencode/opencode.json",
			"{\n  \"mcp\": {\n    \"old\": {\n      \"type\": \"local\",\n      \"command\": [\"old\"],\n      \"enabled\": true\n    }\n  }\n}\n"},
		"openclaw": {".openclaw/openclaw.json",
			"{\n  \"mcp\": {\n    \"servers\": {\n      \"old\": {\n        \"transport\": \"stdio\",\n        \"command\": \"old\",\n        \"enabled\": true\n      }\n    }\n  }\n}\n"},
		"claude empty": {".claude.json", ""},
	} {
		t.Run(id, func(t *testing.T) {
			agent, _, _ := strings.Cut(id, " ")
			a := "-g -a " + agent + " "
			steps := []string{a + "get mcps --json", a + "describe mcps old", a + "add mcps -n new -c run+x -e K=v",
				a + "update mcps old -c other", a + "disable mcps new", a + "delete mcps new",
				a + "delete mcps new --yes", "-g transfer mcp --from-agent " + agent + " --name old --to codex --json", a + "delete mcps old --yes --json"}
			sideBySide(t, c.path, c.content, byteOrderMark+c.content, steps, func(step, oracle, got string) {
				if got != byteOrderMark+oracle {
					t.Errorf("%s left\n%q\nwant\n%q", step, got, byteOrderMark+oracle)
				}
			})
		})
	}
	t.Run("skill-usage", func(t *testing.T) {
		const usage = `{"skillUsage":{"a":{"usageCount":3,"lastUsedAt":1700000000000}}}`
		sideBySide(t, ".claude.json", usage, byteOrderMark+usage, []string{"skill-usage --json"}, func(string, string, string) {})
	})
}

// "enabled = true" is what an enabled Codex server means without it, so it does
// not stand in the way of a new name or of moving the server; Rust takes it for
// a field it would lose. A field nobody knows is still refused.
func TestAPICodexEnabledTrue(t *testing.T) {
	const plain = "[mcp_servers.old]\ncommand = \"npx\"\n"
	const spelled = plain + "enabled = true\n"
	const extra = spelled + "sampling = true\n"
	oracle, version := apiOracle(t)
	const at = "/agents/codex/mcps/"
	rename := send("PUT "+at+"old", `{"name":"fresh"}`)
	move := send("POST /mcps/reconcile", `{"source":{"agent":"codex","scope":"global","name":"old"},"added":["claude"],"removed":["codex"],"confirm":true}`)
	for name, c := range map[string]struct {
		call                apiCall
		oracle, before, got string
		status              int
	}{
		"rename":               {rename, plain, spelled, strings.Replace(spelled, "old", "fresh", 1), 200},
		"move":                 {move, plain, spelled, "", 200},
		"rename unknown field": {rename, extra, extra, extra, 400},
		"move unknown field":   {move, extra, extra, extra, 400},
	} {
		t.Run(name, func(t *testing.T) {
			base := tempBase(t)
			run := func(dir, bin, as, content string) (apiAnswer, string) {
				s := apiSandbox(t, base, dir)
				defer s.wipe()
				file := filepath.Join(s.Home, ".codex", "config.toml")
				s.write(file, content)
				url, _ := startAPI(t, s, bin, as)
				answer := ask(t, s, url, c.call)
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				return answer, string(data)
			}
			want, _ := run("o", oracle, "", c.oracle)
			got, file := run("g", goBin, version, c.before)
			if got != want || got.status != c.status {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
			if file != c.got {
				t.Errorf("config.toml:\n%s\nwant\n%s", file, c.got)
			}
		})
	}
}
