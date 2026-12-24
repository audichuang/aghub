package page_test

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func ptr[T any](v T) *T { return &v }

func TestResources(t *testing.T) {
	mcps, skills := page.NewSelection(), page.NewSelection()
	query, multi := ui.NewSignal(""), ui.NewSignal(false)
	server := api.TransportDto{Type: "stdio", Command: "npx"}
	data := page.ResourceData{
		Mcps: []api.McpResponse{
			{Name: "github", Transport: server, Agent: ptr("claude")},
			{Name: "github", Transport: server, Agent: ptr("codex")},
			{Name: "nobody", Transport: api.TransportDto{Type: "sse", URL: "http://x"}, Agent: ptr("no-such-agent")},
		},
		Skills:    []api.SkillResponse{{Name: "pdf", Agent: ptr("claude")}, {Name: "docx", Agent: ptr("claude")}},
		SubAgents: []api.SubAgentResponse{{Name: "reviewer", Agent: ptr("claude")}},
	}
	var deleted bool
	var sub string
	p := pagetest.Open(t, "/", func(e *page.Env, _ *ui.Route) {
		r := &page.Resources{
			Env: e, Query: query, Data: func() page.ResourceData { return data },
			Mcps: mcps, Skills: skills, MultiSelect: multi,
			SubAgent: func() string { return sub }, OnSelectSubAgent: func(key string) { sub = key },
			OnDelete: func() { deleted = true },
		}
		// As a page lays it out: the list stretches to its row's height.
		ui.Row().Style(s.Grow(1), s.Align(s.Stretch)).Children(r.Show)
	}, stub.Options{}, nil)
	click := func(label string) {
		t.Helper()
		if err := p.Click(label); err != nil {
			t.Fatal(err)
		}
		p.Advance(time.Second)
	}
	for _, want := range []string{"github", "pdf", "docx", "reviewer"} {
		if !p.HasText(want) {
			t.Errorf("missing %q: %q", want, p.Texts())
		}
	}
	if p.HasText("nobody") {
		t.Error("a server of an agent that is not usable shows")
	}
	click("pdf")
	if got := skills.Keys(); !slices.Equal(got, []string{"pdf"}) {
		t.Errorf("chosen %q", got)
	}
	click(p.Env.T.T("multiSelect"))
	click("docx")
	click("github")
	if len(skills.Keys()) != 2 || len(mcps.Keys()) != 1 {
		t.Errorf("checked %q %q", skills.Keys(), mcps.Keys())
	}
	if !p.HasText("3/3") {
		t.Errorf("no floating bar: %q", p.Texts())
	}
	click(p.Env.T.T("deleteSelected"))
	if !deleted {
		t.Error("delete was not asked for")
	}
	click(p.Env.T.T("doneSelecting"))
	if len(skills.Keys())+len(mcps.Keys()) != 0 || p.HasText("3/3") {
		t.Errorf("leaving multi-select keeps %q %q", skills.Keys(), mcps.Keys())
	}
	click("reviewer")
	if sub == "" {
		t.Error("the sub-agent was not chosen")
	}
	query.Set("pdf")
	p.Advance(time.Second)
	if p.HasText("docx") || p.HasText("reviewer") {
		t.Errorf("the search keeps %q", p.Texts())
	}
}

func TestAgentSelectorAndResultStatus(t *testing.T) {
	chosen := ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])
	agents := []api.AgentInfo{{ID: "claude", DisplayName: "Claude Code"}, {ID: "codex", DisplayName: "Codex"}}
	p := pagetest.Open(t, "/", func(e *page.Env, _ *ui.Route) {
		page.AgentSelector(e.T, agents, chosen, page.AgentSelectorOptions{Label: "agents", Error: "pick one"})
		page.AgentSelector(e.T, nil, chosen, page.AgentSelectorOptions{EmptyHelp: "install one"})
		page.ResultStatus("Codex", "error", "done", "no permission")
	}, stub.Options{}, nil)
	if err := p.Click("Codex"); err != nil {
		t.Fatal(err)
	}
	p.Advance(time.Second)
	if got := chosen.Peek(); !slices.Equal(got, []string{"codex"}) {
		t.Errorf("chosen %q", got)
	}
	for _, want := range []string{"pick one", p.Env.T.T("noAgentsAvailable"), "install one", "no permission"} {
		if !p.HasText(want) {
			t.Errorf("missing %q: %q", want, p.Texts())
		}
	}
	if p.HasText("done") {
		t.Error("the status text shows beside the reason")
	}
}
