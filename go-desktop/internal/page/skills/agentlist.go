package skills

// components/skills-agent-list.tsx and agent-list.tsx.

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// agentState is how the last apply went for one agent; the zero one is none.
type agentState struct {
	pending, done bool
	failed        bool
	why           string
}

type states = *ui.Signal[map[string]agentState]

func newStates() states { return ui.NewSignalFunc[map[string]agentState](nil, nil) }

// each gives each of ids the same state.
func each(ids []string, state agentState) map[string]agentState {
	m := make(map[string]agentState, len(ids))
	for _, id := range ids {
		m[id] = state
	}
	return m
}

// results reads a batch answer by agent.
func results(rows []api.OperationResultDto) map[string]agentState {
	m := make(map[string]agentState, len(rows))
	for _, r := range rows {
		state := agentState{done: r.Success, failed: !r.Success}
		if !r.Success {
			state.why = deref(r.Error)
		}
		m[r.Agent] = state
	}
	return m
}

type agentList struct {
	agents   []api.AgentInfo
	selected func() []string
	// change is given the checked ids after a press.
	change func(next []string)
	states states
	// diff is the key under a name with no state: "adding", "removing",
	// "installed" or "unconfigured". It is followed.
	diff func(id string) string
	// locked reports a row that cannot be changed, followed; may be nil.
	locked   func(id string) bool
	disabled func() bool
	// coverage names who shares a slot with an agent; nil for the list that
	// does not say.
	coverage logic.Coverage
	name     string // of the group, for assistive technology
	empty    string
}

// mark draws a result's icon as a picture of its own, not with kit.Icon, to
// work around MyGo beta.15: a disabled row paints into a cached layer, where an
// icon drawn for the first time can be overwritten by the next frame.
func mark(icon string, color s.Color, label string) {
	ui.Image(kit.SVG(icon)).Label(label).Style(
		s.Width(14), s.Height(14), s.TextColor(color), s.NoShrink(true), s.AlignSelf(s.Start),
	)
}

func (d *Dialogs) agentList(l agentList) {
	t := d.e.T
	if len(l.agents) == 0 {
		kit.Text(l.empty, kit.TextSm, kit.LineSm, kit.Muted)
		return
	}
	// The skills list is spaced by gap-1 and tints a checked row, the other by
	// gap-0.5; HeroUI's CheckboxGroup puts 16 over every box on top of it.
	gap, chosen := float32(kit.Space4+kit.Space0_5), kit.SurfaceSecondary
	if l.coverage != nil {
		gap, chosen = kit.Space4+kit.Space1, kit.Accent.Alpha(.1)
	}
	ui.Column().Style(s.PaddingTop(kit.Space4), s.Gap(gap), s.Align(s.Stretch), s.NoShrink(true)).
		Role(ui.RoleGroup).Label(l.name).Children(func() {
		for _, a := range l.agents {
			on := func() bool { return slices.Contains(l.selected(), a.ID) }
			checked := ui.NewSignal(ui.Untrack(on))
			ui.Watch(on, func(now, _ bool) { checked.Set(now) })
			locked := func() bool { return l.locked != nil && l.locked(a.ID) }
			// HeroUI fades a disabled row's text once more.
			faded := s.When(locked, s.Opacity(.5))
			row := kit.CheckboxRow(checked, a.DisplayName, chosen, func() {
				page.AgentIcon(a.ID, a.DisplayName, page.IconSM, false).Style(s.AlignSelf(s.Start))
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space0_5), s.Align(s.Start)).Children(func() {
					kit.Line(a.DisplayName, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), faded)
					if peers := l.coverage[a.ID].SharedWith; len(peers) > 0 {
						names := make([]string, len(peers))
						for i, id := range peers {
							names[i] = id
							if j := slices.IndexFunc(l.agents, func(x api.AgentInfo) bool { return x.ID == id }); j >= 0 {
								names[i] = l.agents[j].DisplayName
							}
						}
						kit.Text(t.T("sourceSharedAgentGroup")+" · "+strings.Join(names, " / "), kit.TextXS, kit.LineXS, kit.Muted).Style(faded)
					}
					type under struct {
						state agentState
						diff  string
					}
					kit.DynamicOn(func() under { return under{l.states.Get()[a.ID], l.diff(a.ID)} }, func(u under) {
						ui.Column().Style(s.Gap(kit.Space0_5), s.Align(s.Start)).Children(func() {
							// React names these marks with keys no language has
							// ("processing", "success", "failed").
							switch {
							case u.state.pending:
								kit.Spin(kit.Icon("ArrowPath", 14, kit.Muted), time.Second).Label(t.T("applying")).Style(s.AlignSelf(s.Start))
							case u.state.done:
								mark("CheckCircle", kit.Success, t.T("done"))
							case u.state.failed:
								mark("XCircle", kit.Danger, t.T("unknownError"))
								if u.state.why != "" {
									kit.Text(u.state.why, kit.TextXS, kit.LineXS, kit.Danger).Role(ui.RoleAlert).Label(u.state.why)
								}
							default:
								text, color := "", kit.Muted
								switch u.diff {
								case "adding":
									text, color = "+ "+t.T("adding"), kit.Success
								case "removing":
									text, color = "− "+t.T("removing"), kit.Danger
								case "installed":
									text = t.T("alreadyAdded")
								case "unconfigured":
									text = t.T("unconfigured")
								}
								if text != "" {
									kit.Text(text, kit.TextXS, kit.LineXS, color).Style(faded)
								}
							}
						})
					})
				})
			})
			row.Disabled(func() bool { return l.disabled() || locked() })
			row.OnChange(func() {
				next := slices.DeleteFunc(slices.Clone(l.selected()), func(id string) bool { return id == a.ID })
				if checked.Peek() {
					next = append(next, a.ID)
				}
				l.change(next)
				// A shared slot may answer otherwise than the press asked.
				checked.Set(ui.Untrack(on))
			})
		}
	})
}
