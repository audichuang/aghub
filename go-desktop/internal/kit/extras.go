package kit

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Card is HeroUI's Card: a padded surface of parts 12px apart, with the
// theme's shadow.
func Card() ui.Element {
	return ui.Column().Style(
		s.Background(Surface), s.Radius(RadiusCard), s.Shadow(SurfaceShadow), s.NoShrink(true),
		s.Padding(Space4), s.Gap(Space3), s.Align(s.Stretch),
	)
}

// CardHeader holds a CardTitle and a CardDescription.
func CardHeader(body func()) ui.Element { return part(s.Of(), body) }

// CardTitle is the heading of a Card.
func CardTitle(text string) ui.Element {
	return Text(text, TextSm, 24, Foreground).Role(ui.RoleHeading).Level(3).Style(s.FontWeight(s.Medium))
}

// CardDescription is the muted line under a CardTitle.
func CardDescription(text string) ui.Element { return Text(text, TextSm, LineSm, Muted) }

// CardContent is the body of a Card.
func CardContent(body func()) ui.Element { return part(s.Of(s.Grow(1), s.Gap(Space1)), body) }

// CardFooter is the row of actions at the bottom of a Card.
func CardFooter(body func()) ui.Element {
	row := ui.Row().Style(s.Align(s.Center))
	row.Children(body)
	return row
}

func part(style s.Attr, body func()) ui.Element {
	el := ui.Column().Style(s.Align(s.Stretch), style)
	el.Children(body)
	return el
}

// SecondarySurface is HeroUI's Surface in its secondary variant, the one the
// app uses: a background for what is inside it.
func SecondarySurface() ui.Element {
	return ui.Column().Style(s.Background(SurfaceSecondary), s.TextColor(Foreground), s.Align(s.Stretch))
}

// Link is HeroUI's Link without an address: text underlined under the
// pointer that runs click. It is 14px medium; Style changes that. MyGo gives
// an element of the link role Enter and not Space, as React Aria does.
func Link(label string, click func()) ui.Element {
	b := ui.ButtonBase().Role(ui.RoleLink).Label(label).Style(
		s.AlignSelf(s.Start), s.Radius(RadiusField), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.FontWeight(s.Medium), s.TextColor(Foreground),
	)
	b.Group()
	if click != nil {
		b.OnClick(click)
	}
	b.Children(func() {
		ui.Text(label).Style(
			s.DecorationThickness(1.5),
			s.UnderlineOffset(4), s.GroupHover(s.Underline(true), s.DecorationColor(Muted.Alpha(.5))),
			s.GroupPressed(s.Underline(true), s.DecorationColor(Muted)),
		)
	})
	return b
}

// NumberOptions are the texts of a NumberField.
type NumberOptions struct {
	// Name names the input; Decrease and Increase the two buttons.
	Name, Placeholder, Decrease, Increase string
}

