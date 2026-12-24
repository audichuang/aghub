package inference

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// smallMuted is the text of a count.
var smallMuted = s.Of(s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Muted), s.SingleLine(true), s.NoShrink(true))

// button is an icon-only HeroUI button.
type button struct {
	icon, label, tip string
	size             float32 // 32 when 0
	mark             s.Color // the foreground when unset
	hover            s.Color // the mark's under the pointer
	filled           bool    // the tertiary variant
	// disabled greys the button out; pending shows a spinner and takes no
	// press; turn turns the icon.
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
	b.OnClick(func() {
		if !pending() && o.click != nil {
			o.click()
		}
	})
	b.Children(func() {
		ui.DynamicOn(pending, func(busy bool) {
			if busy {
				kit.SpinnerColor(kit.Space4, o.mark)
				return
			}
			ui.DynamicOn(func() bool { return o.turn != nil && o.turn() }, func(turning bool) {
				mark := kit.Icon(o.icon, kit.Space4, o.mark)
				if o.hover.IsSet() {
					mark.Style(s.GroupHover(s.TextColor(o.hover)))
				}
				if turning {
					kit.Spin(mark, time.Second)
				}
			})
		})
	})
	return b
}

// helpMark is the question mark beside a label, which tells help.
func helpMark(help string) {
	b := ui.ButtonBase().Style(
		s.Width(kit.Space4), s.Height(kit.Space4), s.Radius(kit.Space2), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
	).Label(help).Tooltip(help)
	b.Children(func() { kit.Icon("QuestionMarkCircle", kit.Space4, kit.Muted) })
}
