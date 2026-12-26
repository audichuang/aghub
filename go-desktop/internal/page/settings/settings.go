// Package settings is the settings page (pages/settings/index.tsx), whose tab
// is ?tab= (appearance when absent; agents, integrations, logs, application).
package settings

import (
	"context"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

var tabIDs = []string{"appearance", "agents", "integrations", "logs", "application"}

// Default is what View asks; cmd/uishots swaps it so that a screenshot reads
// nothing of the real desktop.
var Default Host = desktop{}

// View is the page on the desktop the app runs on.
func View(e *page.Env, r *ui.Route) { With(Default)(e, r) }

// With is View asking h for what only the desktop can do.
func With(h Host) func(*page.Env, *ui.Route) {
	return func(e *page.Env, r *ui.Route) { (&view{e, h}).page(r) }
}

type view struct {
	e *page.Env
	h Host
}

func (v *view) page(r *ui.Route) {
	// Read so that a change of the language makes the whole window anew.
	ui.Current().Locale()

	at := func() int { return max(0, slices.Index(tabIDs, r.Query("tab"))) }
	tab := ui.NewSignal(ui.Untrack(at))
	ui.Watch(at, func(i, _ int) { tab.Set(i) })
	ui.Watch(tab.Get, func(i, _ int) {
		if i != ui.Untrack(at) {
			v.e.Router.Replace("/settings?tab=" + tabIDs[i])
		}
	})

	t := v.e.T
	ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Padding(kit.Space6), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.MarginBottom(kit.Space2)).Children(func() {
				kit.Line(t.T("settings"), 20, 28, kit.Foreground).
					Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
				kit.Tabs(tab, t.T("settings"), t.T("appearance"), t.T("agentManagement"), t.T("integrations"), t.T("logs"), t.T("application"))
			})
			ui.Column().Style(s.Padding(kit.Space4, kit.Space2, kit.Space2), s.Align(s.Stretch), s.Gap(kit.Space4)).Children(func() {
				kit.DynamicOn(tab.Get, func(i int) {
					switch tabIDs[i] {
					case "agents":
						v.agents()
					case "integrations":
						v.integrations()
					case "logs":
						v.logs()
					case "application":
						v.application()
					default:
						v.appearance()
					}
				})
			})
		})
	})
}

// run calls fn off the UI thread and gives its error to done back on it.
func (v *view) run(fn func(context.Context) error, done func(error)) {
	go func() {
		err := fn(context.Background())
		v.e.Post(func() { done(err) })
	}()
}

func (v *view) toast(status kit.Status, title, description string) {
	v.e.Toast(kit.ToastOptions{Status: status, Title: title, Description: description})
}

func (v *view) success(title string) { v.toast(kit.StatusSuccess, title, "") }
func (v *view) failure(title string) { v.toast(kit.StatusDanger, title, "") }

// card is a Card whose parts are 20 apart: React's card gap under its space-y-4.
func card() ui.Element { return kit.Card().Style(s.Gap(kit.Space5)) }

// texts is a setting's name over what it does.
func texts(title string, lines ...string) ui.Element {
	column := ui.Column().Style(s.Gap(kit.Space0_5), s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
	column.Children(func() {
		ui.Column().Children(func() {
			// 24, not text-sm's 20: React's inline span sits in a line of the body text.
			kit.Text(title, kit.TextSm, 24, kit.Foreground).Style(s.FontWeight(s.Medium))
			if len(lines) > 0 {
				kit.Text(lines[0], kit.TextXS, kit.LineXS, kit.Muted)
			}
		})
		for _, line := range lines[min(1, len(lines)):] {
			if line != "" {
				kit.Text(line, kit.TextXS, kit.LineXS, kit.Muted)
			}
		}
	})
	return column
}

// setting is a row of a card: its texts and its control.
func setting(title, description string, control func()) {
	ui.Row().Style(s.Align(s.Center), s.Gap(kit.Space4)).Children(func() {
		texts(title, description)
		if control != nil {
			control()
		}
	})
}

// spinner fills a room of height while something loads.
func spinner(height float32) {
	ui.Row().Style(s.Height(height), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() { kit.Spinner(32) })
}

// failed is a banner saying what went wrong, with a way to try again at its
// far end.
func (v *view) failed(message string, retry func()) { v.banner(message, false, retry) }

// banner is failed; centered keeps the retry beside the words, in the middle.
func (v *view) banner(message string, centered bool, retry func()) {
	gap := float32(kit.Space4)
	if centered {
		gap = kit.Space3
	}
	ui.Row().Role(ui.RoleAlert).Label(message).Style(
		s.Gap(gap), s.Align(s.Center), s.Justify(s.Center), s.Padding(kit.Space3), s.Radius(kit.RadiusSm),
		s.BorderWidth(1), s.BorderColor(kit.Danger.Alpha(.3)), s.Background(kit.Danger.Alpha(.05)),
	).Children(func() {
		words := ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.MinWidth(s.Px(0)))
		if !centered {
			words.Style(s.Grow(1), s.Basis(s.Px(0)))
		}
		words.Children(func() {
			// HeroUI's EmptyMedia keeps its bottom margin, which lifts the icon.
			kit.Icon("ExclamationCircleOutline", 20, kit.Danger).Style(s.MarginBottom(kit.Space2))
			kit.Text(message, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.MinWidth(s.Px(0)))
		})
		kit.Button(kit.Secondary, kit.ButtonSm, "", v.e.T.T("retry"), retry)
	})
}
