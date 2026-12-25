package kit

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SelectOptions are what a SelectBox shows besides its choice.
type SelectOptions struct {
	Placeholder string
	Secondary   bool
	// Name is what an option is called, the value itself when nil.
	Name func(value string) string
	// Content draws an option's row, and Value the choice in the trigger, in
	// place of the name; either may be nil.
	Content, Value func(value string)
	// Disabled greys an option out, as the "no projects" one; may be nil.
	Disabled func(value string) bool
	// NoMark leaves out the check mark of the chosen option, as most selects of
	// the app do; those with one name a scope, a credential, a branch, an agent
	// or a preset.
	NoMark bool
	// Search puts a search field over the options, which it then gives.
	Search *SelectSearch
	// Action, unless "", is a last row under a line that runs OnAction and
	// leaves the choice as it was, as the app's "add token". It does not go
	// with Search.
	Action   string
	OnAction func()
}

// SelectSearch is the search field in a SelectBox's popup. What is typed stays
// for the next opening, as in the app.
type SelectSearch struct {
	Label, Placeholder string
	// Match returns the options for what is typed, all of them for "". It may
	// read signals, as of options that load.
	Match func(query string) []string
	// Note is the text under the options, as "nothing matches", or "" for
	// none; may be nil.
	Note func(query string) string
	// Loading is the text of the row with a spinner that shows, without the
	// search field, while the options load, or "" once they have; may be nil.
	Loading func() string
}

func (o SelectOptions) name(value string) string {
	if o.Name == nil {
		return value
	}
	return o.Name(value)
}

// now is name for a row's body, which the select makes anew: what Name reads
// there follows nothing.
func (o SelectOptions) now(value string) string {
	return ui.Untrack(func() string { return o.name(value) })
}

// actionValue is what the Action row stands for among the values.
const actionValue = "\x00action"

// SelectBox is HeroUI's Select of one of options, "" while nothing is chosen.
// It is as wide as its room; Label and Invalid go on the result.
func SelectBox(selected *ui.Signal[string], options []string, o SelectOptions) ui.Element {
	if o.Search != nil {
		return searchSelect(selected, o)
	}
	sel := ui.SelectBase(selected)
	selectTrigger(sel.Trigger, selected, sel.Open, o)
	sel.Popup(func(panel ui.Element) {
		selectPanel(panel)
		before := selected.Peek()
		selectList(func() {
			for _, v := range options {
				item := sel.Item(v)
				selectRow(item, v, selected.Peek() == v, o)
				tabStays(item)
			}
			if o.Action == "" {
				return
			}
			ui.Column().Style(
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(Border), s.PaddingTop(Space1), s.Align(s.Stretch), s.NoShrink(true),
			).Children(func() {
				item := sel.Item(actionValue).Label(o.Action)
				optionLook(item)
				item.Style(s.PaddingX(Space2_5))
				tabStays(item)
				// Choosing has just put actionValue in selected.
				item.OnClick(func() {
					selected.Set(before)
					if o.OnAction != nil {
						o.OnAction()
					}
				})
				item.Children(func() { selectText(o.Action) })
			})
		})
	}, selectPlacement)
	return sel.Trigger
}

// selectPlacement is React Aria's "bottom": a popup wider than its trigger is
// centered on it, 12 DIPs from the window's edges at the least.
var selectPlacement = ui.Placement{Align: s.Center, Offset: 8, EdgeMargin: 12}

// tabStays keeps Tab in a select's popup, as React Aria does; MyGo's closes on
// it.
func tabStays(item ui.Element) {
	item.OnKey(func(k ui.KeyEvent) bool { return k.Key == ui.KeyTab })
}

