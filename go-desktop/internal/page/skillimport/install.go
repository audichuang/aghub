package skillimport

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// InstallTargetSelector asks whether to install into a project, and which. The
// caller keeps both answers; project is an id of e.Projects().
func InstallTargetSelector(e *page.Env, toProject *ui.Signal[bool], project *ui.Signal[string]) {
	ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
		kit.DynamicOn(func() bool { e.Version(); return len(e.Projects()) > 0 }, func(can bool) {
			help := e.T.T("noProjectsHelp")
			if can {
				help = e.T.T("installToProjectDescription")
			}
			kit.CheckboxDescribed(toProject, e.T.T("installToProject"), help, kit.CheckOptions{Secondary: true}).Disabled(!can)
		})
		ui.Show(toProject.Get, func() { page.ProjectSelector(e.T, ui.Untrack(e.Projects), project) })
	})
}

// InstallModalOptions describe an InstallModal.
type InstallModalOptions struct {
	// Heading is "Install Skill" when "".
	Heading string
	// Source, unless "", heads the dialog with a card of the skill; Name may be
	// left out, as for "install all".
	Source, Name string
	// Description, Picker and Extra are the body while picking; each may be nil.
	Description, Picker, Extra func()
	// Results replace the pickers as soon as there are any.
	Results *ui.Signal[[]logic.InstallResult]
	// ToProject and Project, both or neither, add the InstallTargetSelector.
	ToProject *ui.Signal[bool]
	Project   *ui.Signal[string]
	// Installing reports the install running; may be nil.
	Installing func() bool
	// ConfirmLabel is "Install", and "Installing..." while running, when "".
	ConfirmLabel    string
	ConfirmDisabled func() bool // may be nil
	OnConfirm       func()
}

// InstallModal is SharedSkillInstallModal, shown while open is true. Closing it
// does not stop an install: OnConfirm's caller has to tell failures that land
// afterwards.
func InstallModal(e *page.Env, open *ui.Signal[bool], o InstallModalOptions) {
	t := e.T
	heading := o.Heading
	if heading == "" {
		heading = t.T("installSkill")
	}
	installing := func() bool { return o.Installing != nil && o.Installing() }
	done := func() bool { return o.Results != nil && len(o.Results.Get()) > 0 }
	kit.Modal(open, kit.ModalOptions{Title: heading, Width: 512, Close: t.T("menu.close")}, func() {
		ui.Column().Style(s.Padding(kit.Space4, bodyInset(kit.Space4)), s.Align(s.Stretch), s.NoShrink(true), s.TextColor(kit.Foreground)).Children(func() {
			if o.Source != "" {
				// Nothing is between the card and what follows it: its "mb-0"
				// undoes the React body's spacing below it.
				skillInfoCard(o.Name, o.Source)
			}
			ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Stretch)).Children(func() {
				kit.DynamicOn(done, func(results bool) {
					if results {
						resultItems(e, o.Results)
						return
					}
					for _, slot := range []func(){o.Description, o.Picker, o.Extra} {
						if slot != nil {
							slot()
						}
					}
					if o.ToProject != nil {
						InstallTargetSelector(e, o.ToProject, o.Project)
					}
				})
			})
		})
	}, func() {
		kit.DynamicOn(done, func(results bool) {
			if results {
				kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("done"), func() { open.Set(false) })
				return
			}
			kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) }).Disabled(installing)
			kit.DynamicOn(installing, func(running bool) {
				label := o.ConfirmLabel
				switch {
				case label != "":
				case running:
					label = t.T("installing")
				default:
					label = t.T("install")
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", label, o.OnConfirm).Disabled(func() bool {
					return installing() || o.ConfirmDisabled != nil && o.ConfirmDisabled()
				})
			})
		})
	})
}

// skillInfoCard is SkillInfoCard.
func skillInfoCard(name, source string) {
	ui.Column().Style(s.Gap(kit.Space2), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary), s.Padding(10, kit.Space3), s.Align(s.Stretch)).Children(func() {
		if name != "" {
			kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
		}
		ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Center)).Children(func() {
			icon := "GlobeAlt"
			if strings.HasPrefix(source, "github/") {
				icon = "GitHub"
			}
			kit.Icon(icon, 14, kit.Muted)
			kit.Line(redact(source), kit.TextSm, kit.LineSm, kit.Muted).Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
		})
	})
}

func resultItems(e *page.Env, results *ui.Signal[[]logic.InstallResult]) {
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		kit.DynamicOn(func() string {
			var key strings.Builder
			for _, r := range results.Get() {
				key.WriteString(r.AgentID + " " + r.Status + " " + r.Error + "\n")
			}
			return key.String()
		}, func(string) {
			for _, r := range results.Peek() {
				status := ""
				switch r.Status {
				case "pending":
					status = e.T.T("installing")
				case "success":
					status = e.T.T("installSuccess")
				}
				resultItem(r.DisplayName, r.Status, status, said(r.Error))
			}
		})
	})
}

// resultItem is ResultStatusItem. page.ResultStatus draws the name in the
// foreground color and the icon halfway down the row; in a dialog the name
// inherits the muted text.
func resultItem(name, status, statusText, reason string) {
	ui.Row().Style(s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Start), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary)).Children(func() {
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
