// Package deeplink is the dialog that reviews an aghub://import link. The link
// is untrusted: nothing of it is written until Install is pressed.
package deeplink

// components/deep-link-import-modal.tsx and the intent queue of App.tsx.

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// inbox holds the links not yet closed: they wait for a window, and outlive a
// switch of connection.
var inbox struct {
	sync.Mutex
	waiting []logic.DeepLinkIntent
	arrived func()
}

// Deliver queues a link for review. Any goroutine may call it, before there is
// a window too.
func Deliver(intent logic.DeepLinkIntent) {
	inbox.Lock()
	inbox.waiting = append(inbox.waiting, intent)
	arrived := inbox.arrived
	inbox.Unlock()
	if arrived != nil {
		arrived()
	}
}

// Clear forgets the links not closed yet, for tests and screenshots.
func Clear() {
	inbox.Lock()
	defer inbox.Unlock()
	inbox.waiting = nil
}

func head() (logic.DeepLinkIntent, bool) {
	inbox.Lock()
	defer inbox.Unlock()
	if len(inbox.waiting) == 0 {
		return logic.DeepLinkIntent{}, false
	}
	return inbox.waiting[0], true
}

func drop() {
	inbox.Lock()
	defer inbox.Unlock()
	if len(inbox.waiting) > 0 {
		inbox.waiting = slices.Delete(inbox.waiting, 0, 1)
	}
}

// review is one link as the dialog shows it. A request still running lands in
// its own review, never in the next one.
type review struct {
	intent             logic.DeepLinkIntent
	agents             *ui.Signal[[]string]
	consent, toProject *ui.Signal[bool]
	project            *ui.Signal[string]
	results            *ui.Signal[[]logic.InstallResult]
	via                api.ZIPNote // the web's ZIP stood in for git
}

type dialog struct {
	e       *page.Env
	open    *ui.Signal[bool]
	current *ui.Signal[*review]
	gone    bool
}

// Mount shows the queued links one at a time for as long as what is being made
// shows. The agents must be known by then.
func Mount(e *page.Env) {
	d := &dialog{e: e, open: ui.NewSignal(false), current: ui.NewSignal[*review](nil)}
	inbox.Lock()
	inbox.arrived = func() { e.Post(d.next) }
	inbox.Unlock()
	ui.OnCleanup(func() {
		d.gone = true
		inbox.Lock()
		inbox.arrived = nil
		inbox.Unlock()
	})
	ui.Watch(d.open.Get, func(open, was bool) {
		if was && !open {
			drop()
			e.Post(d.next)
		}
	})
	d.modal()
	e.Post(d.next)
}

// next opens the oldest link unless one is open.
func (d *dialog) next() {
	if d.gone || d.open.Peek() {
		return
	}
	intent, ok := head()
	if !ok {
		return
	}
	d.current.Set(&review{
		intent: intent, agents: ui.NewSignalFunc([]string(nil), slices.Equal[[]string]),
		consent: ui.NewSignal(false), toProject: ui.NewSignal(false), project: ui.NewSignal(""),
		results: ui.NewSignalFunc([]logic.InstallResult(nil), slices.Equal[[]logic.InstallResult]),
	})
	d.open.Set(true)
}

func isMcp(x *review) bool { return x.intent.Kind == "mcp-config-install" }

// executable is an import that stores a command agents may run.
func executable(x *review) bool { return isMcp(x) && x.intent.TransportDto().Type == "stdio" }

func scopeOf(x *review) string {
	if x.toProject.Get() {
		return "project"
	}
	return "global"
}

// targets are the usable agents the import can go to.
func (d *dialog) targets(x *review) []api.AgentInfo {
	return slices.DeleteFunc(d.e.Agents().UsableInfo(), func(a api.AgentInfo) bool {
		if isMcp(x) {
			return !logic.SupportsMcp(a)
		}
		return !logic.SupportsSkillMutation(a, scopeOf(x))
	})
}

// chosen is what was picked among the agents on screen: a pick the scope hides
// is not installed to.
func (d *dialog) chosen(x *review) []string {
	shown := d.targets(x)
	var out []string
	for _, id := range x.agents.Get() {
		if slices.ContainsFunc(shown, func(a api.AgentInfo) bool { return a.ID == id }) {
			out = append(out, id)
		}
	}
	return out
}