func selectTrigger(trigger ui.Element, selected *ui.Signal[string], open func() bool, o SelectOptions) {
	trigger.Style(
		s.Height(36), s.PaddingLeft(Space3), s.PaddingRight(Space2), s.Radius(RadiusField), s.Align(s.Center),
		s.Justify(s.Start), s.Cursor(s.CursorPointer), s.Background(Surface), s.Shadow(SurfaceShadow),
		s.Hover(s.Background(FieldHover)), s.Invalid(s.Shadow(InvalidShadow)), faded,
	)
	if o.Secondary {
		trigger.Style(s.Background(Default), s.Shadow(s.BoxShadow{}), s.Hover(s.Background(DefaultHover)))
	}
	trigger.Children(func() {
		if o.Value != nil {
			value := ui.Row().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Center))
			value.Children(func() { ui.DynamicOn(selected.Get, o.Value) })
		} else {
			ui.Text(func() string {
				if v := selected.Get(); v != "" {
					return o.name(v)
				}
				return o.Placeholder
			}).Style(
				s.Grow(1), s.Basis(s.Px(0)), s.SingleLine(true), s.FontSize(TextSm), s.FixedLineHeight(LineSm),
				s.TextColor(func() s.Color {
					if selected.Get() == "" {
						return Muted
					}
					return Foreground
				}),
			)
		}
		ui.DynamicOn(open, func(open bool) {
			icon := "SelectChevron"
			if open {
				icon = "SelectChevronUp"
			}
			Icon(icon, Space4, Muted)
		})
	})
}

func selectPanel(panel ui.Element) {
	popoverLook(panel)
	panel.Style(s.Padding(0), s.Gap(0), s.Overflow(s.Clip))
}

// selectList holds a select's options, which scroll where the window has no
// room for all.
func selectList(body func()) ui.Element {
	list := ui.Column().Style(
		s.Padding(Space1_5), s.Gap(Space1), s.Align(s.Stretch), s.MinHeight(s.Px(0)), s.Overflow(s.Scroll),
	)
	list.Children(body)
	return list
}

func selectRow(row ui.Element, value string, on bool, o SelectOptions) {
	row.Label(o.now(value))
	optionLook(row)
	row.Style(s.PaddingX(Space2_5))
	if !o.NoMark {
		row.Style(s.PaddingRight(28))
	}
	if o.Disabled != nil {
		row.Disabled(o.Disabled(value))
	}
	row.Children(func() {
		if o.Content != nil {
			o.Content(value)
		} else {
			selectText(o.now(value))
		}
		if on && !o.NoMark {
			// In the middle of a row of any height.
			ui.Box().Style(
				s.Position(s.Absolute), s.Right(Space2+3), s.Top(0), s.Bottom(0), s.Justify(s.Center),
			).Children(func() { Icon("Check", 10, DefaultForeground) })
		}
	})
}

