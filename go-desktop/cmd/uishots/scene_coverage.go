package main

// The states of the coverage page.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// coverageHold, as the body of a route, never answers it.
const coverageHold = ""

// coverageAnswering stands behind the stub and answers some routes otherwise: a
// write held for ever, or bodies the recordings do not have.
func coverageAnswering(routes map[string]string) stub.Options {
	recorded := stub.New(stub.Options{Page: "coverage"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[strings.TrimPrefix(r.URL.Path, "/api/v1/")]
		switch {
		case !ok:
			recorded.ServeHTTP(w, r)
		case body == coverageHold:
			// The server sees the client leave only once the body is read.
			io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, body)
		}
	}))
	u, err := url.Parse(server.URL)
	if err != nil {
		panic(err)
	}
	return stub.Options{Upstream: u}
}

const coverageRefused = `{"success_count":0,"failed_count":1,"results":[{"agent":"cursor","scope":"global","project_root":null,"action":"copy","success":false,"ok":false,"already_present":false,"error":"cursor reads the shared copy in ~/.agents/skills, so it cannot be unlinked for that agent alone"}]}`

// coverageManyAgents are more columns than the window holds.
func coverageManyAgents() map[string]string {
	var agents, detected []string
	for _, id := range []string{"claude", "codex", "cursor", "opencode", "pi", "gemini", "copilot", "windsurf", "cline", "amp", "kimi", "zed"} {
		both := `{"global":true,"project":true}`
		agents = append(agents, fmt.Sprintf(`{"id":%q,"display_name":%q,"capabilities":{"skills":{"scopes":%s,"universal":false,"mutable_global":true,"mutable_project":true},"mcp":{"scopes":%s,"stdio":true,"remote":true,"enable_disable":false},"sub_agents":{"scopes":%s}},"skills_paths":{"global_read":[],"global_write":null,"project_read":[],"project_write":null}}`,
			id, strings.ToUpper(id[:1])+id[1:], both, both, both))
		detected = append(detected, fmt.Sprintf(`{"id":%q,"has_global_directory":true,"has_cli":true,"is_available":true}`, id))
	}
	return map[string]string{"agents": "[" + strings.Join(agents, ",") + "]", "agents/availability": "[" + strings.Join(detected, ",") + "]"}
}

func coverageClick(label string) func(*app.Model, *ui.Tester) error {
	return func(_ *app.Model, tt *ui.Tester) error {
		if err := tt.Click(label); err != nil {
			return err
		}
		// The write and the reads after it answer on goroutines.
		for range 20 {
			tt.Advance(50 * time.Millisecond)
			time.Sleep(10 * time.Millisecond)
		}
		// MyGo hovers a cell enabled again only once the mouse comes back to
		// it; the browser does at once.
		if r, ok := tt.Find(label); ok {
			tt.MoveTo(ui.Point{X: r.X - 20, Y: r.Center().Y})
			tt.MoveTo(r.Center())
			tt.Advance(50 * time.Millisecond)
		}
		return nil
	}
}

func coverageSearch(text string) func(*app.Model, *ui.Tester) error {
	return func(_ *app.Model, tt *ui.Tester) error {
		if err := tt.Focus(i18n.Load("zh-Hant").T("search")); err != nil {
			return err
		}
		tt.Type(text)
		return nil
	}
}

// The loading scene names another page, or the delay would hold the agents,
// without which the app never shows a page.
func init() {
	const at = "/coverage"
	scenes = append(scenes,
		scene{name: "coverage-data", at: at},
		scene{name: "coverage-wide", at: at, stub: coverageAnswering(coverageManyAgents())},
		scene{name: "coverage-scrolled", at: at, stub: coverageAnswering(coverageManyAgents()), act: func(_ *app.Model, tt *ui.Tester) error {
			tt.Scroll(ui.Point{X: 700, Y: 400}, 500, 0)
			return nil
		}},
		scene{name: "coverage-search", at: at, act: coverageSearch("pdf")},
		scene{name: "coverage-noresults", at: at, act: coverageSearch("nothing")},
		scene{name: "coverage-empty", at: at, stub: stub.Options{Empty: true}},
		scene{name: "coverage-noagents", at: at, stub: coverageAnswering(map[string]string{"agents/availability": "[]"})},
		scene{name: "coverage-loading", at: at, stub: stub.Options{Delay: time.Hour, Page: "slow"}, loading: true},
		scene{name: "coverage-error", at: at, stub: stub.Options{Broken: "agents/all/skills"}},
		scene{name: "coverage-mcperror", at: at, stub: stub.Options{Broken: "agents/all/mcps"}},
		scene{name: "coverage-blocked", at: at, act: coverageClick("docx — Claude Code：已安裝")},
		scene{name: "coverage-pending", at: at, stub: coverageAnswering(map[string]string{"skills/reconcile": coverageHold}), act: coverageClick("pdf — Cursor：可新增")},
		scene{name: "coverage-refused", at: at, stub: coverageAnswering(map[string]string{"skills/reconcile": coverageRefused}), act: coverageClick("pdf — Cursor：可新增")},
		scene{name: "coverage-project", at: at, prefs: func(p *store.Store) error {
			_, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
			return err
		}, act: func(m *app.Model, tt *ui.Tester) error {
			for _, label := range []string{i18n.Load("zh-Hant").T("scope"), "demo-app"} {
				if err := tt.Click(label); err != nil {
					return err
				}
				tt.Advance(time.Second)
			}
			return m.Settle(tt, nil)
		}},
	)
}
