package format

import (
	"math"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
)

// The Rust serializer tests no command can reach: they build the servers by
// hand (timeouts, SSE).
func TestSerializeBuiltByHand(t *testing.T) {
	withTimeout := func(seconds uint64) []model.McpServer {
		s := stdio("c", nil, nil)
		s.Timeout = &seconds
		return []model.McpServer{{Name: "s", Enabled: true, Transport: s}}
	}
	sse := []model.McpServer{{Name: "s", Enabled: true, Transport: remote(model.SSE, "https://h", nil)}}
	refusals := []struct {
		agent   model.AgentType
		servers []model.McpServer
		want    string
	}{
		{"mistral", withTimeout(0), "positive"},
		{"mistral", withTimeout(math.MaxUint64), "integer range"},
		{"codex", withTimeout(math.MaxUint64), "integer range"},
		{"codex", sse, "uses SSE"},
		{"mistral", sse, "uses SSE"},
		{"opencode", sse, "uses SSE"},
	}
	for _, r := range refusals {
		_, err := Serialize(agents.Get(r.agent).MCP, r.servers, "")
		if err == nil || !strings.Contains(err.Error(), r.want) {
			t.Errorf("%s: got %v, want %q", r.agent, err, r.want)
		}
	}

	mistral := agents.Get("mistral").MCP
	entry := "[[mcp_servers]]\nname = \"s\"\ntransport = \"stdio\"\ncommand = \"c\"\n"
	// An unchanged value keeps its spelling, even one Vibe would refuse.
	for _, kept := range []string{"tool_timeout_sec = 30.0\n", "tool_timeout_sec = 0\n"} {
		servers, err := Parse(mistral, entry+kept)
		if err != nil {
			t.Fatal(err)
		}
		out, err := Serialize(mistral, servers, entry+kept)
		if err != nil || !strings.Contains(out, kept) {
			t.Errorf("%q was rewritten: %q %v", kept, out, err)
		}
	}
	for _, unreadable := range []string{"0.5", "1.9", "1e19", "\"30\""} {
		if _, err := Parse(mistral, entry+"tool_timeout_sec = "+unreadable+"\n"); err == nil ||
			!strings.Contains(err.Error(), "tool_timeout_sec") {
			t.Errorf("%s: %v", unreadable, err)
		}
	}
	servers := []model.McpServer{{Name: "s", Enabled: true, Transport: stdio("c", nil, nil)}}
	out, err := Serialize(mistral, servers, entry+"tool_timeout_sec = 30\n")
	if err != nil || strings.Contains(out, "tool_timeout_sec") {
		t.Errorf("removed timeout stayed: %q %v", out, err)
	}
}