// searchSelect is a SelectBox with a search field. The popup of ui.SelectBase
// takes the letters typed in a field inside it to look for an option, so this
// one is a plain popover with the same keys.
func searchSelect(selected *ui.Signal[string], o SelectOptions) ui.Element {
	open, query := ui.NewSignal(false), ui.NewSignal("")
	trigger := ui.ButtonBase().Role(ui.RolePopUpButton).OnClick(func() { open.Set(!open.Peek()) })
	trigger.Value(func() string { return o.name(selected.Get()) })
	trigger.OnKey(func(k ui.KeyEvent) bool {
		if open.Peek() || k.Mods != 0 || k.Key != ui.KeyDown && k.Key != ui.KeyUp {
			return false
		}
		open.Set(true)
		return true
	})
	selectTrigger(trigger, selected, open.Get, o)
	loading := func() string {
		if o.Search.Loading == nil {
			return ""
		}
		return o.Search.Loading()
	}
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		selectPanel(panel)
		panel.Style(s.MinWidth(trigger.LayoutBounds().W))
		// The option Tab goes back to from the field, and those showing.
		last, opened := selected.Peek(), true
		var ids []string
		var rows []ui.Element
		var field *ui.TextInputElement
		panel.Children(func() {
			ui.Show(func() bool { return loading() == "" }, func() {
				head := ui.Row().Style(s.Padding(Space2), s.NoShrink(true))
				head.Children(func() {
					_, field = SearchFieldSecondary(query, o.Search.Placeholder)
					field.Label(o.Search.Label)
				})
				head.OnKey(func(k ui.KeyEvent) bool {
					if k.Key == ui.KeyTab && len(rows) > 0 {
						rows[max(0, slices.Index(ids, last))].Focus()
					}
					return k.Key == ui.KeyTab
				})
				ui.OnCleanup(func() { field = nil })
			})
			list := selectList(func() {
				// Joined, as DynamicOn compares with ==.
				ui.DynamicOn(func() string { return strings.Join(o.Search.Match(query.Get()), "\x00") }, func(match string) {
					ids, rows = nil, nil
					var names []string
					if match == "" {
						return
					}
					for v := range strings.SplitSeq(match, "\x00") {
						row := ui.ButtonBase().Role(ui.RoleOption).AccessSelected(func() bool { return selected.Get() == v })
						selectRow(row, v, selected.Peek() == v, o)
						if o.Disabled != nil && o.Disabled(v) {
							continue
						}
						ids, rows, names = append(ids, v), append(rows, row), append(names, o.now(v))
						row.OnClick(func() {
							open.Set(false)
							selected.Set(v)
						})
						row.OnHover(func(in bool) {
							// React Aria's too leaves the focus after a key: the popup
							// may just have opened under the pointer.
							keyed := slices.ContainsFunc(rows, ui.Element.FocusVisible)
							if in && !keyed && (field == nil || !field.Focused()) {
								row.Focus(ui.FocusOptions{PreventScroll: true})
							}
						})
						row.OnKey(func(k ui.KeyEvent) bool {
							if k.Key == ui.KeyTab && field != nil {
								field.Focus()
							}
							return k.Key == ui.KeyTab
						})
					}
					if len(rows) == 0 {
						return
					}
					entry := max(0, slices.Index(ids, last))
					rove(rows, entry, []ui.Key{ui.KeyUp}, []ui.Key{ui.KeyDown}, roveHooks{focused: func(i int) { last = ids[i] }})
					typeSelect(rows, names)
					if opened {
						opened = false
						rows[entry].AutoFocus()
					}
				})
				ui.Show(func() bool { return loading() != "" }, func() {
					row := ui.Row()
					optionLook(row)
					row.Style(s.PaddingX(Space2_5), s.Gap(Space2), s.Cursor(s.CursorDefault), s.Hover(s.Background(s.Transparent)))
					row.Children(func() {
						SpinnerColor(Space4, Muted)
						ui.Text(loading).Style(s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.TextColor(Muted))
					})
				})
			})
			list.Role(ui.RoleListBox).Label(o.Search.Label)
			if o.Search.Note != nil {
				note := func() string { return o.Search.Note(query.Get()) }
				ui.Show(func() bool { return note() != "" }, func() {
					ui.Text(note).Style(
						s.Padding(Space2, Space3), s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.TextColor(Muted), s.NoShrink(true),
					)
				})
			}
		})
	}, selectPlacement)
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
		s.Hover(s.Background(Default)), s.Pressed(s.Scale(.98)), s.NoShrink(true),
	)
}

// selectText is an option of a select, which the app writes without a Label.
func selectText(text string) { Line(text, TextSm, LineSm, Foreground).Style(s.Grow(1)) }

func optionText(text string) {
	Line(text, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium), s.Grow(1))
}

// Option is one row of a ListBox or a TagGroup.
type Option struct {
	ID, Label string
	// Content fills the row in place of the label, when set.
	Content func()
}

// picking is how a list or a tag group is chosen from.
type picking int

const (
	pickOne picking = iota
	pickMany
	// pickFollow is React Aria's selectionBehavior="replace": the choice
	// follows the focus.
	pickFollow
)

// toggle is React Aria's selection: a press takes id into the choice or out of
// it; but for pickMany it replaces the choice.
func toggle(selected *ui.Signal[[]string], id string, mode picking) {
	chosen := selected.Peek()
	switch {
	case slices.Contains(chosen, id):
		// React Aria empties it here too, but every such list of the app
		// ignores an empty choice.
		if mode == pickFollow {
			return
		}
		chosen = slices.DeleteFunc(slices.Clone(chosen), func(v string) bool { return v == id })
	case mode == pickMany:
		chosen = append(slices.Clone(chosen), id)
	default:
		chosen = []string{id}
	}
	selected.Set(chosen)
}