// NumberField is HeroUI's NumberField of a whole number from lo to hi: value
// holds its digits, "" while empty. As there, what is typed reaches value,
// held to the range, once Enter is pressed or the focus leaves; Up, Down,
// Page Up, Page Down, Home, End and the two buttons apply at once. It returns
// the group, which Field labels and marks invalid.
func NumberField(value *ui.Signal[string], lo, hi int, o NumberOptions) ui.Element {
	text := ui.NewSignal(grouped(value.Peek()))
	// Follows a value the app sets.
	ui.Effect(func() { text.Set(grouped(value.Get())) })
	number := func() (int, bool) {
		n, err := strconv.Atoi(digits(text.Peek()))
		return n, err == nil
	}
	set := func(n int) {
		v := strconv.Itoa(max(lo, min(n, hi)))
		value.Set(v)
		text.Set(grouped(v))
	}
	commit := func() {
		if n, ok := number(); ok {
			set(n)
			return
		}
		value.Set("")
		text.Set("")
	}
	// From empty, up goes to lo and down to hi.
	step := func(by int) {
		n, ok := number()
		switch {
		case ok:
			set(n + by)
		case by > 0:
			set(lo)
		default:
			set(hi)
		}
	}
	atEnd := func(end int) bool {
		n, err := strconv.Atoi(digits(text.Get()))
		return err == nil && (end == lo && n <= lo || end == hi && n >= hi)
	}

	group := ui.Row().Role(ui.RoleGroup).Label(o.Name).Style(
		s.Height(36), s.Align(s.Stretch), s.Radius(RadiusField),
		s.Background(Surface), s.Shadow(SurfaceShadow), s.Overflow(s.Clip),
		s.Hover(s.Background(FieldHover)), s.FocusWithin(s.Background(Surface), s.Shadow(FocusShadow)),
		s.Invalid(s.Shadow(InvalidShadow)),
	)
	group.OnFocusLeave(commit)
	group.Children(func() {
		var in *ui.TextInputElement
		button := func(icon, label string, by, end int, border s.Attr) {
			b := ui.ButtonBase().Label(label).TabStop(false).Style(
				s.Width(Space10), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.BorderColor(Muted.Alpha(.15)), border,
				s.Pressed(s.Background(Foreground.Alpha(.1)), s.Scale(.97)),
			)
			b.Disabled(func() bool { return atEnd(end) })
			b.OnClick(func() {
				step(by)
				in.Focus()
			})
			b.Children(func() { Icon(icon, Space4, Foreground) })
		}
		button("StepMinus", o.Decrease, -1, lo, s.BorderWidth(0, 1, 0, 0))
		in = ui.TextInputBase(text).Placeholder(o.Placeholder).Keyboard(ui.KeyboardNumber)
		in.Label(o.Name).FocusRing(false).Style(
			s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.SingleLine(true), s.PaddingX(Space3), s.PaddingY(Space2),
			s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.TextColor(Foreground), s.PlaceholderColor(Muted),
			s.FontFeatures("tnum"),
		)
		in.OnChange(func() {
			if kept := strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' || r == ',' {
					return r
				}
				return -1
			}, text.Peek()); kept != text.Peek() {
				text.Set(kept)
			}
		})
		in.OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEnter || k.Mods != 0 {
				return false
			}
			commit()
			submitForm()
			return true
		})
		in.OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyUp, ui.KeyPageUp:
				step(1)
			case ui.KeyDown, ui.KeyPageDown:
				step(-1)
			case ui.KeyHome:
				set(lo)
			case ui.KeyEnd:
				set(hi)
			default:
				return false
			}
			return true
		})
		button("StepPlus", o.Increase, 1, hi, s.BorderWidth(0, 0, 0, 1))
	})
	return group
}

func digits(text string) string { return strings.ReplaceAll(text, ",", "") }

// grouped writes a whole number's digits with the thousands apart, as
// Intl.NumberFormat does in the app's languages.
func grouped(value string) string {
	out := []byte(value)
	for i := len(out) - 3; i > 0; i -= 3 {
		out = slices.Insert(out, i, ',')
	}
	return string(out)
}

// InputGroup is HeroUI's secondary InputGroup, an input with what suffix
// makes at its end, as a button that shows a password. It returns the group,
// which takes Invalid, and the input, which takes the rest.
func InputGroup(value *ui.Signal[string], suffix func()) (ui.Element, *ui.TextInputElement) {
	focused := ui.NewSignal(false)
	group := ui.Row().Style(
		s.MinHeight(36), s.Align(s.Center), s.Radius(RadiusField), s.Background(Default),
		s.Hover(s.Background(DefaultHover)),
		// The ring shows for the input's focus, not the suffix's.
		s.When(focused.Get, s.Background(Default), s.Hover(s.Background(Default)), s.Shadow(s.BoxShadow{Spread: 2, Color: Accent})),
		s.Invalid(s.Shadow(InvalidShadow)),
	)
	var in *ui.TextInputElement
	group.Children(func() {
		in = ui.TextInputBase(value)
		in.FocusRing(false).Style(
			s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.SingleLine(true), s.PaddingLeft(Space3), s.PaddingY(Space2),
			s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.TextColor(Foreground), s.PlaceholderColor(Muted),
		)
		in.OnFocus(focused.Set)
		submits(in)
		ui.Row().Style(s.PaddingLeft(Space3), s.NoShrink(true)).Children(suffix)
	})
	return group, in
}

// ScrollShadow is HeroUI's ScrollShadow with the scroll bar hidden: what body
// makes scrolls, fading over size DIPs at an edge that has more past it.
func ScrollShadow(size float32, body func()) ui.Element {
	state := ui.NewScrollState()
	el := ui.Column().Style(s.Overflow(s.Scroll), s.MinHeight(s.Px(0)), s.Align(s.Stretch))
	el.TrackScroll(state).Scrollbars(false)
	el.Children(body)
	height := el.Size()
	ui.Effect(func() {
		h := height.Get().Height
		top, bottom := state.Y() > 0, state.Y() < state.MaxY()-.5
		if h <= 0 || !top && !bottom {
			el.Mask()
			return
		}
		black, edge := s.RGB(0, 0, 0), min(size/h, .5)
		first, last := black, black
		if top {
			first = s.Transparent
		}
		if bottom {
			last = s.Transparent
		}
		el.Mask(ui.Mask{Image: ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
			{Color: first, At: 0}, {Color: black, At: edge}, {Color: black, At: 1 - edge}, {Color: last, At: 1},
		}}})
	})
	return el
}