func (d *dialog) projectPath(x *review) (string, bool) {
	for _, p := range d.e.Projects() {
		if p.ID == x.project.Get() {
			return p.Path, true
		}
	}
	return "", false
}

// ready reports that Install may be pressed.
func (d *dialog) ready(x *review) bool {
	if x == nil || len(x.results.Get()) > 0 || len(d.chosen(x)) == 0 {
		return false
	}
	if executable(x) && !x.consent.Get() {
		return false
	}
	_, found := d.projectPath(x)
	return found || !x.toProject.Get()
}

func (d *dialog) install() {
	e, x := d.e, d.current.Peek()
	if !d.ready(x) {
		return
	}
	chosen, scope := d.chosen(x), scopeOf(x)
	root := ""
	if x.toProject.Peek() {
		root, _ = d.projectPath(x)
	}
	pending := logic.PendingInstalls(chosen, e.Agents().Info)
	x.results.Set(pending)
	failed := e.T.T("skillInstallFailed")
	client, intent := e.API, x.intent

	// finish shows the outcomes and reads again what may have changed: a
	// request that failed may still have written.
	finish := func(settled []logic.InstallResult) {
		e.Post(func() {
			if intent.Kind == "mcp-config-install" {
				e.Queries.McpsWritten()
			} else {
				e.Queries.EverySkillStale()
			}
			x.results.Set(settled)
			if !d.gone && d.open.Peek() && d.current.Peek() == x {
				return
			}
			// Nobody is looking at the results, so failures are told.
			for _, r := range settled {
				if r.Status == "error" {
					e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: r.DisplayName + ": " + r.Error})
				}
			}
		})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if intent.Kind != "mcp-config-install" {
			all := false
			body := api.InstallSkillRequest{Source: intent.Source, Agents: chosen, Skills: []string{intent.Name}, Scope: scope, InstallAll: &all}
			if root != "" {
				body.ProjectPath = &root
			}
			var send func(context.Context)
			send = func(ctx context.Context) {
				response, err := client.InstallSkill(x.via.Context(ctx), body)
				e.Post(func() {
					e.WordRefusals(response.Agents)
					if !body.AcceptFindings {
						e.AskRows(response.Agents, func(_ []string, judged map[string]string) {
							body.AcceptFindings, body.Judged = true, judged
							x.results.Set(pending)
							go send(context.Background())
						})
					}
					go finish(logic.SettleInstalls(pending, response, err, failed))
				})
			}
			send(ctx)
			return
		}
		// One request per agent, so each says how it went.
		settled := slices.Clone(pending)
		var wait sync.WaitGroup
		for i := range settled {
			wait.Go(func() {
				settled[i].Status = "success"
				if _, err := client.CreateLinkedMcp(ctx, settled[i].AgentID, scope, intent.Request(), root); err != nil {
					settled[i].Status, settled[i].Error = "error", err.Error()
				}
			})
		}
		wait.Wait()
		finish(settled)
	}()
}

func (d *dialog) modal() {
	t := d.e.T
	installed := func() bool {
		x := d.current.Get()
		return x != nil && len(x.results.Get()) > 0
	}
	options := kit.ModalOptions{Title: t.T("reviewImport"), Close: t.T("menu.close")}
	// HeroUI's modal stays 40px from the window's edges, 90% of the smallest one.
	kit.ScrollModal(d.open, options, 90, kit.Space2, kit.Space4, func(*ui.Element) {
		kit.DynamicOn(d.current.Get, func(x *review) {
			if x == nil {
				return
			}
			ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				if isMcp(x) {
					reviewMcp(t, x)
				} else {
					reviewSkill(t, x)
				}
				kit.DynamicOn(installed, func(done bool) {
					if done {
						d.outcomes(x)
						return
					}
					d.picker(x)
				})
			})
		})
	}, func() {
		kit.DynamicOn(installed, func(done bool) {
			if done {
				kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("done"), func() { d.open.Set(false) })
				return
			}
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { d.open.Set(false) })
			kit.Button(kit.Primary, kit.ButtonMd, "", t.T("install"), d.install).
				Disabled(func() bool { return !d.ready(d.current.Get()) })
		})
	})
}