// choices makes the options of a list or a tag group: each a button, the group
// one stop of Tab, and Escape clearing the choice.
func choices(options []Option, selected *ui.Signal[[]string], mode picking, prev, next []ui.Key, look func(el ui.Element, on func() bool), body func(o Option, on func() bool)) []ui.Element {
	c := ui.Current()
	els := make([]ui.Element, len(options))
	entry, entered := -1, false
	if chosen := selected.Peek(); len(chosen) > 0 {
		entry = slices.IndexFunc(options, func(o Option) bool { return o.ID == chosen[0] })
	}
	for i, o := range options {
		on := func() bool { return slices.Contains(selected.Get(), o.ID) }
		// AccessSelected, as Selected would paint the theme's highlight.
		el := ui.ButtonBase().Role(ui.RoleListItem).Label(o.Label).AccessSelected(on)
		look(el, on)
		el.OnClick(func() { toggle(selected, o.ID, mode) })
		el.OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEscape || len(selected.Peek()) == 0 {
				return false
			}
			if mode != pickFollow { // as in toggle
				selected.Set(nil)
			}
			return true
		})
		el.Children(func() { body(o, on) })
		els[i] = el
	}
	var moved func(i int)
	if mode == pickFollow {
		moved = func(i int) { toggle(selected, options[i].ID, mode) }
	}
	rove(els, max(0, entry), prev, next, roveHooks{moved: moved, focused: func(i int) {
		// Tab into a list never entered before; a press chooses by itself.
		first := !entered && entry < 0 && els[i].FocusVisible()
		entered = true
		if !first {
			return
		}
		if to := len(els) - 1; i != to && c.Modifiers()&ui.Shift != 0 {
			// Coming back from after it, it is entered at the end.
			i = to
			els[i].Focus()
		}
		if moved != nil {
			moved(i)
		}
	}})
	return els
}

// ListBox is HeroUI's ListBox of options, named by label, as the app shows it:
// what is chosen lies on the surface color, without a mark. The app's p-2 on
// some goes on the result.
func ListBox(label string, options []Option, selected *ui.Signal[[]string], multiple bool) ui.Element {
	mode := pickOne
	if multiple {
		mode = pickMany
	}
	return listBox(label, options, selected, mode)
}

// FollowListBox is a ListBox of one choice that follows the focus, HeroUI's
// selectionBehavior="replace", as a list that shows what is chosen beside it.
// Typing to find an option moves the focus alone; the choice is never emptied.
func FollowListBox(label string, options []Option, selected *ui.Signal[[]string]) ui.Element {
	return listBox(label, options, selected, pickFollow)
}

func listBox(label string, options []Option, selected *ui.Signal[[]string], mode picking) ui.Element {
	list := ui.Column().Style(s.Padding(Space1), s.Gap(Space1), s.Align(s.Stretch)).Role(ui.RoleList).Label(label).Multiselectable(mode == pickMany)
	list.Children(func() {
		up, down := []ui.Key{ui.KeyUp}, []ui.Key{ui.KeyDown}
		els := choices(options, selected, mode, up, down, func(el ui.Element, on func() bool) {
			optionLook(el)
			el.Style(s.When(on, s.Background(Surface), s.Hover(s.Background(Surface))))
		}, func(o Option, on func() bool) {
			if o.Content != nil {
				o.Content()
			} else {
				optionText(o.Label)
			}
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
// variant for tags on the page rather than on a card. invalid, when given and
// true, frames every tag red.
func TagGroup(label string, options []Option, selected *ui.Signal[[]string], multiple, surface bool, invalid ...bool) ui.Element {
	g := ui.Row().Style(s.Wrap(true), s.Gap(Space1_5), s.Align(s.Center)).Role(ui.RoleList).Label(label).Multiselectable(multiple)
	mode := pickOne
	if multiple {
		mode = pickMany
	}
	g.Children(func() {
		prev, next := []ui.Key{ui.KeyLeft, ui.KeyUp}, []ui.Key{ui.KeyRight, ui.KeyDown}
		choices(options, selected, mode, prev, next, func(el ui.Element, on func() bool) {
			bg, hover := Default, DefaultHover
			if surface {
				bg, hover = Surface, Default
			}
			el.Style(
				s.PaddingX(Space2), s.PaddingY(Space1), s.Gap(Space1), s.Radius(RadiusField), s.Cursor(s.CursorPointer),
				s.Background(bg), s.Hover(s.Background(hover)),
				s.When(on, s.Background(AccentSoft), s.Hover(s.Background(AccentSoftHover))),
			)
			if len(invalid) > 0 && invalid[0] {
				el.Style(s.BorderWidth(1), s.BorderColor(Danger))
			}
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
