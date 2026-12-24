package kit

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SelectOptions are what a SelectBox shows besides its choice.
type SelectOptions struct {
	Placeholder string
	Secondary   bool
	// Name is what an option is called, the value itself when nil.
	Name func(value string) string
	// Action, unless "", is a last row under a line that runs OnAction and
	// leaves the choice as it was, as the app's "add token".
	Action   string
	OnAction func()
}

// actionValue is what the Action row stands for among the values.
const actionValue = "\x00action"

// SelectBox is HeroUI's Select of one of options, "" while nothing is chosen.
// It is as wide as its room; Label and Invalid go on the result.
func SelectBox(selected *ui.Signal[string], options []string, o SelectOptions) ui.Element {
	name := o.Name
	if name == nil {
		name = func(v string) string { return v }
	}
	sel := ui.SelectBase(selected)
	trigger := sel.Trigger
	trigger.Style(
		s.Height(36), s.PaddingLeft(Space3), s.PaddingRight(Space2), s.Radius(RadiusField), s.Align(s.Center),
		s.Justify(s.Start), s.Cursor(s.CursorPointer), s.Background(Surface), s.Shadow(SurfaceShadow),
		s.Hover(s.Background(FieldHover)), s.Invalid(s.Shadow(InvalidShadow)),
	)
	if o.Secondary {
		trigger.Style(s.Background(Default), s.Shadow(s.BoxShadow{}), s.Hover(s.Background(DefaultHover)))
	}
	shown := func() string {
		if v := selected.Get(); v != "" {
			return name(v)
		}
		return o.Placeholder
	}
	trigger.Children(func() {
		ui.Text(shown).Style(
			s.Grow(1), s.Basis(s.Px(0)), s.SingleLine(true), s.FontSize(TextSm), s.FixedLineHeight(LineSm),
			s.TextColor(func() s.Color {
				if selected.Get() == "" {
					return Muted
				}
				return Foreground
			}),
		)
		ui.DynamicOn(sel.Open, func(open bool) {
			icon := "SelectChevron"
			if open {
				icon = "SelectChevronUp"
			}
			Icon(icon, Space4, Muted)
		})
	})
	sel.Popup(func(panel ui.Element) {
		popoverLook(panel)
		before := selected.Peek()
		for _, v := range options {
			item := sel.Item(v).Label(name(v))
			optionLook(item)
			item.Style(s.PaddingX(Space2_5))
			item.Children(func() {
				optionText(name(v))
				if selected.Peek() == v {
					optionMark()
				}
			})
		}
		if o.Action == "" {
			return
		}
		ui.Column().Style(
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(Border), s.PaddingTop(Space1), s.Align(s.Stretch),
		).Children(func() {
			item := sel.Item(actionValue).Label(o.Action)
			optionLook(item)
			item.Style(s.PaddingX(Space2_5))
			// Choosing has just put actionValue in selected.
			item.OnClick(func() {
				selected.Set(before)
				if o.OnAction != nil {
					o.OnAction()
				}
			})
			item.Children(func() { optionText(o.Action) })
		})
	}, ui.Placement{Offset: 8, MatchWidth: true})
	return trigger
}

// popoverLook is the panel of a select's or a menu's popover.
func popoverLook(panel ui.Element) {
	panel.Style(
		s.Background(Overlay), s.Radius(22), s.Padding(Space1_5), s.Gap(Space1), s.BorderWidth(0),
		s.Shadow(OverlayShadow), s.Align(s.Stretch),
	)
}

// optionLook is HeroUI's list box item.
func optionLook(el ui.Element) {
	el.Style(
		s.MinHeight(36), s.PaddingX(Space2), s.PaddingY(Space1_5), s.Gap(Space3), s.Radius(RadiusItem),
		s.Align(s.Center), s.Justify(s.Start), s.Background(s.Transparent), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(Default)), s.Pressed(s.Scale(.98)),
	)
}

func optionText(text string) {
	Line(text, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium), s.Grow(1))
}

func optionMark() { Icon("Check", 10, DefaultForeground).Style(s.MarginRight(Space1)) }

// Option is one row of a ListBox or a TagGroup.
type Option struct {
	ID, Label string
	// Content fills the row in place of the label, when set.
	Content func()
}

