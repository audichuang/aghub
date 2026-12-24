package onboarding

// The driver.js tour and styles/onboarding.css.

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// driver.js paints the overlay color, itself translucent, at the same opacity.
const (
	shadeTour  = .54 * .54
	shadeSetup = .52 * .52
)

const (
	start = iota
	center
	end
)

var aligns = [...]ui.Placement{start: {Align: s.Start}, center: {Align: s.Center}, end: {Align: s.End}}

type step struct {
	anchor, title, description string
	side                       ui.Side
	align                      int
}

type tour struct {
	steps []step
	index *ui.Signal[int]
	// done labels the last step's button, finished runs after it.
	done     string
	shade    float32
	finished func()
	// plain leaves out the progress and the way back.
	plain bool
}

func (c *controller) newTour(steps []step, done string, shade float32, finished func()) *tour {
	if len(steps) == 0 {
		return nil
	}
	return &tour{steps: steps, index: ui.NewSignal(0), done: done, shade: shade, finished: finished}
}

func (c *controller) move(t *tour, by int) {
	switch i := t.index.Peek() + by; {
	case i < 0:
	case i < len(t.steps):
		t.index.Set(i)
	default:
		c.close()
		if t.finished != nil {
			t.finished()
		}
	}
}

// The stage is the highlighted part: the target grown by stagePadding.
const (
	stagePadding = 10
	stageRadius  = 14
	follow       = 100 * time.Millisecond
)

// overlay darkens the window but the stage, and puts the step's popover beside
// it. A press on the dark ends the tour, one on the stage reaches the target.
func (c *controller) overlay(t *tour) {
	ui.Shortcut(0, ui.KeyEscape, c.close)
	ui.Shortcut(0, ui.KeyRight, func() { c.move(t, 1) })
	ui.Shortcut(0, ui.KeyLeft, func() { c.move(t, -1) })

	stage := ui.NewSignal(ui.Rect{})
	measure := func() {
		if el, ok := page.Anchored(c.e, t.steps[t.index.Peek()].anchor); ok {
			b := el.Bounds()
			stage.Set(ui.Rect{X: b.X - stagePadding, Y: b.Y - stagePadding, W: b.W + 2*stagePadding, H: b.H + 2*stagePadding})
		}
	}
	// The target moves with the window and with what loads around it.
	var cancel func()
	var tick func()
	tick = func() {
		measure()
		cancel = c.window.After(follow, tick)
	}
	ui.Watch(t.index.Get, func(int, int) { measure() })
	tick()
	ui.OnCleanup(func() { cancel() })

	var spot ui.Element
	ui.Overlay(func() {
		shade := ui.Box().Role(ui.RoleGroup).Style(s.Position(s.Absolute), s.Insets(0))
		shade.Draw(func(p *ui.Painter, r ui.Rect) {
			hole := stage.Peek()
			p.FillPath(around(r, hole, stageRadius), s.RGBA(12, 18, 28, t.shade))
		})
		shade.HitTest(func(x, y float32, _ ui.Rect) bool { return !stage.Peek().Contains(ui.Point{X: x, Y: y}) }).OnClick(c.close)
		ui.Watch(stage.Get, func(ui.Rect, ui.Rect) { shade.Repaint() })

		// An empty box over the stage, for the popover to stand beside.
		spot = ui.Box().PassThrough(true).Style(
			s.Position(s.Absolute),
			s.Left(func() float32 { return stage.Get().X }), s.Top(func() float32 { return stage.Get().Y }),
			s.Width(func() float32 { return stage.Get().W }), s.Height(func() float32 { return stage.Get().H }),
		)
	})
	ui.DynamicOn(t.index.Get, func(i int) {
		st := t.steps[i]
		place := aligns[st.align]
		place.Side, place.Offset, place.EdgeMargin = st.side, 10, 11
		ui.AttachTo(spot, place, func(el ui.Element) { c.popover(el, t, i) })
	})
}

