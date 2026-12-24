package format

import (
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

// The tests of crates/agents/src/format/mod.rs, with the same literals.

func dialect(id model.AgentType) *agents.Dialect { return agents.Get(id).MCP }

func srv() model.McpServer {
	return model.McpServer{Name: "srv", Enabled: true, Transport: stdio("run", nil, nil)}
}

func unmanaged(t *testing.T, id model.AgentType, server model.McpServer, original string) bool {
	t.Helper()
	got, err := UnmanagedSourceFields(dialect(id), server, original)
	if err != nil {
		t.Fatalf("%s %q: %v", id, original, err)
	}
	return got
}

func TestNestedNativeFieldsAndObjectToScalarChangesAreUnrepresented(t *testing.T) {
	parse := func(text string) any {
		v, err := jsonc.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	canonical := parse(`{"transport":{"type":"stdio"}, "enabled":true}`)
	for raw, want := range map[string]bool{
		`{"transport":{"type":"stdio","native":{"mode":"strict"}}}`: true,
		`{"transport":{"type":{"native":"stdio"}}}`:                 true,
		`{"transport":{"type":"stdio"}}`:                            false,
	} {
		if got := hasUnrepresentedShape(parse(raw), canonical); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

func TestNativeExtraGuardCoversJSONTOMLAndYAML(t *testing.T) {
	for _, c := range []struct {
		id           model.AgentType
		clean, extra string
	}{
		{"cursor",
			`{"mcpServers":{"srv":{"type":"stdio","command":"run"}}}`,
			`{"mcpServers":{"srv":{"type":"stdio","command":"run","oauth":{"clientId":"x"}}}}`},
		{"codex",
			"[mcp_servers.srv]\ncommand = \"run\"\n",
			"[mcp_servers.srv]\ncommand = \"run\"\nsampling = true\n"},
		{"hermes",
			"mcp_servers:\n  srv:\n    command: run\n",
			"mcp_servers:\n  srv:\n    command: run\n    sampling: true\n"},
		{"mistral",
			"[[mcp_servers]]\nname = \"srv\"\ntransport = \"stdio\"\ncommand = \"run\"\n",
			"[[mcp_servers]]\nname = \"other\"\ntransport = \"stdio\"\ncommand = \"other\"\n[[mcp_servers]]\nname = \"srv\"\ntransport = \"stdio\"\ncommand = \"run\"\nrequired = true\n"},
	} {
		if unmanaged(t, c.id, srv(), c.clean) {
			t.Errorf("%s clean", c.id)
		}
		if !unmanaged(t, c.id, srv(), c.extra) {
			t.Errorf("%s native extra", c.id)
		}
	}
}

func TestEmptyContainersAndLegacyAliasesAreNotUnmanagedFields(t *testing.T) {
	for _, raw := range []string{
		`{"mcpServers":{"srv":{"command":"run","args":[]}}}`,
		`{"mcpServers":{"srv":{"command":"run","env":{}}}}`,
	} {
		if unmanaged(t, "cursor", srv(), raw) {
			t.Error(raw)
		}
	}
	// A non-empty foreign value is still data the model cannot carry.
	if !unmanaged(t, "cursor", srv(), `{"mcpServers":{"srv":{"command":"run","cwd":"/x"}}}`) {
		t.Error("cwd")
	}
	raw := `{"mcpServers":{"srv":{"url":"https://x.test/mcp"}}}`
	servers, err := Parse(dialect("windsurf"), raw)
	if err != nil {
		t.Fatal(err)
	}
	if unmanaged(t, "windsurf", servers[0], raw) {
		t.Error("windsurf url")
	}
}

func TestNativeExtraGuardAcceptsEveryDialectsOwnCleanOutput(t *testing.T) {
	checked := 0
	for _, d := range agents.All {
		if !d.MCPStdio {
			continue
		}
		canonical, err := Serialize(d.MCP, []model.McpServer{srv()}, "")
		if err != nil {
			t.Fatalf("%s: %v", d.ID, err)
		}
		if unmanaged(t, d.ID, srv(), canonical) {
			t.Error(d.ID)
		}
		checked++
	}
	if checked < 20 {
		t.Errorf("only %d agents checked", checked)
	}
}
