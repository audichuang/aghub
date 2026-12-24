package format

import (
	"reflect"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/model"
)

// The tests of crates/agents/src/format/mcp_policy.rs, with the same literals.

// Every mixed-entry sentence, through the dialect's real parse path.
func TestEveryDialectEmitsTheMixedSentenceItsUsersAlreadySee(t *testing.T) {
	for _, c := range []struct {
		id               model.AgentType
		config, sentence string
	}{
		{"grok", "[mcp_servers.m]\ncommand = \"c\"\nurl = \"u\"\n",
			"Grok MCP server `m` mixes stdio keys (command/args/env) with remote keys (url/headers/type)"},
		{"hermes", "mcp_servers:\n  m:\n    command: c\n    url: u\n",
			"Hermes MCP server `m` mixes stdio keys (command/args/env) with remote keys (url/headers)"},
		{"codex", "[mcp_servers.m]\ncommand = \"c\"\nurl = \"u\"\n",
			"Codex MCP server `m` mixes stdio keys (command) with remote keys (url)"},
		{"mistral", "[[mcp_servers]]\nname = \"m\"\ntransport = \"stdio\"\ncommand = \"c\"\nurl = \"u\"\n",
			"Mistral Vibe MCP server `m` mixes stdio keys (command) with remote keys (url)"},
		{"openclaw", `{"mcp":{"servers":{"m":{"command":"c","url":"u"}}}}`,
			"OpenClaw MCP server `m` mixes stdio keys (command) with remote keys (url)"},
		{"opencode", `{"mcp":{"m":{"command":["c"],"url":"u"}}}`,
			"OpenCode MCP server `m` mixes stdio keys (command) with remote keys (url)"},
		{"claude", `{"mcpServers":{"m":{"command":"c","url":"u"}}}`,
			"MCP server 'm' cannot contain both command and url"},
	} {
		_, err := Parse(dialect(c.id), c.config)
		if err == nil || !strings.Contains(err.Error(), c.sentence) {
			t.Errorf("%s: users see %v, not %q", c.id, err, c.sentence)
		}
	}
}

func TestEachDialectReadsItsOwnRemoteTagSpelling(t *testing.T) {
	for _, c := range []struct {
		id     model.AgentType
		config string
		want   model.TransportType // "" = refused
	}{
		{"grok", "[mcp_servers.r]\nurl = \"u\"\ntype = \"sse\"\n", model.SSE},
		{"hermes", "mcp_servers:\n  r:\n    url: u\n    transport: sse\n", model.SSE},
		{"grok", "[mcp_servers.r]\nurl = \"u\"\n", model.StreamableHTTP},
		{"hermes", "mcp_servers:\n  r:\n    url: u\n", model.StreamableHTTP},
		{"hermes", "mcp_servers:\n  r:\n    url: u\n    transport: streamable-http\n", model.StreamableHTTP},
		{"grok", "[mcp_servers.r]\nurl = \"u\"\ntype = \"streamable-http\"\n", ""},
	} {
		servers, err := Parse(dialect(c.id), c.config)
		var got model.TransportType
		if err == nil {
			got = servers[0].Transport.Type
		}
		if got != c.want {
			t.Errorf("%s %q: %q %v", c.id, c.config, got, err)
		}
	}
}

func TestUnknownTagIsRejectedAndNamesTheDialectsOwnKey(t *testing.T) {
	for _, c := range []struct {
		id          model.AgentType
		config, key string
	}{
		{"grok", "[mcp_servers.r]\nurl = \"u\"\ntype = \"grpc\"\n", "type"},
		{"hermes", "mcp_servers:\n  r:\n    url: u\n    transport: grpc\n", "transport"},
	} {
		_, err := Parse(dialect(c.id), c.config)
		if err == nil || !strings.Contains(err.Error(), "grpc") || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%s: %v", c.id, err)
		}
	}
}

// What each dialect writes per transport, and that an absent env or header map
// writes no key: the serialize_fields and refuse_unwritable tests, seen through
// the writers.
func TestWrittenTransportFields(t *testing.T) {
	stdioEnv := stdio("mycmd", []string{"--a", "--b"}, map[string]string{"K": "V"})
	sse := remote(model.SSE, "https://x/sse", map[string]string{"H": "1"})
	for _, id := range []model.AgentType{"grok", "hermes"} {
		for _, transport := range []model.McpTransport{
			stdioEnv, stdio("c", nil, nil), sse, remote(model.StreamableHTTP, "u", nil),
		} {
			want := []model.McpServer{{Name: "x", Enabled: true, Transport: transport}}
			out, err := Serialize(dialect(id), want, "")
			if err != nil {
				t.Fatal(err)
			}
			got, err := Parse(dialect(id), out)
			if err != nil || !reflect.DeepEqual(got[0].Transport, transport) {
				t.Errorf("%s: %+v read back as %+v (%v)\n%s", id, transport, got, err, out)
			}
			if transport.Type == model.StreamableHTTP && (strings.Contains(out, "type") ||
				strings.Contains(out, "transport") || strings.Contains(out, "headers")) {
				t.Errorf("%s: streamable HTTP writes url only:\n%s", id, out)
			}
			if transport.Command == "c" && strings.Contains(out, "env") {
				t.Errorf("%s: an absent env was written:\n%s", id, out)
			}
		}
	}
}