// arrow is driver.js's triangle from the popover's edge to the target.
func arrow(r ui.Rect, side ui.Side, align int) *ui.Path {
	const size, inset = 7, 15
	// along is where on the edge from..from+length the arrow sits.
	along := func(from, length float32) float32 {
		return [...]float32{start: from + inset, center: from + length/2, end: from + length - inset}[align]
	}
	p := new(ui.Path)
	switch side {
	case ui.SideRight:
		y := along(r.Y, r.H)
		p.MoveTo(r.X, y-size).LineTo(r.X-size, y).LineTo(r.X, y+size)
	case ui.SideLeft:
		x, y := r.X+r.W, along(r.Y, r.H)
		p.MoveTo(x, y-size).LineTo(x+size, y).LineTo(x, y+size)
	default:
		x := along(r.X, r.W)
		p.MoveTo(x-size, r.Y).LineTo(x, r.Y-size).LineTo(x+size, r.Y)
	}
	return p.Close()
}

// around is r with a rounded hole cut out of it.
func around(r, hole ui.Rect, radius float32) *ui.Path {
	x0, y0, x1, y1 := hole.X, hole.Y, hole.X+hole.W, hole.Y+hole.H
	k := min(radius, hole.W/2, hole.H/2)
	return new(ui.Path).
		MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close().
		MoveTo(x0+k, y0).LineTo(x1-k, y0).QuadTo(x1, y0, x1, y0+k).LineTo(x1, y1-k).QuadTo(x1, y1, x1-k, y1).
		LineTo(x0+k, y1).QuadTo(x0, y1, x0, y1-k).LineTo(x0, y0+k).QuadTo(x0, y0, x0+k, y0).Close().
		FillRule(ui.EvenOdd)
}

func (c *controller) popover(panel ui.Element, t *tour, i int) {
	st, tr := t.steps[i], c.e.T
	panel.Role(ui.RoleDialog).Label(st.title).Style(
		s.MinWidth(304), s.MaxWidth(350), s.Padding(16), s.Radius(stageRadius), s.Background(kit.Surface),
		s.BorderWidth(1), s.BorderColor(kit.Border), s.Shadow(kit.OverlayShadow), s.Align(s.Stretch),
	)
	panel.DrawOver(func(p *ui.Painter, r ui.Rect) { p.FillPath(arrow(r, st.side, st.align), kit.Surface) })
	panel.Children(func() {
		ui.Text(st.title).Role(ui.RoleHeading).Level(2).Style(
			s.FontSize(15), s.FixedLineHeight(21), s.FontWeight(s.Semibold), s.TextColor(kit.Foreground), s.PaddingRight(kit.Space5),
		)
		kit.Text(st.description, 13, 20, kit.Muted).Style(s.MarginTop(kit.Space1_5))
		ui.Row().Style(s.MarginTop(kit.Space4), s.Gap(kit.Space3), s.Align(s.Center)).Children(func() {
			if !t.plain {
				kit.Text(tr.T("onboardingProgressText", "current", i+1, "total", len(t.steps)), kit.TextXS, kit.LineXS, kit.Muted)
			}
			ui.Spacer()
			ui.Row().Style(s.Gap(kit.Space1)).Children(func() {
				if !t.plain {
					tourButton(tr.T("back"), func() { c.move(t, -1) }).Disabled(i == 0)
				}
				label := tr.T("next")
				if i == len(t.steps)-1 {
					label = t.done
				}
				tourButton(label, func() { c.move(t, 1) }).AutoFocus()
			})
		})
		x := ui.ButtonBase().Label(tr.T("menu.close")).Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(32), s.Height(28), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
		)
		x.OnClick(c.close)
		x.Children(func() { kit.Icon("XMark", 14, kit.Foreground) })
	})
}

func tourButton(label string, click func()) ui.Element {
	b := ui.ButtonBase().Label(label).Style(
		s.Height(32), s.PaddingX(kit.Space3), s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.Background(kit.Surface),
		s.BorderWidth(1), s.BorderColor(kit.Border), s.Hover(s.Background(kit.Default)), s.Cursor(s.CursorPointer),
		s.Disabled(s.Opacity(.5)),
	)
	b.OnClick(click)
	b.Children(func() { kit.Text(label, kit.TextXS, kit.LineXS, kit.Foreground).Style(s.FontWeight(s.Semibold)) })
	return b
}
