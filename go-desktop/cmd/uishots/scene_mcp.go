package main

// The states of the MCP page.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	t := i18n.Load("zh-Hant")
	at := func(transport api.TransportDto) string {
		return "/mcp?server=" + url.QueryEscape(logic.McpMergeKey(transport))
	}
	// context7 of the recording.
	remote := at(api.TransportDto{Type: "streamable_http", URL: "https://mcp.context7.com/mcp", Headers: &map[string]string{
		"Authorization": "Bearer example-token-not-real", "X-Client": "aghub", "X-Region": "ap-northeast-1",
	}})
	project := func(p *store.Store) error {
		_, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
		return err
	}
	// press clicks the controls of those labels in turn.
	press := func(labels ...string) func(*app.Model, *ui.Tester) error {
		return func(m *app.Model, tt *ui.Tester) error {
			for _, label := range labels {
				if err := tt.Click(label); err != nil {
					return err
				}
				tt.Advance(time.Second)
				if err := m.Settle(tt, nil); err != nil {
					return err
				}
			}
			return nil
		}
	}
	type step = func(*app.Model, *ui.Tester) error
	then := func(steps ...step) step {
		return func(m *app.Model, tt *ui.Tester) error {
			for _, s := range steps {
				if err := s(m, tt); err != nil {
					return err
				}
			}
			return nil
		}
	}
	// control presses the element ok accepts: a field or a tag, whose name its
	// label or the list's marks also carry.
	control := func(name string, ok func(ui.AccessInfo) bool) step {
		return func(_ *app.Model, tt *ui.Tester) error {
			for _, a := range tt.AccessAll() {
				if a.Name == name && ok(a) {
					tt.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
					tt.Advance(time.Second)
					return nil
				}
			}
			return fmt.Errorf("no control %q", name)
		}
	}
	typed := func(label, text string) step {
		focus := control(label, func(a ui.AccessInfo) bool { return a.Role == ui.RoleTextField || a.Role == ui.RoleSearch })
		return func(m *app.Model, tt *ui.Tester) error {
			if err := focus(m, tt); err != nil {
				return err
			}
			tt.Type(text)
			tt.Advance(time.Second)
			return nil
		}
	}
	// add opens the add menu and picks an item.
	add := func(item string) step { return press(t.T("addMcpServer"), t.T(item)) } //keys: manualCreation importFromJson
	const json = `{"mcpServers":{"filesystem":{"command":"npx","args":["-y","@modelcontextprotocol/server-filesystem"]}}}`
	paste := typed(t.T("jsonConfig"), json)
	create := then(add("manualCreation"), typed(t.T("name"), "filesystem-copy"), typed(t.T("command"), "npx"))
	tag := func(name string) step {
		return control(name, func(a ui.AccessInfo) bool { return a.Selectable || a.Role == ui.RoleCheckBox })
	}
	multi := press(t.T("multiSelect"), "context7")

	scenes = append(scenes,
		scene{name: "mcp-list", at: "/mcp"},
		scene{name: "mcp-detail-http", at: remote},
		scene{name: "mcp-detail-long", at: at(api.TransportDto{Type: "stdio", Command: "uvx", Args: []string{
			"mcp-server-postgres", "--connection-string",
			"postgresql://readonly@db.example.internal:5432/analytics?sslmode=require&application_name=aghub",
		}})},
		scene{name: "mcp-search", at: "/mcp", act: typed(t.T("searchServers"), "git")},
		scene{name: "mcp-outside", at: "/mcp", act: typed(t.T("searchServers"), "context")},
		scene{name: "mcp-nomatch", at: "/mcp", act: typed(t.T("searchServers"), "zzzz")},
		scene{name: "mcp-empty", at: "/mcp", stub: stub.Options{Empty: true}},
		scene{name: "mcp-loading", at: "/mcp", stub: stub.Options{Delay: time.Hour}, loading: true},
		scene{name: "mcp-error", at: "/mcp", stub: stub.Options{Fail: true}},
		scene{name: "mcp-menu", at: "/mcp", act: press(t.T("addMcpServer"))},
		scene{name: "mcp-create", at: "/mcp", act: add("manualCreation")},
		scene{name: "mcp-create-invalid", at: "/mcp", act: then(add("manualCreation"), press(t.T("create")))},
		scene{name: "mcp-create-partial", at: "/mcp", stub: stub.Options{Upstream: mcpWrites("batch-partial")}, act: then(create, tag("Codex"), press(t.T("create")))},
		scene{name: "mcp-create-pending", at: "/mcp", stub: stub.Options{Upstream: mcpWrites("")}, act: then(create, press(t.T("create")))},
		scene{name: "mcp-edit", at: "/mcp", act: press(t.T("editTooltip"))},
		scene{name: "mcp-import", at: "/mcp", act: add("importFromJson")},
		scene{name: "mcp-import-invalid", at: "/mcp", act: then(add("importFromJson"), typed(t.T("jsonConfig"), "{oops"), press(t.T("parseAndImport")))},
		scene{name: "mcp-import-confirm", at: "/mcp", act: then(add("importFromJson"), paste, press(t.T("parseAndImport")))},
		scene{name: "mcp-delete", at: "/mcp", act: press(t.T("deleteTooltip"))},
		scene{name: "mcp-manage", at: "/mcp", act: press(t.T("addToAgent"))},
		scene{name: "mcp-manage-partial", at: "/mcp", stub: stub.Options{Upstream: mcpWrites("reconcile-partial")}, act: then(press(t.T("addToAgent")), tag("Codex"), press(t.T("applyChanges")))},
		scene{name: "mcp-transfer", at: "/mcp", prefs: project, act: press(t.T("transfer"), t.T("selectScopePlaceholder"), "demo-app")},
		scene{name: "mcp-multi", at: "/mcp", act: multi},
		scene{name: "mcp-bulk-delete", at: "/mcp", act: then(multi, press(t.T("deleteSelected")))},
		scene{name: "mcp-bulk-agents", at: "/mcp", act: then(multi, press(t.T("manageAgents")))},
	)
}

// mcpWrites answers the reads of the recordings, and a write with fixture or,
// for a submit still under way, never. It lives as long as the run.
func mcpWrites(fixture string) *url.URL {
	reads := stub.New(stub.Options{Page: "mcp"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodOptions {
			if fixture != "" {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, stub.MCPFixture(fixture))
				return
			}
			<-r.Context().Done()
			return
		}
		reads.ServeHTTP(w, r)
	}))
	u, err := url.Parse(server.URL)
	if err != nil {
		panic(err)
	}
	return u
}