func reviewSkill(t i18n.Table, x *review) {
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(
			s.Gap(kit.Space2), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary), s.Padding(10, kit.Space3), s.Align(s.Stretch),
		).Children(func() {
			name := x.intent.Title
			if name == "" {
				name = x.intent.Name
			}
			title := kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
			// The link's title may call the skill it installs something else.
			if name != x.intent.Name {
				title.Tooltip(x.intent.Name)
			}
			ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Center)).Children(func() {
				icon := "GlobeAlt"
				if strings.HasPrefix(x.intent.Source, "github/") {
					icon = "GitHub"
				}
				kit.Icon(icon, kit.Space3_5, kit.Muted)
				kit.Line(x.intent.Source, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).
					Tooltip(x.intent.Source)
			})
		})
		if x.intent.Description != "" {
			kit.Text(x.intent.Description, kit.TextSm, kit.LineSm, kit.Muted)
		}
		if x.intent.Author != "" {
			kit.Text(t.T("author")+": "+x.intent.Author, kit.TextXS, kit.LineXS, kit.Muted)
		}
	})
}

// pretty is JSON.stringify(v, null, 2).
func pretty(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err.Error()
	}
	return strings.TrimSuffix(b.String(), "\n")
}

type field struct{ label, value string }

// reviewed lists everything of the transport that would be stored.
func reviewed(t i18n.Table, x *review) (kind string, fields []field) {
	tr := x.intent.TransportDto()
	entries := func(m *map[string]string, none string) string {
		if m == nil || len(*m) == 0 {
			return none
		}
		return pretty(*m)
	}
	if tr.Type == "stdio" {
		args := "[]"
		if len(tr.Args) > 0 {
			args = pretty(tr.Args)
		}
		fields = []field{{t.T("command"), tr.Command}, {t.T("args"), args}, {t.T("env"), entries(tr.Env, t.T("noEnvVars"))}}
	} else {
		fields = []field{{t.T("url"), tr.URL}, {t.T("headers"), entries(tr.Headers, t.T("noHeaders"))}}
	}
	if x.intent.Timeout != nil {
		fields = append(fields, field{t.T("timeout"), t.T("timeoutSeconds", "seconds", strconv.FormatFloat(*x.intent.Timeout, 'f', -1, 64))})
	}
	if tr.Type == "streamable_http" {
		return "Streamable HTTP", fields
	}
	return strings.ToUpper(tr.Type), fields
}

func reviewMcp(t i18n.Table, x *review) {
	tr := x.intent.TransportDto()
	kind, fields := reviewed(t, x)
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		if executable(x) {
			kit.Notice(kit.NoticeOptions{
				Status: kit.StatusWarning, Title: t.T("executableMcpWarningTitle"), Description: t.T("executableMcpWarningDescription"),
			})
		}
		kit.Card().Style(s.TextColor(kit.Foreground)).Children(func() {
			ui.Column().Style(s.Align(s.Stretch)).Children(func() {
				kit.Text(t.T("mcp"), kit.TextSm, kit.LineSm, kit.Muted)
				kit.Text(x.intent.Name, kit.TextBase, kit.LineBase, kit.Muted).Style(s.FontWeight(s.Semibold)).Selectable()
			})
			ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
				ui.Row().Style(s.Gap(kit.Space3), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
					kit.Text(t.T("type"), kit.TextSm, kit.LineSm, kit.Muted)
					kit.Text(kind, kit.TextSm, kit.LineSm, kit.Muted)
				})
				ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
					kit.Text(t.T("details"), kit.TextSm, kit.LineSm, kit.Muted)
					ui.Box().Style(s.Padding(kit.Space2, kit.Space3), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary), s.Align(s.Stretch)).Children(func() {
						kit.Text(logic.TransportSummary(tr), kit.TextSm, kit.LineSm, kit.Foreground).Selectable()
					})
				})
				ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
					for _, f := range fields {
						ui.Column().Style(s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
							kit.Text(f.label, kit.TextSm, kit.LineSm, kit.Muted)
							ui.Column().Role(ui.RoleGroup).Label(f.label).Value(f.value).Style(
								s.MaxHeight(112), s.Overflow(s.Scroll), s.Padding(kit.Space2, kit.Space3), s.Radius(kit.Radius),
								s.Background(kit.SurfaceSecondary), s.Align(s.Stretch),
							).Children(func() {
								kit.Text(f.value, kit.TextXS, kit.LineXS, kit.Foreground).Style(s.Font("monospace")).Selectable()
							})
						})
					}
				})
			})
		})
		if executable(x) {
			ui.Show(func() bool { return len(x.results.Get()) == 0 }, func() { consent(t, x.consent) })
		}
	})
}

