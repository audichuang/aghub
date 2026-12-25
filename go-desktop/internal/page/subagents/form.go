package subagents

// The create panel (components/create-sub-agent-panel.tsx) and the edit form of
// the page.

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

type fields struct {
	name, description, instruction *ui.Signal[string]
	// submitted: errors show from the first try on, then follow what is typed.
	submitted *ui.Signal[bool]
}

func newFields(name, description, instruction string) fields {
	return fields{ui.NewSignal(name), ui.NewSignal(description), ui.NewSignal(instruction), ui.NewSignal(false)}
}

func blank(v string) bool { return strings.TrimSpace(v) == "" }

func (f fields) valid() bool {
	return !blank(f.name.Peek()) && !blank(f.description.Peek()) && !blank(f.instruction.Peek())
}

// show makes the three fields and, after them, the buttons: the React form
// sets them closer than it does the fieldsets. namePlaceholder is the create
// form's alone.
func (v *view) show(f fields, namePlaceholder string, buttons func()) {
	t := v.e.T
	required := func(value *ui.Signal[string], message string) kit.FieldOptions {
		return kit.FieldOptions{Required: true, Error: func() string {
			if f.submitted.Get() && blank(value.Get()) {
				return message
			}
			return ""
		}}
	}
	input := func(value *ui.Signal[string], placeholder string) func() ui.Element {
		return func() ui.Element {
			in := kit.Input(value, true)
			in.Placeholder(placeholder)
			return in.Element
		}
	}
	kit.Fieldset("", func() {
		// The key is the server form's ("Enter a server name."): the app has no
		// other for a missing name.
		kit.Field(t.T("subAgentName"), required(f.name, t.T("validationNameRequired")), input(f.name, namePlaceholder))
		kit.Field(t.T("subAgentDescription"), required(f.description, t.T("validationDescriptionRequired")),
			input(f.description, t.T("subAgentDescriptionPlaceholder")))
	}, nil)
	ui.Column().Style(s.Align(s.Stretch)).Children(func() {
		kit.Fieldset("", func() {
			kit.Field(t.T("subAgentInstruction"), required(f.instruction, t.T("validationInstructionRequired")), func() ui.Element {
				in := kit.TextArea(f.instruction, 2, true)
				in.Placeholder(t.T("subAgentInstructionPlaceholder"))
				in.Style(s.Height(192))
				return in.Element
			})
		}, nil)
		buttons()
	})
}

// formCard is the scrolling card of both forms.
func formCard(title string, above, body func()) {
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			if above != nil {
				above()
			}
			kit.Card().Children(func() {
				kit.CardHeader(func() {
					kit.Text(title, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading).Level(2)
				})
				kit.CardContent(body)
			})
		})
	})
}

func actions(cancel string, onCancel func(), submit func()) {
	ui.Row().Style(s.Justify(s.End), s.Gap(kit.Space2), s.PaddingTop(kit.Space2)).Children(func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", cancel, onCancel)
		submit()
	})
}

// gone reports, once the component being made has gone, that it has.
func gone() *bool {
	left := false
	ui.OnCleanup(func() { left = true })
	return &left
}

func (v *view) createForm() {
	t := v.e.T
	capable := v.data.Peek().capable(v.scope)
	var first []string
	if len(capable) > 0 {
		first = []string{capable[0].ID}
	}
	selected := ui.NewSignalFunc(first, slices.Equal[[]string])
	f := newFields("", "", "")
	failure, pending := ui.NewSignal(""), ui.NewSignal(false)
	left := gone()

	submit := func() {
		if pending.Peek() || len(capable) == 0 {
			return
		}
		f.submitted.Set(true)
		if len(selected.Peek()) == 0 || !f.valid() {
			return
		}
		failure.Set("")
		pending.Set(true)
		agents := slices.Clone(selected.Peek())
		body := api.CreateSubAgentRequest{
			Name:        strings.TrimSpace(f.name.Peek()),
			Description: strings.TrimSpace(f.description.Peek()),
			Instruction: strings.TrimSpace(f.instruction.Peek()),
		}
		info := v.data.Peek().agents.Info
		go func() {
			results, errs := each(agents, func(agent string) (api.SubAgentResponse, error) {
				return v.e.API.CreateSubAgent(context.Background(), agent, v.scope, body, v.root)
			})
			var made []api.SubAgentResponse
			var created, refused, reasons []string
			for i, agent := range agents {
				name := logic.AgentDisplayName(agent, info)
				if errs[i] != nil {
					refused = append(refused, agent)
					reasons = append(reasons, name+": "+errs[i].Error())
					continue
				}
				made = append(made, results[i])
				created = append(created, name)
			}
			if len(made) > 0 {
				v.reread()
			}
			v.e.Post(func() {
				pending.Set(false)
				if len(refused) == 0 {
					if v.root == "" {
						v.success(t.T("subAgentCreated"))
					}
					if !*left {
						v.panel.Set(panel{detailPanel, logic.SubAgentMergeKey(made[0])})
					}
					return
				}
				// One agent's failure reads as the server put it.
				why := strings.Join(reasons, "; ")
				if len(agents) == 1 {
					why = errs[0].Error()
				}
				message := t.T("createError", "error", why)
				if len(created) > 0 {
					message += " " + t.T("batchCreateSucceededOn", "agents", strings.Join(created, ", "))
					// Trying again must not send what exists already.
					selected.Set(refused)
				}
				failure.Set(message)
				if *left {
					v.danger(message, "")
				}
			})
		}()
	}

	formCard(t.T("createSubAgent"), func() {
		kit.DynamicOn(failure.Get, func(message string) {
			if message == "" {
				return
			}
			kit.Notice(kit.NoticeOptions{Status: kit.StatusDanger, Description: message}).
				Label(message).Style(s.MarginBottom(kit.Space4))
		})
	}, func() {
		kit.Form(func() {
			kit.Fieldset("", func() { v.agentSelector(capable, selected, f.submitted) }, nil)
			v.show(f, t.T("subAgentNamePlaceholder"), func() {
				actions(t.T("cancel"), func() { v.panel.Set(panel{}) }, func() {
					kit.DynamicOn(pending.Get, func(busy bool) {
						label := t.T("createSubAgent")
						if busy {
							label = t.T("creating")
						}
						kit.Button(kit.Primary, kit.ButtonMd, "", label, submit).Disabled(busy || len(capable) == 0)
					})
				})
			})
		}, submit)
	})
}

