package format

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/model"
)

// quoted is a TOML source excerpt, or a value named by a type error.
var quoted = regexp.MustCompile(`(?m)^ *\d* *\|.*\n|(invalid type: string) "[^"]*"`)

// testdata/oracle.json holds the config literals of the Rust format tests (plus
// a few more) with what aghub-cli 2.44.3 read from each and wrote back after
// one add, update, enable, disable or delete.
type oracleCase struct {
	Agent   string            `json:"agent"`
	From    string            `json:"from"`
	In      string            `json:"in"`
	Err     string            `json:"err"`
	Servers []json.RawMessage `json:"servers"`
	Ops     map[string]struct {
		Err    string  `json:"err"`
		Out    *string `json:"out"`
		Server *server `json:"server"` // the result of an update
	} `json:"ops"`
}

// server decodes the oracle's JSON form of a server.
type server struct {
	Name      string
	Enabled   bool
	Transport struct {
		Type         model.TransportType
		Command, URL string
		Args         []string
		Env, Headers map[string]string
		Timeout      *uint64
	}
	Timeout *uint64
}

func (s server) model() model.McpServer {
	t := s.Transport
	return model.McpServer{Name: s.Name, Enabled: s.Enabled, Timeout: s.Timeout, Transport: model.McpTransport{
		Type: t.Type, Command: t.Command, Args: t.Args, Env: t.Env, URL: t.URL, Headers: t.Headers, Timeout: t.Timeout}}
}

func apply(op string, servers []model.McpServer) []model.McpServer {
	out := slices.Clone(servers)
	added := func(t model.McpTransport) []model.McpServer {
		return append(out, model.McpServer{Name: "zz-new", Enabled: true, Transport: t})
	}
	switch op {
	case "stdio":
		return added(stdio("run", []string{"-y", "pkg"}, map[string]string{"K": "v"}))
	case "http":
		t := remote(model.StreamableHTTP, "https://h/mcp", map[string]string{"A": "b c"})
		seconds := uint64(30)
		t.Timeout = &seconds
		return added(t)
	case "sse":
		return added(remote(model.SSE, "https://h/x", nil))
	case "enable", "disable":
		out[0].Enabled = op == "enable"
		return out
	}
	return out[1:]
}

// generic is v as plain JSON, servers without their "source".
func generic(t *testing.T, v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// unordered is a JSONC document without comments and key order.
func unordered(t *testing.T, document string) any {
	parsed, err := jsonc.Parse(document)
	if err != nil {
		t.Fatal(err)
	}
	return generic(t, parsed)
}

func TestOracle(t *testing.T) {
	data, err := os.ReadFile("testdata/oracle.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		d := agents.Get(model.AgentType(c.Agent)).MCP
		servers, err := Parse(d, c.In)
		if c.Err != "" {
			// Unlike Rust's, the errors quote nothing from the file.
			if err == nil || !strings.HasSuffix(quoted.ReplaceAllString(c.Err, "$1"), err.Error()) {
				t.Errorf("%s %s %q\nparse error %v\nwant        %s", c.Agent, c.From, c.In, err, c.Err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s %s %q\nparse: %v", c.Agent, c.From, c.In, err)
			continue
		}
		byName := func(list []any) []any {
			slices.SortStableFunc(list, func(a, b any) int {
				return strings.Compare(a.(map[string]any)["name"].(string), b.(map[string]any)["name"].(string))
			})
			return list
		}
		got, want := []any{}, []any{}
		for _, s := range servers {
			got = append(got, generic(t, s))
		}
		for _, s := range c.Servers {
			want = append(want, generic(t, s))
		}
		// The oracle's OpenCode order is random.
		if d.Format == agents.OpenCodeJSON {
			got, want = byName(got), byName(want)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s %s %q\nservers %v\nwant    %v", c.Agent, c.From, c.In, got, want)
			continue
		}
		for op, result := range c.Ops {
			var next []model.McpServer
			if result.Server == nil {
				next = apply(op, servers)
			} else {
				_, index, _ := strings.Cut(op, ":")
				i, err := strconv.Atoi(index)
				if err != nil {
					t.Fatal(err)
				}
				// The index is into the oracle's order, so match by name.
				var target server
				if err := json.Unmarshal(c.Servers[i], &target); err != nil {
					t.Fatal(err)
				}
				next = slices.Clone(servers)
				next[slices.IndexFunc(next, func(s model.McpServer) bool { return s.Name == target.Name })] = result.Server.model()
			}
			out, err := rewrite(d, next, c.In)
			if err == nil && result.Out != nil {
				// What is written is that, except for what only a rewrite loses.
				kept, err := Serialize(d, next, c.In)
				if err != nil || !Same(d, kept, *result.Out) {
					t.Errorf("%s %s %q\n%s kept %q %v\nwant  %q", c.Agent, c.From, c.In, op, kept, err, *result.Out)
				}
			}
			switch {
			case result.Out == nil:
				// The command layer refuses some operations before serializing.
				if err != nil && !strings.HasPrefix(result.Err, "Unsupported operation") &&
					!strings.HasSuffix(result.Err, err.Error()) {
					t.Errorf("%s %s %q\n%s error %v\nwant %s", c.Agent, c.From, c.In, op, err, result.Err)
				}
			case err != nil:
				t.Errorf("%s %s %q\n%s: %v", c.Agent, c.From, c.In, op, err)
			case d.Format == agents.OpenCodeJSON && len(servers) > 0:
				// Its rewrite order is random too, so only the content compares.
				if !reflect.DeepEqual(unordered(t, out), unordered(t, *result.Out)) {
					t.Errorf("%s %s %q\n%s wrote %q\nwant %q", c.Agent, c.From, c.In, op, out, *result.Out)
				}
			case out != *result.Out:
				t.Errorf("%s %s %q\n%s wrote %q\nwant  %q", c.Agent, c.From, c.In, op, out, *result.Out)
			}
		}
	}
}
