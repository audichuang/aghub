package connections

// components/connection-gate.tsx and the screens of providers/connection.tsx.

import (
	"context"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// longWait is when the pending screen says the remote is probably building.
const longWait = 90

// Gate shows ready once the chosen host can be read, and why it cannot until
// then.
func (m *Manager) Gate(ready func()) {
	kit.DynamicOn(func() string {
		m.e.Version()
		return m.key(m.view())
	}, func(key string) {
		_, view, _ := strings.Cut(key, "\x00")
		switch view {
		case "ready":
			ready()
		case "error":
			m.errorScreen()
		case "incompatible":
			m.incompatibleScreen()
		default:
			ui.Untrack(func() bool { m.pendingScreen(); return true })
		}
	})
}

// screen centers one card in the place of the page.
func screen(body func()) ui.Element {
	e := ui.Column().Style(
		s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Center), s.Justify(s.Center), s.PaddingX(kit.Space6),
		s.Overflow(s.Scroll),
	)
	e.Children(body)
	return e
}

func card(border s.Color) ui.Element {
	return ui.Column().Style(
		s.Width(576), s.MaxWidth(s.Fill), s.Align(s.Stretch), s.NoShrink(true), s.Padding(kit.Space5), s.Radius(kit.Radius),
		s.Background(kit.Surface), s.BorderWidth(1), s.BorderColor(border), s.Shadow(kit.ShadowSm),
	)
}

func footer(body func()) {
	ui.Row().Style(
		s.MarginTop(kit.Space5), s.PaddingTop(kit.Space4), s.Gap(kit.Space2), s.Justify(s.End), s.Align(s.Center),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Border),
	).Children(body)
}

// pendingScreen is a remote being connected; this machine never shows it.
func (m *Manager) pendingScreen() {
	t, c, since := m.e.T, m.Active(), m.since
	w := ui.Current()
	seconds := func() int { return int(w.Now().Sub(since) / time.Second) }
	elapsed := ui.NewSignal(seconds())
	var cancel func()
	var tick func()
	tick = func() {
		cancel = w.After(time.Second, func() {
			elapsed.Set(seconds())
			tick()
		})
	}
	tick()
	ui.OnCleanup(func() { cancel() })

	title := t.T("connPendingRemoteTitle", "label", m.label(c))
	screen(func() {
		card(kit.Border).Label(title).Children(func() {
			ui.Row().Style(s.Gap(kit.Space4), s.Align(s.Start)).Children(func() {
				ui.Box().Style(
					s.Width(kit.Space10), s.Height(kit.Space10), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary),
					s.Align(s.Center), s.Justify(s.Center), s.MarginTop(kit.Space0_5), s.NoShrink(true),
				).Children(func() { kit.Spinner(16) })
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
					kit.Text(strings.ToUpper(t.T("connPendingEyebrow")), kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium))
					kit.Text(title, kit.TextLg, kit.LineLg, kit.Foreground).Style(s.FontWeight(s.Semibold), s.MarginTop(kit.Space1))
					kit.Text(t.T("connPendingRemoteDescription"), kit.TextSm, 24, kit.Muted).Style(s.MarginTop(kit.Space2))
				})
			})
			ui.Row().Style(
				s.MarginTop(kit.Space5), s.PaddingTop(kit.Space4), s.Gap(kit.Space3),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Border),
			).Children(func() {
				column := func(label string, value func()) {
					ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space1), s.Align(s.Stretch)).Children(func() {
						kit.Text(label, kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium))
						value()
					})
				}
				mono := func(text string) {
					kit.Line(text, kit.TextXS, kit.LineXS, kit.Foreground).Style(s.Font("monospace"))
				}
				column(t.T("connPendingTarget"), func() { mono(c.SSHTarget) })
				column(t.T("connPendingElapsed"), func() {
					kit.DynamicOn(elapsed.Get, func(n int) { mono(t.T("connPendingElapsedValue", "seconds", strconv.Itoa(n))) })
				})
			})
			ui.Column().Style(s.MarginTop(kit.Space5), s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
				for i, step := range [][2]string{
					{t.T("connPendingStepSsh"), t.T("connPendingStepSshDetail")},
					{t.T("connPendingStepApi"), t.T("connPendingStepApiDetail")},
					{t.T("connPendingStepInstall"), t.T("connPendingStepInstallDetail")},
					{t.T("connPendingStepData"), t.T("connPendingStepRemoteDataDetail")},
				} {
					ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Start)).Children(func() {
						ui.Box().Style(
							s.Width(20), s.Height(20), s.Radius(10), s.BorderWidth(1), s.BorderColor(kit.Border), s.MarginTop(kit.Space1),
							s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						).Children(func() {
							kit.Text(strconv.Itoa(i+1), 10, 14, kit.Muted).Style(s.FontWeight(s.Medium))
						})
						ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
							kit.Text(step[0], kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
							kit.Text(step[1], kit.TextXS, 20, kit.Muted).Style(s.MarginTop(kit.Space0_5))
						})
					})
				}
			})
			kit.DynamicOn(func() bool { return elapsed.Get() >= longWait }, func(long bool) {
				if !long {
					return
				}
				ui.Column().Style(
					s.MarginTop(kit.Space5), s.Padding(kit.Space2, kit.Space3), s.Radius(kit.RadiusSm),
					s.Background(kit.Warning.Alpha(.1)), s.BorderWidth(1), s.BorderColor(kit.Warning.Alpha(.3)),
				).Children(func() {
					kit.DynamicOn(elapsed.Get, func(n int) {
						kit.Text(t.T("connPendingLongWait", "seconds", strconv.Itoa(n)), kit.TextXS, 20, kit.WarningSoftForeground)
					})
				})
			})
			footer(func() {
				kit.Button(kit.Tertiary, kit.ButtonMd, "", t.T("connUseLocal"), func() { m.SetActive(local) })
			})
		})
	}).Style(s.Background(kit.Background))
}

