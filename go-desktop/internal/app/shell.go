package app

import (
	"errors"
	"net/url"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/connections"
	"github.com/audichuang/aghub/go-desktop/internal/page/deeplink"
	"github.com/audichuang/aghub/go-desktop/internal/page/onboarding"
)

const isDarwin = runtime.GOOS == "darwin"

type screen int

const (
	frameScreen screen = iota
	offlineScreen
	storeScreen
)

// Env is what the window's pages share, for what is mounted beside it.
func (m *Model) Env() *page.Env { return m.env }

// View is the window's content.
func (m *Model) View() {
	c := ui.Current()
	kit.Themes(c)
	m.env.Mount()
	kit.Toasts(m.t.T("menu.close"))
	// The skills page holds its own client, which follows the connection.
	connections.Mount(m.env, func(client *api.Client) { m.api, m.offline = client, nil })

	// The React app takes Cmd+, only, which no keyboard but a Mac's sends.
	mod := ui.Ctrl
	if isDarwin {
		mod = ui.Super
	}
	ui.Shortcut(mod, ui.KeyComma, func() { m.env.Go("/settings") })

	// Whatever the queries hold is copied before the view reads it.
	ui.Watch(m.env.Version, func(int, int) {
		m.watchConnection()
		m.sync()
		m.changed()
	})

	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
		s.TextColor(kit.Foreground), s.FontSize(kit.TextSm),
	).Children(func() {
		shown := func() screen {
			m.version.Get()
			switch {
			case m.storeErr != nil:
				return storeScreen
			// A remote that does not answer keeps the frame, whose switcher is
			// the way back.
			case m.offline != nil && m.env.Connection == logic.LocalConnectionID:
				return offlineScreen
			}
			return frameScreen
		}
		// Outside the gate, as in React: it also shows over a host still being
		// connected.
		ui.Show(func() bool { return shown() == frameScreen }, func() { onboarding.Mount(m.env) })
		ui.DynamicOn(shown, func(which screen) {
			switch which {
			case storeScreen:
				m.storeError()
			case offlineScreen:
				m.connectionError()
			default:
				m.frame()
			}
		})
	})
}

// frame is the overlay title bar over the sidebar and the page.
func (m *Model) frame() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(kit.SurfaceSecondary)).Children(func() {
		ui.Row().DragWindow().Style(
			s.Height(32), s.NoShrink(true), s.Align(s.Center), s.PaddingLeft(kit.Space3),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border),
		).Children(func() {
			// macOS draws its traffic lights here; elsewhere the system's
			// window buttons sit at the right end.
			if !isDarwin {
				kit.Line("aghub", kit.TextXS, kit.LineXS, kit.Foreground.Alpha(.5)).Style(s.FontWeight(s.Medium), s.LetterSpacing(0.3))
			}
		})
		ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
			m.sidebar()
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() { connections.For(m.env).Gate(m.gate) })
		})
	})
}

type gateState int

const (
	gatePending gateState = iota
	gateFailed
	gateReady
)

// gate mounts the pages once the agents are known: going on without them would
// show every skill as not installed.
func (m *Model) gate() {
	state := func() gateState {
		m.version.Get()
		switch a := m.env.Agents(); {
		case a.Loaded:
			return gateReady
		case a.Err != nil:
			return gateFailed
		}
		return gatePending
	}
	ui.DynamicOn(state, func(state gateState) {
		switch state {
		case gateReady:
			m.env.Router.View(m.route).Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch))
			// A link waits for a host whose agents are known, as in React.
			deeplink.Mount(m.env)
		case gateFailed:
			kit.Centered().Style(s.PaddingX(kit.Space6)).Children(func() {
				ui.Dynamic(func() {
					m.version.Get()
					if err := m.env.Agents().Err; err != nil {
						errorCard(m.t.T("connStatusError"), m.t.T("errorBoundaryTitle"), reason(err), func() {
							kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("retry"), m.env.RetryAgents)
						})
					}
				})
			})
		default:
			kit.Centered().Children(func() { kit.Spinner(32) })
		}
	})
}

// reason drops the method and URL net/http puts around why nothing answered.
func reason(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err.Error()
	}
	return err.Error()
}

// fullWindow holds a card where there is no frame to hold it.
func fullWindow(body func()) {
	ui.Column().DragWindow().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.PaddingX(kit.Space6), s.Background(kit.Background),
	).Children(body)
}

// connectionError is what shows while no aghub-api answers.
func (m *Model) connectionError() {
	fullWindow(func() {
		ui.Dynamic(func() {
			m.version.Get()
			if m.offline == nil {
				return
			}
			errorCard(m.t.T("connStatusError"), m.t.T("connErrorTitle", "label", m.t.T("connLocal")), reason(m.offline), func() {
				retrying := func() bool { m.version.Get(); return m.env.Busy() }
				kit.PendingButton(kit.Primary, kit.ButtonMd, "", m.t.T("connRetry"), retrying, m.env.RetryAgents)
			})
		})
	})
}

// storeError is what shows when the preferences cannot be read: going on would
// write defaults over them.
func (m *Model) storeError() {
	fullWindow(func() {
		errorCard(m.t.T("connStatusError"), m.t.T("errorBoundaryTitle"), m.storeErr.Error(), func() {
			kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("retry"), func() {
				m.storeErr = m.env.Store.Migrate()
				m.env.Changed()
			})
		})
	})
}

// errorCard is the React app's connection error card, used for every failure.
func errorCard(kind, title, why string, actions func()) {
	ui.Column().Role(ui.RoleAlert).Style(
		s.Width(576), s.MaxWidth(s.Fill), s.Align(s.Stretch), s.NoShrink(true), s.Padding(kit.Space5), s.Radius(kit.Radius),
		s.Background(kit.Surface), s.BorderWidth(1), s.BorderColor(kit.Danger.Alpha(.3)), s.Shadow(kit.ShadowSm),
	).Children(func() {
		kit.Text(strings.ToUpper(kind), kit.TextXS, kit.LineXS, kit.Danger).Style(s.FontWeight(s.Medium))
		kit.Text(title, kit.TextLg, kit.LineLg, kit.Foreground).Style(s.FontWeight(s.Semibold), s.MarginTop(kit.Space1))
		kit.Text(why, kit.TextSm, 24, kit.Muted).Style(s.MarginTop(kit.Space2)).Selectable()
		ui.Row().Style(
			s.MarginTop(kit.Space5), s.PaddingTop(kit.Space4), s.Gap(kit.Space2), s.Justify(s.End), s.Align(s.Center),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Border),
		).Children(actions)
	})
}