// toggle is React Aria's selection: a press takes id into the choice or out of
// it; without multiple it replaces the choice.
func toggle(selected *ui.Signal[[]string], id string, multiple bool) {
	chosen := selected.Peek()
	switch {
	case slices.Contains(chosen, id):
		chosen = slices.DeleteFunc(slices.Clone(chosen), func(v string) bool { return v == id })
	case multiple:
		chosen = append(slices.Clone(chosen), id)
	default:
		chosen = []string{id}
	}
	selected.Set(chosen)
}

// choices makes the options of a list or a tag group: each a button, the group
// one stop of Tab, and Escape clearing the choice.
func choices(options []Option, selected *ui.Signal[[]string], multiple bool, prev, next []ui.Key, look func(el ui.Element, on func() bool), body func(o Option, on func() bool)) []ui.Element {
	els := make([]ui.Element, len(options))
	entry := 0
	if chosen := selected.Peek(); len(chosen) > 0 {
		entry = max(0, slices.IndexFunc(options, func(o Option) bool { return o.ID == chosen[0] }))
	}
	for i, o := range options {
		on := func() bool { return slices.Contains(selected.Get(), o.ID) }
		// AccessSelected, as Selected would paint the theme's highlight.
		el := ui.ButtonBase().Role(ui.RoleListItem).Label(o.Label).AccessSelected(on)
		look(el, on)
		el.OnClick(func() { toggle(selected, o.ID, multiple) })
		el.OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEscape || len(selected.Peek()) == 0 {
				return false
			}
			selected.Set(nil)
			return true
		})
		el.Children(func() { body(o, on) })
		els[i] = el
	}
	rove(els, entry, prev, next)
	return els
}

// ListBox is HeroUI's ListBox of options, named by label.
func ListBox(label string, options []Option, selected *ui.Signal[[]string], multiple bool) ui.Element {
	list := ui.Column().Style(s.Padding(Space1), s.Gap(Space1), s.Align(s.Stretch)).Role(ui.RoleList).Label(label).Multiselectable(multiple)
	list.Children(func() {
		up, down := []ui.Key{ui.KeyUp}, []ui.Key{ui.KeyDown}
		els := choices(options, selected, multiple, up, down, func(el ui.Element, on func() bool) {
			optionLook(el)
			el.Style(s.PaddingRight(28))
		}, func(o Option, on func() bool) {
			if o.Content != nil {
				o.Content()
			} else {
				optionText(o.Label)
			}
			ui.Show(on, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Right(Space2), s.Top(13)).Children(func() {
					Icon("Check", 10, DefaultForeground)
				})
			})
		})
		labels := make([]string, len(options))
		for i, o := range options {
			labels[i] = o.Label
		}
		typeSelect(els, labels)
	})
	return list
}

// TagGroup is HeroUI's TagGroup: tags of which some are chosen. surface is the
// variant for tags on the page rather than on a card.
func TagGroup(label string, options []Option, selected *ui.Signal[[]string], multiple, surface bool) ui.Element {
	g := ui.Row().Style(s.Wrap(true), s.Gap(Space1_5), s.Align(s.Center)).Role(ui.RoleList).Label(label).Multiselectable(multiple)
	g.Children(func() {
		prev, next := []ui.Key{ui.KeyLeft, ui.KeyUp}, []ui.Key{ui.KeyRight, ui.KeyDown}
		choices(options, selected, multiple, prev, next, func(el ui.Element, on func() bool) {
			bg, hover := Default, DefaultHover
			if surface {
				bg, hover = Surface, Default
			}
			el.Style(
				s.PaddingX(Space2), s.PaddingY(Space1), s.Gap(Space1), s.Radius(RadiusField), s.Cursor(s.CursorPointer),
				s.Background(bg), s.Hover(s.Background(hover)),
				s.When(on, s.Background(AccentSoft), s.Hover(s.Background(AccentSoftHover))),
			)
		}, func(o Option, on func() bool) {
			if o.Content != nil {
				o.Content()
				return
			}
			Line(o.Label, TextXS, LineXS, DefaultForeground).Style(s.FontWeight(s.Medium), s.TextColor(func() s.Color {
				if on() {
					return AccentSoftForeground
				}
				return DefaultForeground
			}))
		})
	})
	return g
}