func (m *Manager) errorScreen() {
	t := m.e.T
	screen(func() {
		ui.Dynamic(func() {
			m.e.Version()
			if m.err == nil {
				return
			}
			title := t.T("connErrorTitle", "label", m.label(m.Active()))
			card(kit.Danger.Alpha(.3)).Role(ui.RoleAlert).Label(title).Children(func() {
				kit.Text(strings.ToUpper(t.T("connStatusError")), kit.TextXS, kit.LineXS, kit.Danger).Style(s.FontWeight(s.Medium))
				kit.Text(title, kit.TextLg, kit.LineLg, kit.Foreground).Style(s.FontWeight(s.Semibold), s.MarginTop(kit.Space1))
				kit.Text(m.hinted(m.message(m.err)), kit.TextSm, 24, kit.Muted).Style(s.MarginTop(kit.Space2)).Selectable()
				footer(func() {
					kit.Button(kit.Tertiary, kit.ButtonMd, "", t.T("connUseLocal"), func() { m.SetActive(local) })
					retrying := func() bool { m.e.Version(); return m.pending }
					kit.PendingButton(kit.Primary, kit.ButtonMd, "", t.T("connRetry"), retrying, m.Retry)
				})
			})
		})
	}).Style(s.Background(kit.Background))
}

// askVersions reads once what the incompatible screen compares and offers.
func (m *Manager) askVersions() {
	if m.versionAsked {
		return
	}
	m.versionAsked = true
	seq := m.seq
	go func() {
		version, err := m.backend.LocalAPIVersion(context.Background())
		if err != nil {
			version = "?"
		}
		available, err := m.backend.InstallSourceAvailable(context.Background())
		m.e.Post(func() {
			if seq == m.seq {
				m.version, m.noSource = version, err == nil && !available
			}
		})
	}()
}

