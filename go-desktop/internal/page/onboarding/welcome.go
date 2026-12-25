package onboarding

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// OpenVideo opens a clip of the welcome. Tests and screenshots replace it, as
// the clips are on a CDN.
var OpenVideo = video.OpenURL

// WindowHidden tells that nothing of the window shows; tests replace it.
var WindowHidden = (*ui.Context).WindowHidden

const clips = "https://cdn.jsdelivr.net/gh/AkaraChen/aghub-docs@main/public/"

var wizard = [...]struct{ icon, title, description, clip string }{
	{"Server", "onboardingStepMcpTitle", "onboardingStepMcpDescription", clips + "mcp.mp4"},
	{"BookOpen", "onboardingStepSkillsTitle", "onboardingStepSkillsDescription", clips + "skills.mp4"},
	{"Folder", "onboardingStepProjectsTitle", "onboardingStepProjectsDescription", clips + "project.mp4"},
}

func (c *controller) welcomeDialog() {
	t := c.e.T
	full := ui.NewSignal[*ui.VideoPlayer](nil)
	kit.Modal(c.welcome, kit.ModalOptions{Title: t.T("onboardingWizardTitle"), Width: 896, Close: t.T("menu.close")}, func() {
		ui.Column().Style(s.Padding(0, 21, kit.Space2, 21), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			// The subtitle sits 4px under the heading, which is the dialog's.
			kit.Text(t.T("onboardingWizardSubtitle"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.MarginTop(-kit.Space1), s.MarginX(-21))
			ui.Row().Style(s.MarginTop(kit.Space2), s.Gap(kit.Space5), s.Align(s.Stretch)).Children(func() {
				ui.Column().Style(s.Grow(2), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Justify(s.Center), s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
					kit.DynamicOn(c.step.Get, func(current int) {
						for i := range wizard {
							c.stepButton(i, i == current)
						}
					})
				})
				ui.Column().Style(s.Grow(3), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
					// MyGo stops decoding out of sight but keeps the player's
					// memory, so there is none while the window shows nothing.
					hidden := WindowHidden(c.window)
					type shown struct {
						step   int
						hidden bool
					}
					kit.DynamicOn(func() shown { return shown{c.step.Get(), hidden.Get()} }, func(now shown) {
						if !now.hidden {
							c.illustration(wizard[now.step].clip, full)
						}
					})
				})
			})
		})
	}, func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			kit.Button(kit.Outline, kit.ButtonMd, "", t.T("onboardingBack"), func() { c.step.Set(max(0, c.step.Peek()-1)) }).
				Disabled(func() bool { return c.step.Get() == 0 })
		})
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
			kit.DynamicOn(func() bool { return c.step.Get() == len(wizard)-1 }, func(last bool) {
				if last {
					kit.Button(kit.Primary, kit.ButtonMd, "", t.T("onboardingGetStarted"), func() {
						c.welcome.Set(false)
						// After the dialog is gone, which saves that it was seen.
						c.window.After(0, c.productTour)
					})
					return
				}
				kit.Button(kit.Primary, kit.ButtonMd, "", t.T("onboardingNext"), func() { c.step.Set(c.step.Peek() + 1) })
			})
		})
	})
	c.fullscreen(full)
}

func (c *controller) stepButton(i int, chosen bool) {
	t, st := c.e.T, wizard[i]
	title := t.T(st.title) //keys: onboardingStepMcpTitle onboardingStepSkillsTitle onboardingStepProjectsTitle
	b := ui.ButtonBase().Label(title).Style(
		s.Gap(kit.Space3), s.Padding(kit.Space3), s.Radius(12), s.Align(s.Start), s.Justify(s.Start), s.Cursor(s.CursorPointer),
	)
	text, mark, tile := kit.Muted.Alpha(.4), kit.Muted.Alpha(.3), kit.Surface.Alpha(.4)
	if chosen {
		text, mark, tile = kit.Foreground, kit.Background, kit.Foreground
		b.Style(s.Background(kit.SurfaceSecondary))
	} else {
		b.Style(s.Hover(s.Background(kit.SurfaceSecondary.Alpha(.3))))
	}
	b.OnClick(func() { c.step.Set(i) })
	b.Children(func() {
		ui.Box().Style(
			s.Width(36), s.Height(36), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(tile),
		).Children(func() { kit.Icon(st.icon, 20, mark) })
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
			kit.Text(title, kit.TextSm, kit.LineSm, text).Style(s.FontWeight(s.Semibold))
			if chosen {
				kit.Text(t.T(st.description), kit.TextXS, 20, kit.Muted) //keys: onboardingStepMcpDescription onboardingStepSkillsDescription onboardingStepProjectsDescription
			}
		})
	})
}

// illustration plays the step's clip, and says so when it cannot.
func (c *controller) illustration(clip string, full *ui.Signal[*ui.VideoPlayer]) {
	t := c.e.T
	player, err := OpenVideo(clip)
	if err == nil {
		player.SetLoop(true).SetMuted(true)
		ui.OnCleanup(func() {
			full.Set(nil)
			player.Close()
		})
	}
	box := ui.Column().Role(ui.RoleGroup).Style(
		s.MinHeight(320), s.Grow(1), s.Align(s.Stretch), s.Justify(s.Center), s.Radius(16), s.BorderWidth(1), s.BorderColor(kit.Border),
		s.Background(kit.SurfaceSecondary.Alpha(.6)), s.Overflow(s.Clip),
	).Group()
	box.Children(func() {
		failed := func() bool { return err != nil || player.Err() != nil }
		ui.Show(failed, func() {
			ui.Column().Style(s.Align(s.Center), s.Gap(kit.Space2), s.PaddingX(kit.Space6)).Children(func() {
				kit.Icon("VideoCameraSlash", 32, kit.Muted)
				kit.Text(t.T("onboardingVideoFailed"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.TextAlign(s.Center))
			})
		}, func() {
			ui.Video(player).Fit(ui.Cover).Style(s.Position(s.Absolute), s.Insets(0))
			ui.Show(func() bool { return !player.Ready() }, func() {
				ui.Row().Style(s.Justify(s.Center)).Children(func() { kit.Spinner(32) })
			})
			b := ui.ButtonBase().Label(t.T("onboardingVideoFullscreen")).Style(
				s.Position(s.Absolute), s.Right(kit.Space2), s.Top(kit.Space2), s.Width(32), s.Height(32), s.Radius(8),
				s.Align(s.Center), s.Justify(s.Center), s.Background(kit.Foreground.Alpha(.7)), s.Cursor(s.CursorPointer),
				s.Opacity(0), s.GroupHover(s.Opacity(1)), s.FocusVisible(s.Opacity(1)),
			)
			b.OnClick(func() { full.Set(player) })
			b.Children(func() { kit.Icon("ArrowsPointingOut", 16, kit.Background) })
		})
	})
}

// fullscreen fills the window with the clip; a press or Escape leaves.
func (c *controller) fullscreen(full *ui.Signal[*ui.VideoPlayer]) {
	label := c.e.T.T("onboardingVideoFullscreen")
	kit.DynamicOn(full.Get, func(player *ui.VideoPlayer) {
		if player == nil {
			return
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(now, was bool) {
			if was && !now {
				c.window.After(0, func() { full.Set(nil) })
			}
		})
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(s.Background(s.RGB(0, 0, 0)))
			panel.Label(label).Style(s.Width(s.Fill), s.Height(s.Fill), s.MaxHeight(s.Percent(100)), s.Padding(0))
			panel.OnClick(func() { open.Set(false) })
			panel.Children(func() {
				ui.Video(player).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		})
	})
}
