package kit

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FieldOptions is what a Field shows around its control.
type FieldOptions struct {
	Description string
	// Error is the message of an invalid value, "" while it is valid. It
	// shows in place of the description.
	Error    func() string
	Required bool
	// Disabled dims the label and the control, not the text under them, as
	// HeroUI does; may be nil.
	Disabled func() bool
}

// Field is HeroUI's TextField: a label over the control control makes, which
// it names, and a description or an error below. Input and TextArea make the
// usual controls.
func Field(label string, o FieldOptions, control func() ui.Element) ui.Element {
	message := func() string {
		if o.Error == nil {
			return ""
		}
		return o.Error()
	}
	invalid := func() bool { return message() != "" }
	col := ui.Column().Style(s.Gap(Space1), s.Align(s.Stretch))
	col.Children(func() {
		head := ui.Row().Style(s.Gap(Space0_5), s.AlignSelf(s.Start))
		var name ui.Element
		head.Children(func() {
			name = Label(label)
			name.Style(s.When(invalid, s.TextColor(Danger)))
			if o.Required {
				Text("*", TextSm, LineSm, Danger)
			}
		})
		el := control()
		el.LabelledBy(name).Invalid(invalid)
		el.Style(invalidLook(invalid))
		// The ring MyGo draws round a select reached by the keyboard.
		ui.Effect(func() {
			if invalid() {
				el.FocusRingColor(Danger).FocusRingOffset(0)
			} else {
				el.FocusRingColor(s.Color{}).FocusRingOffset(2)
			}
		})
		if o.Disabled != nil {
			el.Disabled(o.Disabled)
			name.Style(s.When(o.Disabled, s.Opacity(.5)))
		}
		ui.Show(invalid, func() {
			e := ui.Text(message).Style(s.FontSize(TextXS), s.FixedLineHeight(LineXS), s.TextColor(Danger), s.PaddingX(Space1))
			el.ErrorMessage(e)
		}, func() {
			if o.Description != "" {
				el.DescribedBy(Description(o.Description))
			}
		})
	})
	return col
}

// invalidLook is HeroUI's outline of a field while invalid holds, thicker while
// the focus is in it. It is no s.Invalid, which a group never shows: MyGo
// hands a group's invalidity to the input inside.
func invalidLook(invalid func() bool) s.Attr {
	ring := s.Shadow(s.BoxShadow{Spread: 2, Color: Danger})
	return s.When(invalid, s.Shadow(InvalidShadow), s.FocusWithin(ring), s.Focused(ring))
}

// GroupElement is a frame around an input, as NumberField's. Give a Field its
// Element.
type GroupElement struct{ ui.Element }

// Invalid marks the input inside invalid and outlines the frame.
func (g GroupElement) Invalid(invalid func() bool) GroupElement {
	g.Element.Invalid(invalid)
	g.Style(invalidLook(invalid))
	return g
}

// Label is HeroUI's label.
func Label(text string) ui.Element {
	return Text(text, TextSm, LineSm, Foreground).Style(s.FontWeight(s.Medium))
}

// Description is HeroUI's help text under a control.
func Description(text string) ui.Element { return Text(text, TextXS, LineXS, Muted) }

// ErrorText is HeroUI's ErrorMessage, for an error of no single field.
func ErrorText(text string) ui.Element { return Text(text, TextXS, LineXS, Danger) }

// Input is HeroUI's input. secondary is the filled variant used on cards and
// in dialogs.
func Input(value *ui.Signal[string], secondary bool) *ui.TextInputElement {
	in := ui.TextInputBase(value)
	in.Style(s.Height(36), s.SingleLine(true))
	inputLook(in.Element, secondary)
	submits(in)
	return in
}

// TextArea is HeroUI's textarea, rows lines high.
func TextArea(value *ui.Signal[string], rows int, secondary bool) *ui.TextAreaElement {
	in := ui.TextAreaBase(value)
	in.Style(s.Height(float32(rows*LineSm+Space4)), s.MinHeight(38))
	inputLook(in.Element, secondary)
	return in
}

func inputLook(el ui.Element, secondary bool) {
	el.FocusRing(false).Style(
		s.PaddingX(Space3), s.PaddingY(Space2), s.Radius(RadiusField), s.FontSize(TextSm), s.FixedLineHeight(LineSm),
		s.TextColor(Foreground), s.PlaceholderColor(Muted), s.MinWidth(s.Px(0)), faded,
	)
	if secondary {
		el.Style(s.Background(Default), s.Hover(s.Background(DefaultHover)),
			s.Focused(s.Background(Default), s.Shadow(s.BoxShadow{Spread: 2, Color: Accent})))
		return
	}
	el.Style(s.Background(Surface), s.Shadow(SurfaceShadow), s.Hover(s.Background(FieldHover)),
		s.Focused(s.Background(Surface), s.Shadow(FocusShadow)))
}

// Form is a column of fieldsets, which form.css sets 16px apart. submit, when
// given, runs for Enter in a one-line input, a check box or a switch of the
// kit inside it, as a browser submits a form; give the submit button the same
// function. A browser holds Enter back while that button is disabled, so
// submit has to return then.
func Form(body func(), submit ...func()) ui.Element {
	f := ui.Column().Style(s.Gap(Space4), s.Align(s.Stretch))
	f.Children(body)
	if len(submit) > 0 {
		entry := &form{f, submit[0]}
		forms = append(forms, entry)
		ui.OnCleanup(func() { forms = slices.DeleteFunc(forms, func(other *form) bool { return other == entry }) })
	}
	return f
}

type form struct {
	el     ui.Element
	submit func()
}

// forms are those showing, which a control finds its own in: MyGo has no
// context to hand down, and an OnKey on the form would take the Enter of its
// buttons too.
//
// shortcut: for one window, whose views run on one thread; key it by window
// once the app has two.
var forms []*form

// submitForm submits the form with the focus in it, and reports whether there
// was one.
func submitForm() bool {
	for _, f := range forms {
		if f.el.FocusWithin() {
			f.submit()
			return true
		}
	}
	return false
}

// submits has Enter in a one-line input submit the form around it.
func submits(in *ui.TextInputElement) {
	in.OnKey(func(k ui.KeyEvent) bool { return k.Key == ui.KeyEnter && k.Mods == 0 && submitForm() })
}

// Fieldset is HeroUI's Fieldset: an optional legend over a group of fields
// 16px apart, then an optional row of actions.
func Fieldset(legend string, fields, actions func()) ui.Element {
	set := ui.Column().Style(s.Gap(Space6), s.Align(s.Stretch), s.MinWidth(s.Px(0))).Role(ui.RoleGroup)
	set.Children(func() {
		// A browser's legend sits against what follows it: the fieldset's gap
		// does not reach it.
		ui.Column().Style(s.Align(s.Stretch)).Children(func() {
			if legend != "" {
				set.LabelledBy(Text(legend, TextBase, LineBase, Foreground).Style(s.FontWeight(s.Medium)))
			}
			ui.Column().Style(s.Gap(Space4), s.Align(s.Stretch)).Children(fields)
		})
		if actions != nil {
			ui.Row().Style(s.Gap(Space2), s.Align(s.Center), s.PaddingTop(Space1)).Children(actions)
		}
	})
	return set
}
