package settings

import (
	"cmp"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

var team = []struct{ name, role, avatar, url string }{
	{"AkaraChen", "headDev", "https://avatars.githubusercontent.com/u/85140972?v=4", "https://github.com/AkaraChen"},
	{"Flacier", "developer", "https://avatars.githubusercontent.com/u/48170241?v=4", "https://github.com/Fldicoahkiin"},
	{"danielchim", "designer", "https://avatars.githubusercontent.com/u/12156547?v=4", "https://github.com/danielchim"},
}

func (v *view) application() {
	t := v.e.T
	// The update check, the scheduled skill check and the onboarding have no
	// implementation here yet.
	missing := t.T("notAvailable")
	later := func(label string) {
		kit.Button(kit.Secondary, kit.ButtonSm, "", label, func() {}).Disabled(true).Tooltip(missing)
	}
	card().Children(func() {
		setting(t.T("appName"), cmp.Or(v.h.Name(), "aghub"), nil)
		setting(t.T("version"), cmp.Or(v.h.Version(), missing), nil)
		setting(t.T("updates"), missing, func() { later(t.T("checkForUpdates")) })
		v.autostart()
		ui.Row().Style(s.Gap(kit.Space4), s.Align(s.Start)).Children(func() {
			texts(t.T("skillCheckScheduleHeading"), t.T("skillCheckScheduleDescription"), missing)
			kit.Switch(ui.NewSignal(false), "").Label(t.T("skillCheckScheduleHeading")).Disabled(true)
		})
		setting(t.T("onboarding"), t.T("onboardingDescription")+"\n"+missing, func() {
			ui.Row().Style(s.Gap(kit.Space2)).Children(func() {
				later(t.T("showWelcome"))
				later(t.T("replayAppTour"))
				later(t.T("replayProjectTour"))
			})
		})
	})
	card().Children(func() {
		kit.Text(t.T("team"), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
		ui.Box().Style(s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(kit.Space4)).Children(func() {
			for _, member := range team {
				button := ui.ButtonBase().Label(member.name).Style(
					s.Direction(s.Vertical), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Radius(kit.RadiusSm),
					s.TextColor(kit.Foreground),
				)
				button.OnClick(func() {
					if err := v.h.OpenURL(member.url); err != nil {
						v.failure(err.Error())
					}
				})
				button.Children(func() {
					first := member.name[:1]
					kit.AvatarImage(member.name, kit.AvatarLg, v.h.Picture(member.avatar), func() {
						kit.Line(first, kit.TextBase, kit.LineBase, kit.DefaultForeground).Style(s.FontWeight(s.Medium))
					}).AccessHidden(true)
					kit.Line(member.name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.MarginTop(kit.Space2))
					kit.Line(t.T(member.role), kit.TextXS, kit.LineXS, kit.Muted) //keys: headDev developer designer
				})
			}
		})
	})
}

func (v *view) autostart() {
	t := v.e.T
	enabled, supported := v.h.Autostart()
	if !supported {
		return
	}
	setting(t.T("settingsAutostartHeading"), t.T("settingsAutostartDescription"), func() {
		on := ui.NewSignal(enabled)
		toggle := kit.Switch(on, "").Label(t.T("settingsAutostartToggleLabel"))
		toggle.OnChange(func() {
			wanted := on.Peek()
			if err := v.h.SetAutostart(wanted); err != nil {
				on.Set(!wanted)
				v.toast(kit.StatusDanger, t.T("settingsAutostartError"), err.Error())
				return
			}
			if wanted {
				v.success(t.T("settingsAutostartEnabled"))
			} else {
				v.success(t.T("settingsAutostartDisabled"))
			}
		})
	})
}
