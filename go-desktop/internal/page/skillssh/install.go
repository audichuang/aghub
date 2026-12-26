package skillssh

import (
	"context"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// installer is the install dialog (components/install-modal.tsx and
// hooks/use-skill-install.ts).
type installer struct {
	e       *page.Env
	open    *ui.Signal[bool]
	current *ui.Signal[*install]
	gone    bool // the page was left
}

// install is one opening of the dialog. What an earlier one was still waiting
// for lands in its own, so it never shows in a later one.
type install struct {
	skill          api.MarketSkill
	agents         *ui.Signal[[]string]
	all, toProject *ui.Signal[bool]
	project        *ui.Signal[string]
	results        *ui.Signal[[]logic.InstallResult]
	via            api.ZIPNote // the web's ZIP stood in for git
}

func newInstaller(e *page.Env) *installer {
	return &installer{e: e, open: ui.NewSignal(false), current: ui.NewSignal[*install](nil)}
}

func (in *installer) show(skill api.MarketSkill) {
	in.current.Set(&install{
		skill: skill, agents: ui.NewSignalFunc([]string(nil), slices.Equal[[]string]), all: ui.NewSignal(false), toProject: ui.NewSignal(false),
		project: ui.NewSignal(""), results: ui.NewSignalFunc([]logic.InstallResult(nil), slices.Equal[[]logic.InstallResult]),
	})
	in.open.Set(true)
}

// targets are the usable agents whose skills can be changed in the scope.
func (in *installer) targets(x *install) []api.AgentInfo {
	scope := "global"
	if x.toProject.Get() && len(in.e.Projects()) > 0 {
		scope = "project"
	}
	return slices.DeleteFunc(in.e.Agents().UsableInfo(), func(a api.AgentInfo) bool { return !logic.SupportsSkillMutation(a, scope) })
}

// chosen is what was picked among the agents on screen, in the order picked: a
// pick the scope hides is not installed to.
func (in *installer) chosen(x *install) []string {
	shown := in.targets(x)
	var out []string
	for _, id := range x.agents.Get() {
		if slices.ContainsFunc(shown, func(a api.AgentInfo) bool { return a.ID == id }) {
			out = append(out, id)
		}
	}
	return out
}

func (in *installer) submit(x *install) {
	e := in.e
	projects := e.Projects()
	var target logic.InstallTarget
	target.SetToProject(x.toProject.Peek(), projects)
	if target.ToProject(projects) {
		target.ProjectID = x.project.Peek()
	}
	chosen := in.chosen(x)
	body, ok := target.Request(x.skill, chosen, x.all.Peek(), projects)
	if !ok {
		return
	}
	pending := logic.PendingInstalls(chosen, e.Agents().Info)
	x.results.Set(pending)
	in.send(x, body, pending, nil)
}

// send installs body; before is what an earlier send answered for the skills
// that body does not ask for again.
func (in *installer) send(x *install, body api.InstallSkillRequest, pending []logic.InstallResult, before []api.GitInstallResultEntry) {
	e := in.e
	failed := e.T.T("skillInstallFailed")
	go func() {
		response, err := e.API.InstallSkill(x.via.Context(context.Background()), body)
		e.Post(func() {
			// A request that failed may still have written something.
			e.Queries.SkillsWritten()
			response.Agents = logic.MergeInstall(before, response.Agents, body.Skills)
			e.WordRefusals(response.Agents)
			settled := logic.SettleInstalls(pending, response, err, failed)
			x.results.Set(settled)
			if !body.AcceptFindings {
				e.AskRows(response.Agents, func(labels []string, judged map[string]string) {
					all := false
					body.Skills, body.InstallAll, body.AcceptFindings, body.Judged = labels, &all, true, judged
					x.results.Set(pending)
					in.send(x, body, pending, response.Agents)
				})
			}
			if !in.gone && in.open.Peek() && in.current.Peek() == x {
				return
			}
			// Nobody is looking at the results, so failures are told.
			for _, r := range settled {
				if r.Status == "error" {
					e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: r.DisplayName + ": " + r.Error})
				}
			}
		})
	}()
}

