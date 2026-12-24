package kit

import (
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
		// Invalid outranks the input's own focus ring, so it says both.
		// A state takes constants alone, so the thicker ring while focused is
		// painted.
		el.Style(s.Invalid(s.Shadow(InvalidShadow))).FocusRingColor(Danger).FocusRingOffset(0)
		el.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if invalid() && el.Focused() {
				p.FocusRing(r, RadiusField)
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
		s.TextColor(Foreground), s.PlaceholderColor(Muted), s.MinWidth(s.Px(0)),
	)
	if secondary {
		el.Style(s.Background(Default), s.Hover(s.Background(DefaultHover)),
			s.Focused(s.Background(Default), s.Shadow(s.BoxShadow{Spread: 2, Color: Accent})))
		return
	}
	el.Style(s.Background(Surface), s.Shadow(SurfaceShadow), s.Hover(s.Background(FieldHover)),
		s.Focused(s.Background(Surface), s.Shadow(FocusShadow)))
}

// Form is a column of fieldsets, which form.css sets 16px apart.
func Form(body func()) ui.Element {
	f := ui.Column().Style(s.Gap(Space4), s.Align(s.Stretch))
	f.Children(body)
	return f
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
