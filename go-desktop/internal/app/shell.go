package app

import (
	"runtime"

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

// appMod is the key of the app's shortcuts. The React app takes Cmd only,
// which no keyboard but a Mac's sends.
func appMod() ui.Modifiers {
	if isDarwin {
		return ui.Super
	}
	return ui.Ctrl
}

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
	m.env.ZIPDialog()
	m.env.GuardDialog()
	// The skills page holds its own client, which follows the connection.
	connections.Mount(m.env, func(client *api.Client) { m.api, m.offline = client, nil })

	ui.Shortcut(appMod(), ui.KeyComma, func() { m.env.Go("/settings") })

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
		kit.DynamicOn(shown, func(which screen) {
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
			m.pages()
		})
	})
}

// Below these widths a page's columns are squeezed to a character a line, as
// under a large text size: the page keeps the width and scrolls sideways. The
// smallest window at the usual text size is wider than both.
const (
	listPageMin     = 640 // a 320 list and its detail
	settingsPageMin = 560
)

// pages is what stands beside the sidebar.
func (m *Model) pages() {
	size := ui.Current().Size()
	width := func() float32 {
		least := float32(listPageMin)
		if logic.IsSidebarHrefActive(m.env.Router.Path(), "/settings") {
			least = settingsPageMin
		}
		return max(size.Get().Width-sidebarWidth, least)
	}
	ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(0), s.Align(s.Stretch), s.Overflow(s.ScrollX)).Children(func() {
		ui.Column().Style(s.Width(width), s.NoShrink(true), s.Align(s.Stretch), s.Overflow(s.Clip)).
			Children(func() { connections.For(m.env).Gate(m.gate) })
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
	kit.DynamicOn(state, func(state gateState) {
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
						page.ErrorCard(m.t.T("connStatusError"), m.t.T("errorBoundaryTitle"), page.Reason(err), func() {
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
			page.ErrorCard(m.t.T("connStatusError"), m.t.T("connErrorTitle", "label", m.t.T("connLocal")), page.Reason(m.offline), func() {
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
		page.ErrorCard(m.t.T("connStatusError"), m.t.T("errorBoundaryTitle"), m.storeErr.Error(), func() {
			kit.Button(kit.Primary, kit.ButtonMd, "", m.t.T("retry"), func() {
				m.storeErr = m.env.Store.Migrate()
				m.env.Changed()
			})
		})
	})
}
