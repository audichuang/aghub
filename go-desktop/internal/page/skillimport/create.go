package skillimport

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// CreateOptions describe a CreatePanel.
type CreateOptions struct {
	// ProjectPath is the project the skill goes into, "" for the global scope.
	ProjectPath string
	// OnDone leaves the panel: cancel, or every agent got the skill.
	OnDone func()
}

// agentForm is what the create and the folder panel share: the agents picked,
// and one request for each.
type agentForm struct {
	e         *page.Env
	agents    *ui.Signal[[]string]
	seeded    bool
	submitted *ui.Signal[bool]
	pending   *ui.Signal[bool]
	failure   *ui.Signal[string]
	left      func() bool
	// settled follows each send; may be nil.
	settled func()
}

func newAgentForm(e *page.Env) *agentForm {
	return &agentForm{
		e: e, agents: ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		submitted: ui.NewSignal(false), pending: ui.NewSignal(false), failure: ui.NewSignal(""), left: gone(),
	}
}

// selector picks among agents, the first of them to begin with.
func (f *agentForm) selector(agents []api.AgentInfo) {
	if !f.seeded && len(agents) > 0 {
		f.seeded = true
		f.agents.Set([]string{agents[0].ID})
	}
	agentTags(f.e, f.e.T.T("targetAgent"), agents, f.agents, func() string {
		if f.submitted.Get() && len(f.agents.Get()) == 0 {
			return f.e.T.T("validationAgentsRequired")
		}
		return ""
	})
}

// required is the message under an empty field once a submit was tried.
func (f *agentForm) required(value *ui.Signal[string], message string) func() string {
	return func() string {
		if f.submitted.Get() && strings.TrimSpace(value.Get()) == "" {
			return message
		}
		return ""
	}
}

// send runs call for every picked agent. Those that succeeded are unpicked, so
// that trying again does not repeat them.
func (f *agentForm) send(failedKey string, call func(context.Context, string) error, onDone func()) {
	ids := slices.Clone(f.agents.Peek())
	if f.pending.Peek() || len(ids) == 0 {
		return
	}
	f.pending.Set(true)
	f.failure.Set("")
	eachAgent(f.e, ids, call, func(failed failures) {
		f.pending.Set(false)
		if f.settled != nil {
			defer f.settled()
		}
		if len(failed.ids) == 0 {
			if !f.left() && onDone != nil {
				onDone()
			}
			return
		}
		message := f.e.T.T(failedKey, "error", failed.text()) //keys: createError importError
		f.failure.Set(message)
		f.agents.Set(failed.ids)
		if f.left() {
			f.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: message})
		}
	})
}

// footer is cancel and the submit button, which names the action running.
func (f *agentForm) footer(agents []api.AgentInfo, idle, running string, cancel, submit func()) {
	kit.Button(kit.Secondary, kit.ButtonMd, "", f.e.T.T("cancel"), cancel)
	kit.DynamicOn(f.pending.Get, func(pending bool) {
		label := idle
		if pending {
			label = running
		}
		kit.Button(kit.Primary, kit.ButtonMd, "", label, submit).Disabled(pending || len(agents) == 0)
	})
}

// CreatePanel is CreateSkillPanel.
func CreatePanel(e *page.Env, o CreateOptions) {
	t := e.T
	f := newAgentForm(e)
	name, description, content := ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal("")
	author, tools := ui.NewSignal(""), ui.NewSignal("")

	trimmed := func(v *ui.Signal[string]) *string {
		if text := strings.TrimSpace(v.Peek()); text != "" {
			return &text
		}
		return nil
	}
	submit := func() {
		f.submitted.Set(true)
		if strings.TrimSpace(name.Peek()) == "" || strings.TrimSpace(description.Peek()) == "" || strings.TrimSpace(content.Peek()) == "" {
			return
		}
		body := api.CreateSkillRequest{
			Name: strings.TrimSpace(name.Peek()), Description: trimmed(description), Author: trimmed(author), Content: trimmed(content),
		}
		var names []string
		for _, tool := range strings.Split(tools.Peek(), ",") {
			if tool = strings.TrimSpace(tool); tool != "" {
				names = append(names, tool)
			}
		}
		if len(names) > 0 {
			body.Tools = &names
		}
		f.send("createError", func(ctx context.Context, agent string) error {
			_, err := e.API.CreateSkill(ctx, agent, body, o.ProjectPath)
			return err
		}, o.OnDone)
	}

	scroller(func() {
		errorAlert(f.failure.Get)
		panelCard(t.T("createCustomSkill"), func() {
			withAgents(e, func(all []api.AgentInfo) {
				agents := mutable(all, scopeOf(o.ProjectPath))
				kit.Form(func() {
					kit.Fieldset("", func() {
						kit.Field(t.T("skillName"), kit.FieldOptions{Required: true, Error: f.required(name, t.T("validationSkillNameRequired"))}, func() ui.Element {
							return kit.Input(name, true).Placeholder(t.T("skillNamePlaceholder")).Element
						})
						kit.Field(t.T("description"), kit.FieldOptions{Required: true, Error: f.required(description, t.T("validationDescriptionRequired"))}, func() ui.Element {
							in := kit.TextArea(description, 2, true).Placeholder(t.T("descriptionPlaceholder"))
							return in.Element.Style(s.Height(96))
						})
						kit.Field(t.T("content"), kit.FieldOptions{Required: true, Description: t.T("skillContentHelp"), Error: f.required(content, t.T("validationContentRequired"))}, func() ui.Element {
							in := kit.TextArea(content, 2, true).Placeholder(t.T("skillContentPlaceholder"))
							return in.Element.Style(s.Height(192), s.Font("monospace"))
						})
						f.selector(agents)
					}, nil)
					kit.Fieldset("", func() {
						kit.Field(t.T("author"), kit.FieldOptions{}, func() ui.Element {
							return kit.Input(author, true).Placeholder(t.T("authorPlaceholder")).Element
						})
						kit.Field(t.T("requiredTools"), kit.FieldOptions{Description: t.T("csvToolsHelp")}, func() ui.Element {
							return kit.Input(tools, true).Placeholder(t.T("toolsPlaceholder")).Element
						})
					}, nil)
					ui.Row().Style(
						// CSS keeps a sticky row inside the scroller's padding; MyGo
						// measures from its edge.
						s.Position(s.Sticky), s.Bottom(kit.Space6), s.ZIndex(1), s.Background(kit.Surface), s.PaddingY(kit.Space3), s.Gap(kit.Space2), s.Justify(s.End),
					).Children(func() {
						f.footer(agents, t.T("create"), t.T("creating"), o.OnDone, submit)
					})
				}, submit)
			})
		})
	})
}