// agentSelector is components/agent-selector.tsx with the red frame
// page.AgentSelector lacks.
func (v *view) agentSelector(agents []api.AgentInfo, selected *ui.Signal[[]string], submitted *ui.Signal[bool]) {
	t := v.e.T
	invalid := func() bool { return submitted.Get() && len(selected.Get()) == 0 }
	ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
		kit.Label(t.T("agents"))
		if len(agents) == 0 {
			kit.Text(t.T("noAgentsAvailable"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
			kit.Text(t.T("noAgentsAvailableHelp"), kit.TextXS, kit.LineXS, kit.Muted)
			return
		}
		options := make([]kit.Option, len(agents))
		for i, a := range agents {
			options[i] = kit.Option{ID: a.ID, Label: a.DisplayName}
		}
		kit.InvalidTagGroup(t.T("agents"), options, selected, invalid)
		// React writes this too, but its FieldError draws nothing outside a field,
		// so there the red frames alone say what is wrong.
		ui.Show(invalid, func() { kit.ErrorText(t.T("validationAgentsRequired")) })
	})
}

func (v *view) editForm(key string) {
	t := v.e.T
	g, ok := v.data.Peek().group(key)
	if !ok {
		v.nothingChosen()
		return
	}
	first := g.primary()
	value := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	f := newFields(first.Name, value(first.Description), value(first.Instruction))
	items := g.items
	left := gone()

	submit := func() {
		if v.updating.Peek() {
			return
		}
		f.submitted.Set(true)
		if !f.valid() {
			return
		}
		// What is there now, or what was, should it have gone meanwhile.
		if g, ok := v.data.Peek().group(key); ok {
			items = g.items
		}
		targets := slices.DeleteFunc(slices.Clone(items), func(item api.SubAgentResponse) bool { return item.Agent == nil })
		name := strings.TrimSpace(f.name.Peek())
		body := api.UpdateSubAgentRequest{
			Name:        &name,
			Description: strings.TrimSpace(f.description.Peek()),
			Instruction: strings.TrimSpace(f.instruction.Peek()),
		}
		info := v.data.Peek().agents.Info
		v.updating.Set(true)
		go func() {
			results, errs := each(targets, func(item api.SubAgentResponse) (api.SubAgentResponse, error) {
				return v.e.API.UpdateSubAgent(context.Background(), item.Name, *item.Agent, scopeOf(item), body, v.root)
			})
			var reasons []string
			for i, item := range targets {
				if errs[i] != nil {
					reasons = append(reasons, logic.AgentDisplayName(*item.Agent, info)+": "+errs[i].Error())
				}
			}
			// After a failure too: the others were written.
			v.reread()
			v.e.Post(func() {
				v.updating.Set(false)
				if len(reasons) > 0 {
					v.danger(t.T("updateSubAgentError"), strings.Join(reasons, "\n"))
					return
				}
				if v.root == "" {
					v.success(t.T("subAgentUpdated"))
				}
				switch {
				case *left:
				case len(results) > 0:
					v.panel.Set(panel{detailPanel, logic.SubAgentMergeKey(results[0])})
				default:
					v.panel.Set(panel{})
				}
			})
		}()
	}

	formCard(t.T("editSubAgent"), nil, func() {
		kit.Form(func() {
			v.show(f, "", func() {
				actions(t.T("cancel"), func() { v.panel.Set(panel{detailPanel, key}) }, func() {
					kit.DynamicOn(v.updating.Get, func(busy bool) {
						label := t.T("save")
						if busy {
							label = t.T("saving")
						}
						kit.Button(kit.Primary, kit.ButtonMd, "", label, submit).Disabled(busy)
					})
				})
			})
		}, submit)
	})
}