// consent is the browser's own check box in the React app's warning frame.
func consent(t i18n.Table, checked *ui.Signal[bool]) {
	text := t.T("confirmExecutableMcp")
	b := ui.CheckboxBase(checked)
	b.Style(
		s.Gap(kit.Space3), s.Padding(kit.Space3), s.Align(s.Center), s.Justify(s.Start), s.AlignSelf(s.Stretch), s.Radius(kit.Radius),
		s.Background(kit.Warning.Alpha(.1)), s.BorderWidth(1), s.BorderColor(kit.Warning.Alpha(.4)), s.Cursor(s.CursorPointer),
		s.NoShrink(true),
	).Label(text)
	b.Children(func() {
		box := ui.Box().Style(
			s.Width(13), s.Height(13), s.Radius(3), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			s.BorderWidth(1), s.BorderColor(kit.Muted), s.Background(kit.Surface),
			s.When(checked.Get, s.Background(kit.Accent), s.BorderColor(kit.Accent)),
		)
		box.Children(func() {
			ui.Show(checked.Get, func() { kit.Icon("Check", 9, kit.AccentForeground) })
		})
		kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
	})
}

func (d *dialog) picker(x *review) {
	e, t := d.e, d.e.T
	ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
		key := "selectAgentsForSkill"
		if isMcp(x) {
			key = "selectAgentsForMcp"
		}
		kit.Text(t.T(key), kit.TextSm, kit.LineSm, kit.Muted) //keys: selectAgentsForMcp selectAgentsForSkill
		ui.Dynamic(func() {
			page.AgentSelector(t, d.targets(x), x.agents, page.AgentSelectorOptions{
				Label: t.T("targetAgent"), Empty: t.T("noTargetAgents"), MarkSelected: true, Secondary: true,
			})
		})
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
				ui.Dynamic(func() {
					page.ProjectSelector(t, e.Projects(), x.project).Label(t.T("selectProject"))
				})
			})
		})
	})
}

func (d *dialog) outcomes(x *review) {
	t := d.e.T
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		ui.Dynamic(func() {
			for _, r := range x.results.Get() {
				var status string
				switch r.Status {
				case "pending":
					status = t.T("installing")
				case "success":
					status = page.ViaZIP(t, t.T("installSuccess"), &x.via)
				}
				result(r.DisplayName, r.Status, status, r.Error)
			}
		})
	})
}

// result is components/result-status-item.tsx inside a dialog, where the name
// inherits the muted text.
func result(name, status, statusText, reason string) {
	ui.Row().Role(ui.RoleGroup).Label(name).Value(status).Style(
		s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Start), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.NoShrink(true),
	).Children(func() {
		icon := func(name string, color s.Color) ui.Element {
			return kit.Icon(name, 16, color).Style(s.AlignSelf(s.Start), s.MarginTop(kit.Space0_5))
		}
		switch status {
		case "pending":
			kit.Spin(icon("ArrowPath", kit.Muted), time.Second)
		case "success":
			icon("CheckCircle", kit.Success)
		case "error":
			icon("XCircle", kit.Danger)
		}
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
			kit.Text(name, kit.TextSm, kit.LineSm, kit.Muted).Style(s.FontWeight(s.Medium))
			if reason != "" {
				kit.Text(reason, kit.TextXS, kit.LineXS, kit.Muted).Role(ui.RoleAlert).Label(reason)
				return
			}
			kit.Text(statusText, kit.TextXS, kit.LineXS, kit.Muted)
		})
	})
}
