package inference

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// smallMuted is the text of a count.
func smallMuted() s.Attr {
	return s.Of(s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Muted), s.SingleLine(true), s.NoShrink(true))
}

// button is an icon-only HeroUI button.
type button struct {
	icon, label, tip string
	size             float32 // 32 when 0
	mark             s.Color // the foreground when unset
	hover            s.Color // the mark's under the pointer
	filled           bool    // the tertiary variant
	// disabled greys the button out; pending does too and takes no press, but
	// keeps the focus; turn turns the icon.
	disabled, pending, turn func() bool
	click                   func()
}

func iconButton(o button) ui.Element {
	if o.size == 0 {
		o.size = kit.ButtonSm
	}
	if !o.mark.IsSet() {
		o.mark = kit.DefaultForeground
	}
	bg, over := s.Color(s.Transparent), kit.Default
	if o.filled {
		bg, over = kit.Default, kit.DefaultHover
	}
	b := ui.ButtonBase().Style(
		s.Width(o.size), s.Height(o.size), s.Radius(o.size/2), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		s.Background(bg), s.Hover(s.Background(over)), s.Pressed(s.Scale(.97)), s.Cursor(s.CursorPointer),
		s.Disabled(s.Opacity(.5)),
	).Label(o.label)
	b.Group()
	if o.tip != "" {
		b.Tooltip(o.tip)
	}
	disabled := func() bool { return o.disabled != nil && o.disabled() }
	pending := func() bool { return o.pending != nil && o.pending() }
	b.Disabled(disabled)
	b.AccessDisabled(func() bool { return disabled() || pending() })
	b.Style(s.When(func() bool { return pending() && !disabled() }, s.Opacity(.5), s.Hover(s.Background(bg))))
	b.OnClick(func() {
		if !pending() && o.click != nil {
			o.click()
		}
	})
	b.Children(func() {
		kit.DynamicOn(func() bool { return o.turn != nil && o.turn() }, func(turning bool) {
			mark := kit.Icon(o.icon, kit.Space4, o.mark)
			if o.hover.IsSet() {
				mark.Style(s.GroupHover(s.TextColor(o.hover)))
			}
			if turning {
				kit.Spin(mark, time.Second)
			}
		})
	})
	return b
}

// pendingButton is a primary kit.PendingButton that keeps its label while
// pending, as this page's buttons do in React: only faded, without the hover of
// the pointer that pressed it, and as wide as before.
func pendingButton(label string, pending func() bool, click func()) ui.Element {
	b := kit.Button(kit.Primary, kit.ButtonMd, "", label, func() {
		if !pending() {
			click()
		}
	})
	return b.AccessDisabled(pending).Style(s.When(pending, s.Opacity(.5), s.Hover(s.Background(kit.Accent))))
}

// twoLineSelect is a select whose options, and the choice it shows, have a
// name over a muted line.
func twoLineSelect(selected *ui.Signal[string], ids []string, option func(id string) (name, detail string)) ui.Element {
	lines := func(id string) {
		name, detail := option(id)
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space0_5)).Children(func() {
			kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
			kit.Line(detail, kit.TextXS, kit.LineXS, kit.Muted)
		})
	}
	el := kit.SelectBox(selected, ids, kit.SelectOptions{
		Secondary: true, NoMark: true, Content: lines, Value: lines,
		Name: func(id string) string { name, _ := option(id); return name },
	})
	el.Style(s.Height(54), s.PaddingY(kit.Space2))
	return el
}

// helpMark is the question mark beside a label, which tells help.
func helpMark(help string) ui.Element {
	b := ui.ButtonBase().Style(
		s.Width(kit.Space4), s.Height(kit.Space4), s.Radius(kit.Space2), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
	).Label(help).Tooltip(help)
	b.Children(func() { kit.Icon("QuestionMarkCircle", kit.Space4, kit.Muted) })
	return b
}
