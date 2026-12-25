package format

import (
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
)

// One operation on a hand-written file, and the exact file it must leave.
func TestSerializeInPlace(t *testing.T) {
	added := model.McpServer{Name: "two", Enabled: true, Transport: stdio("run", []string{"-y", "p"}, map[string]string{"K": "v"})}
	add := func(s []model.McpServer) []model.McpServer { return append(s, added) }
	remove := func(name string) func([]model.McpServer) []model.McpServer {
		return func(s []model.McpServer) []model.McpServer {
			return slices.DeleteFunc(s, func(m model.McpServer) bool { return m.Name == name })
		}
	}
	first := func(change func(*model.McpServer)) func([]model.McpServer) []model.McpServer {
		return func(s []model.McpServer) []model.McpServer { change(&s[0]); return s }
	}
	disable := first(func(s *model.McpServer) { s.Enabled = false })
	enable := first(func(s *model.McpServer) { s.Enabled = true })
	rename := first(func(s *model.McpServer) { s.Name = "renamed" })

	const codex = "# mine\nmodel = 'o3' # best\n\n# about one\n[mcp_servers.one] # head\ncommand = 'c'\n\n# the rest\n[z]\nb = 0x10\na = 1\n"
	const hermes = "# mine\nmodel:   m # best\nmcp_servers:\n  # about one\n  one: # head\n    command: 'c' # c\n    args: []\n\n# the rest\nz: 0x10\n"
	for _, c := range []struct {
		name   string
		id     model.AgentType
		in     string
		change func([]model.McpServer) []model.McpServer
		want   string
	}{
		{"toml add", "codex", codex, add, strings.Replace(codex, "command = 'c'\n",
			"command = 'c'\n\n[mcp_servers.two]\nargs = [\"-y\", \"p\"]\ncommand = \"run\"\n\n[mcp_servers.two.env]\nK = \"v\"\n", 1)},
		{"toml disable", "codex", codex, disable, strings.Replace(codex, "command = 'c'\n", "command = 'c'\nenabled = false\n", 1)},
		{"toml delete", "codex", codex, remove("one"), "# mine\nmodel = 'o3' # best\n\n# the rest\n[z]\nb = 0x10\na = 1\n"},
		{"toml rename", "codex", codex, rename, strings.Replace(codex, "[mcp_servers.one] # head\ncommand = 'c'\n", "[mcp_servers.renamed]\ncommand = \"c\"\n", 1)},
		{"toml first server", "codex", "# only this", add,
			"# only this\n\n[mcp_servers.two]\nargs = [\"-y\", \"p\"]\ncommand = \"run\"\n\n[mcp_servers.two.env]\nK = \"v\""},
		{"toml crlf and bom", "codex", "\ufeff" + strings.ReplaceAll(codex, "\n", "\r\n"), disable,
			"\ufeff" + strings.ReplaceAll(strings.Replace(codex, "command = 'c'\n", "command = 'c'\nenabled = false\n", 1), "\n", "\r\n")},
		{"toml enable drops only the line", "codex", "[mcp_servers.a]\n# why\nenabled = false\ncommand = 'c'", enable,
			"[mcp_servers.a]\n# why\ncommand = 'c'"},
		// Found by TestSerializeKeepsTheRestOfTheFile.
		{"toml rename in a list value", "mistral",
			"mcp_servers = [\n  {name='a', transport='stdio', command='c'}, # a\n  # above b\n  {name='b', transport='stdio', command='c'}, # b\n]\n", rename,
			"mcp_servers = [\n  { command = \"c\", disabled = false, name = \"renamed\", transport = \"stdio\" }, # a\n  # above b\n  {name='b', transport='stdio', command='c'}, # b\n]\n"},
		{"toml last of a list value", "mistral",
			"mcp_servers = [ # list\n  {name='a', transport='stdio', command='c'}, # a\n  # above b\n  {name='b', transport='stdio', command='c'} # b\n]\n", remove("b"),
			"mcp_servers = [ # list\n  {name='a', transport='stdio', command='c'} # a\n]\n"},
		{"toml comment-like text", "codex", "s = '''\n# x\n'''\n[mcp_servers.a]\ncommand = 'c'\n", remove("a"), "s = '''\n# x\n'''\n"},
		{"toml scattered server", "codex", "[mcp_servers.a]\ncommand = 'c'\n[z]\n# in z\n\n# env of a\n[mcp_servers.a.env]\nK = 'v'\n[y]\n", remove("a"),
			"[z]\n# in z\n\n[y]\n"},
		{"toml dotted", "codex", "mcp_servers.a.command = 'c' # c\n\n# end\n", add,
			"mcp_servers.a.command = 'c' # c\nmcp_servers.two = { args = [\"-y\", \"p\"], command = \"run\", env = { K = \"v\" } }\n\n# end\n"},
		{"yaml add", "hermes", hermes, add, strings.Replace(hermes, "    args: []\n",
			"    args: []\n  two:\n    command: run\n    args:\n    - -y\n    - p\n    env:\n      K: v\n    enabled: true\n", 1)},
		{"yaml disable", "hermes", hermes, disable, strings.Replace(hermes, "    args: []\n", "    args: []\n    enabled: false\n", 1)},
		{"yaml delete the last", "hermes", hermes, remove("one"), "# mine\nmodel:   m # best\nmcp_servers: {}\n\n# the rest\nz: 0x10\n"},
		{"yaml add to an empty map", "hermes", "mcp_servers: {} # none\nz: 1\n", add,
			"mcp_servers: # none\n  two:\n    command: run\n    args:\n    - -y\n    - p\n    env:\n      K: v\n    enabled: true\nz: 1\n"},
		{"json delete", "cursor", "{\n  \"mcpServers\": {\n    // file note\n\n    // about a\n    \"a\": {\"command\": \"x\"}, // a\n\n    // about b\n    \"b\": {\"command\": \"y\"} // b\n  }\n}", remove("a"),
			"{\n  \"mcpServers\": {\n    // file note\n\n\n    // about b\n    \"b\": {\"command\": \"y\"} // b\n  }\n}"},
	} {
		d := agents.Get(c.id).MCP
		servers, err := Parse(d, c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got, err := Serialize(d, c.change(servers), c.in); err != nil || got != c.want {
			t.Errorf("%s: %v\n--- got\n%s\n--- want\n%s", c.name, err, got, c.want)
		}
	}
}

// Where only a rewrite is right, the file still holds what was meant.
func TestSerializeFallsBackToARewrite(t *testing.T) {
	d := agents.Get("hermes").MCP
	in := "# c\nmcp_servers:\n  a: &a\n    command: run\n  b: *a\n"
	servers, err := Parse(d, in)
	if err != nil {
		t.Fatal(err)
	}
	servers[0].Transport.Command = "other"
	want, err := rewrite(d, servers, in)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Serialize(d, servers, in); err != nil || got != want {
		t.Errorf("%v\n%s\nwant\n%s", err, got, want)
	}
	if Same(d, in, want) || !Same(d, want, "# note\n"+want) {
		t.Error("Same does not tell a changed value from a comment")
	}
}