// The React app has these only in English, outside the locale files.
const (
	incompatibleTitle   = "Remote aghub-api is incompatible"
	incompatibleUnknown = "unknown"
	noSourceText        = "Auto-deploy isn't available in this build — install aghub-api on the VM manually."
	crossPlatformText   = "The remote platform differs from this desktop, so its bundled binary cannot run there. Install aghub-api on the VM manually."
	redeployText        = "Force redeploy"
	redeployTitle       = "Force redeploy?"
	redeployBody        = "This overwrites the remote aghub-api (including your own fork) with the desktop's bundled build, then restarts and reconnects. Continue?"
	redeployCancel      = "Cancel"
	redeployConfirm     = "Redeploy"
	redeployRunning     = "Redeploying…"
)

func (m *Manager) incompatibleScreen() {
	ui.Untrack(func() bool { m.askVersions(); return true })
	screen(func() {
		ui.Column().Style(s.Gap(kit.Space4), s.Align(s.Center), s.MaxWidth(448)).Children(func() {
			ui.Dynamic(func() {
				m.e.Version()
				p := payload(m.err)
				if p == nil {
					return
				}
				remote := incompatibleUnknown
				if p.RemoteVersion != nil {
					remote = *p.RemoteVersion
				}
				bundled := m.version
				if bundled == "" {
					bundled = "…"
				}
				kit.Text(incompatibleTitle, kit.TextLg, kit.LineLg, kit.Foreground).
					Style(s.FontWeight(s.Semibold), s.TextAlign(s.Center))
				ui.RichText(func() {
					ui.Text(m.label(m.Active()) + " is running aghub-api ")
					ui.Text(remote).Style(s.Font("monospace"))
					ui.Text(", but this desktop bundles ")
					ui.Text(bundled).Style(s.Font("monospace"))
					ui.Text(".")
				}).Style(
					s.FontSize(kit.TextSm), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Muted), s.TextAlign(s.Center),
					s.MarginTop(-kit.Space2),
				)
			})
			ui.Dynamic(func() {
				m.e.Version()
				switch refused := payload(m.redeployErr); {
				case refused != nil && refused.Kind == "crossPlatformRedeploy":
					hint := crossPlatformText
					if refused.Hint != nil {
						hint = *refused.Hint
					}
					kit.Text(hint, kit.TextXS, kit.LineXS, kit.Danger).Style(s.TextAlign(s.Center))
				case m.noSource:
					kit.Notice(kit.NoticeOptions{Status: kit.StatusWarning, Description: noSourceText}).Label(noSourceText).
						Style(s.TextAlign(s.Center))
				default:
					busy := func() bool { m.e.Version(); return m.redeploying }
					kit.Button(kit.Primary, kit.ButtonMd, "", redeployText, func() { m.confirm.Set(true) }).Disabled(busy)
				}
			})
			// The React screen has no way back but the switcher either.
		})
	})
}

func (m *Manager) confirmRedeploy() {
	pending := func() bool { m.e.Version(); return m.redeploying }
	label := func() string {
		if pending() {
			return redeployRunning
		}
		return redeployConfirm
	}
	kit.IconAlertDialog(m.confirm, "", label, kit.AlertOptions{
		Title: redeployTitle, Body: redeployBody, Width: 420, Cancel: redeployCancel, Close: m.e.T.T("menu.close"),
		Pending: pending, OnConfirm: m.redeploy,
	})
}

// redeploy overwrites the remote's aghub-api with the bundled one.
func (m *Manager) redeploy() {
	c, seq := m.Active(), m.seq
	m.redeploying, m.redeployErr = true, nil
	m.e.Changed()
	go func() {
		res, err := m.backend.ForceRedeploy(context.Background(), c)
		m.e.Post(func() {
			if seq != m.seq {
				return
			}
			m.redeploying = false
			m.confirm.Set(false)
			if err == nil {
				m.connected(res)
				return
			}
			m.redeployErr = err
			// A refusal stays on the screen; anything else passes.
			if p := payload(err); p == nil || p.Kind != "crossPlatformRedeploy" {
				m.toast(kit.StatusDanger, m.message(err))
			}
		})
	}()
}