// dialog is part of the page's body.
func (in *installer) dialog() {
	ui.OnCleanup(func() { in.gone = true })
	t := in.e.T
	// The install whose results are showing, nil while picking.
	phase := func() *install {
		x := in.current.Get()
		if x == nil || len(x.results.Get()) == 0 {
			return nil
		}
		return x
	}
	kit.Modal(in.open, kit.ModalOptions{Title: t.T("installSkill"), Width: 512, Close: t.T("menu.close")}, func() {
		kit.DynamicOn(in.current.Get, func(x *install) {
			if x == nil {
				return
			}
			// HeroUI's modal body reaches 3px past the dialog's padding on each side.
			ui.Column().Style(s.Padding(kit.Space4, kit.Space4-3), s.Align(s.Stretch), s.NoShrink(true), s.TextColor(kit.Foreground)).Children(func() {
				// Nothing is between the card and what follows it: its "mb-0"
				// undoes the React body's spacing below it.
				ui.Column().Style(s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary), s.PaddingX(kit.Space3), s.PaddingY(10), s.Align(s.Stretch)).Children(func() {
					kit.DynamicOn(x.all.Get, func(all bool) {
						name := x.skill.Name
						if all {
							name = ""
						}
						skillInfo(name, x.skill.Source, kit.TextSm, kit.LineSm)
					})
				})
				ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
					kit.DynamicOn(func() bool { return len(x.results.Get()) > 0 }, func(done bool) {
						if done {
							in.results(x)
							return
						}
						in.picker(x)
					})
				})
			})
		})
	}, func() {
		kit.DynamicOn(phase, func(done *install) {
			if done != nil {
				kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("done"), func() { in.open.Set(false) })
				return
			}
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { in.open.Set(false) })
			kit.Button(kit.Primary, kit.ButtonMd, "", t.T("install"), func() { in.submit(in.current.Peek()) }).Disabled(func() bool {
				x := in.current.Get()
				return x == nil || len(in.chosen(x)) == 0 || x.toProject.Get() && x.project.Get() == ""
			})
		})
	})
}

func (in *installer) picker(x *install) {
	e, t := in.e, in.e.T
	kit.Text(t.T("selectAgentsForSkill"), kit.TextSm, kit.LineSm, kit.Muted)
	ui.Dynamic(func() {
		switch a := e.Agents(); {
		case a.Err != nil:
			page.LoadError(e, a.Err.Error(), e.RetryAgents)
		case !a.Loaded:
			ui.Row().Style(s.Justify(s.Center), s.PaddingY(kit.Space2)).Children(func() { kit.Spinner(kit.Space6) })
		default:
			targets := in.targets(x)
			if len(targets) == 0 {
				page.AgentSelector(t, nil, x.agents, page.AgentSelectorOptions{Empty: t.T("noTargetAgents")})
				return
			}
			options := make([]kit.Option, len(targets))
			for i, a := range targets {
				options[i] = kit.Option{ID: a.ID, Label: a.DisplayName}
			}
			// page.AgentSelector tints what is chosen, which React does not on a card.
			kit.CardTagGroup("", options, x.agents, true)
		}
	})
	kit.CheckboxDescribed(x.all, t.T("installAllSkills"), t.T("installAllSkillsDescription"), kit.CheckOptions{Secondary: true})
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		kit.DynamicOn(func() bool { return len(e.Projects()) > 0 }, func(some bool) {
			help := "noProjectsHelp"
			if some {
				help = "installToProjectDescription"
			}
			box := kit.CheckboxDescribed(x.toProject, t.T("installToProject"), t.T(help), kit.CheckOptions{Secondary: true}) //keys: noProjectsHelp installToProjectDescription
			// Leaving the project scope forgets the project.
			box.OnChange(func() {
				if !x.toProject.Peek() {
					x.project.Set("")
				}
			})
			box.Disabled(!some)
		})
		ui.Show(x.toProject.Get, func() {
			ui.Dynamic(func() { page.ProjectSelector(t, e.Projects(), x.project) })
		})
	})
}

func (in *installer) results(x *install) {
	t := in.e.T
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		kit.DynamicOn(func() int { return pendingOf(x.results.Get()) }, func(int) {
			for _, r := range x.results.Peek() {
				said := ""
				switch r.Status {
				case "pending":
					said = t.T("installing")
				case "success":
					said = page.ViaZIP(t, t.T("installSuccess"), &x.via)
				}
				resultStatus(r.DisplayName, r.Status, said, r.Error)
			}
		})
	})
}

func pendingOf(results []logic.InstallResult) int {
	n := 0
	for _, r := range results {
		if r.Status == "pending" {
			n++
		}
	}
	return n
}
