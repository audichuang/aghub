package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ChipLook is the variant of a StatusChip.
type ChipLook int

const (
	ChipSecondary ChipLook = iota // HeroUI's default: colored text on default
	ChipSoft
	ChipTertiary // text alone
	ChipSolid    // HeroUI's "primary"
)

// StatusChip is HeroUI's small chip in a status color.
func StatusChip(label string, status Status, look ChipLook) ui.Element {
	bg, fg := Default, status.text()
	switch look {
	case ChipSoft:
		bg = status.soft()
	case ChipTertiary:
		bg = s.Transparent
	case ChipSolid:
		bg = [...]s.Color{Default, Accent, Success, Warning, Danger}[status]
		fg = [...]s.Color{DefaultForeground, AccentForeground, OnStatus, OnStatus, DangerForeground}[status]
	}
	if status == StatusDefault {
		fg = DefaultForeground
	}
	c := Chip(bg, 20)
	c.Children(func() {
		Line(label, TextXS, LineSm, fg).Style(s.FontWeight(s.Medium), s.PaddingX(Space0_5))
	})
	return c
}

// AvatarSize is HeroUI's sm, md or lg.
const (
	AvatarSm = 32
	AvatarMd = 40
	AvatarLg = 48
)

// Avatar is HeroUI's Avatar.Fallback in a circle: name's initials, or whatever
// text is given. accent is the soft accent variant.
func Avatar(name, text string, size float32, accent bool) ui.Element {
	bg, fg := Default, DefaultForeground
	if accent {
		bg, fg = AccentSoft, AccentSoftForeground
	}
	font, line := float32(TextXS), float32(LineXS)
	switch size {
	case AvatarMd:
		font, line = TextSm, LineSm
	case AvatarLg:
		font, line = TextBase, LineBase
	}
	a := ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(size/2), s.Background(bg), s.Align(s.Center), s.Justify(s.Center),
		s.NoShrink(true),
	).Role(ui.RoleImage).Label(name)
	a.Children(func() { Line(text, font, line, fg).Style(s.FontWeight(s.Medium)) })
	return a
}

// AvatarImage is HeroUI's Avatar.Image in a circle: the picture src gives,
// stretched over the background that shows until it comes. fallback draws
// meanwhile, as the initials; it may be nil.
func AvatarImage(name string, size float32, src func() ui.ImageSource, fallback func()) ui.Element {
	a := ui.Box().Style(
		s.Width(size), s.Height(size), s.Radius(size/2), s.Background(Default), s.Align(s.Center), s.Justify(s.Center),
		s.NoShrink(true), s.Overflow(s.Clip),
	).Role(ui.RoleImage).Label(name)
	if fallback == nil {
		fallback = func() {}
	}
	a.Children(func() {
		ui.Show(func() bool { return src() != nil }, func() {
			ui.Image(src).Fit(ui.FillBox).Style(s.Width(size), s.Height(size)).AccessHidden(true)
		}, fallback)
	})
	return a
}

// Logo is the 16 DIP mark of an inference provider beside its name: the
// picture src gives, nothing until it comes, with its colors inverted in dark
// as the app's dark:invert has them. The name says it, so it has none.
//
// shortcut: a bitmap keeps its colors in dark; every logo the app has is an
// SVG.
func Logo(src func() ui.ImageSource) ui.Element {
	const size = Space4
	c := ui.Current()
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).AccessHidden(true)
	box.Children(func() {
		ui.Image(func() ui.ImageSource {
			svg, ok := src().(*ui.SVG)
			if !ok || !c.Theme().Dark {
				return src()
			}
			// Drawn large enough for a zoomed window on a 2x screen.
			img := svg.Image(size*4, size*4, nil)
			for i := 0; i < len(img.Pix); i += 4 {
				for j := range 3 { // premultiplied, so the inverse is of the alpha
					img.Pix[i+j] = img.Pix[i+3] - img.Pix[i+j]
				}
			}
			return ui.NewBitmap(img)
		}).Style(s.Width(size), s.Height(size))
	})
	return box
}

// HSeparator is HeroUI's horizontal Separator.
func HSeparator() ui.Element {
	return ui.Box().Style(s.Height(1), s.AlignSelf(s.Stretch), s.NoShrink(true), s.Background(Separator)).Role(ui.RoleSeparator)
}

// VSeparator is HeroUI's vertical Separator, as high as its row.
func VSeparator() ui.Element {
	return ui.Box().Style(s.Width(1), s.AlignSelf(s.Stretch), s.NoShrink(true), s.Background(Separator)).Role(ui.RoleSeparator)
}

// NoticeOptions describe a Notice.
type NoticeOptions struct {
	Status             Status
	Title, Description string
	// Action shows under the text, Trailing at the end of the box; both may
	// be nil.
	Action, Trailing func()
}

// Notice is HeroUI's Alert: a status icon beside a title and a description.
func Notice(o NoticeOptions) ui.Element {
	box := ui.Row().Style(
		s.Padding(Space3, Space4), s.Gap(Space4), s.Align(s.Start), s.Radius(RadiusCard), s.Background(Surface),
		s.Shadow(SurfaceShadow), s.NoShrink(true),
	).Role(ui.RoleAlert)
	box.Children(func() {
		color := o.Status.text()
		ui.Box().Style(s.Padding(Space1), s.NoShrink(true)).Children(func() { Icon(o.Status.icon(), Space4, color) })
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Start)).Children(func() {
			if o.Title != "" {
				box.Label(o.Title)
				Line(o.Title, TextSm, LineBase, color).Style(s.FontWeight(s.Medium))
			}
			if o.Description != "" {
				Text(o.Description, TextSm, LineSm, Muted)
			}
			if o.Action != nil {
				ui.Row().Style(s.PaddingTop(Space3), s.Gap(Space2)).Children(o.Action)
			}
		})
		if o.Trailing != nil {
			o.Trailing()
		}
	})
	return box
}

// Empty is components/ui/empty.tsx: a dashed box centered on what there is
// nothing of. media is an icon name, "" for none; actions may be nil.
func Empty(media, title, description string, actions func()) ui.Element {
	box := ui.Column().Style(
		s.Padding(Space12), s.Gap(Space6), s.Align(s.Center), s.Justify(s.Center), s.Radius(Radius),
		s.BorderWidth(1), s.BorderColor(Border), s.BorderStyle(s.Dashed),
	)
	box.Children(func() {
		ui.Column().Style(s.Gap(Space2), s.Align(s.Center), s.MaxWidth(384)).Children(func() {
			if media != "" {
				ui.Box().Style(
					s.Width(Space10), s.Height(Space10), s.Radius(Radius), s.Background(SurfaceSecondary),
					s.Align(s.Center), s.Justify(s.Center), s.MarginBottom(Space2),
				).Children(func() { Icon(media, Space6, Foreground) })
			}
			Line(title, TextLg, LineLg, Foreground).Style(s.FontWeight(s.Medium), s.LetterSpacing(-.45))
			if description != "" {
				Text(description, TextSm, 22.75, Muted).Style(s.TextAlign(s.Center))
			}
		})
		if actions != nil {
			actions()
		}
	})
	return box
}

// ErrorLabels are the texts of an ErrorState.
type ErrorLabels struct{ Title, Description, Retry, Details string }

// ErrorState is components/ui/error-boundary.tsx: what failed, a button to try
// again and the error's message folded away.
func ErrorState(labels ErrorLabels, message string, retry func()) ui.Element {
	open := ui.NewSignal(false)
	wrap := ui.Column().Style(s.Padding(Space6), s.Align(s.Stretch), s.Justify(s.Center)).Role(ui.RoleAlert).Label(labels.Title)
	wrap.Children(func() {
		Empty("", labels.Title, labels.Description, func() {
			Button(Outline, ButtonSm, "", labels.Retry, retry)
			// React's "w-full max-w-md" box, which the card centers: a stretched
			// column with a maximum width would stay at its start here.
			ui.Row().Style(s.MarginTop(Space2), s.AlignSelf(s.Stretch), s.Justify(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.MaxWidth(448), s.Align(s.Start)).Children(func() {
					fold := ui.CollapsibleBase(open)
					// The browser stands this small line at the foot of a 24px one.
					fold.Trigger.Style(s.Cursor(s.CursorPointer), s.Margin(Space1_5, 0, Space0_5, 0)).Label(labels.Details)
					fold.Trigger.Children(func() { Line(labels.Details, TextXS, LineXS, Muted) })
					fold.Panel(func(panel ui.Element) {
						panel.Style(s.PaddingTop(Space1))
						Text(message, TextXS, LineXS, Muted).Style(s.Font("monospace"))
					})
				})
			})
		})
	})
	return wrap
}

// Column is one column of a Table.
type Column struct {
	Title string
	// Width is the column's; 0 shares the room left.
	Width float32
	// End lines the column up at its end, and HideTitle keeps the title for
	// assistive technology alone, as a column of buttons.
	End, HideTitle bool
}

func (col Column) style(el ui.Element) {
	if col.Width > 0 {
		el.Style(s.Width(col.Width), s.NoShrink(true))
	} else {
		el.Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)))
	}
	if col.End {
		el.Style(s.Align(s.End))
	}
}

// Table is HeroUI's Table: a header over a card of rows. cell makes the content
// of an item's column, and empty what shows in place of the rows while there
// are none.
//
// shortcut: Tab walks the buttons of the rows; React Aria's grid moves among
// rows and cells with the arrows.
func Table[T any, K comparable, V ui.ListValue[T]](label string, columns []Column, items V, key func(T) K, cell func(item T, col int), empty ...func()) ui.Element {
	table := ui.Column().Style(
		s.Padding(0, Space1, Space1, Space1), s.Radius(20), s.Background(SurfaceSecondary), s.Align(s.Stretch),
	).Role(ui.RoleTable).Label(label)
	table.Children(func() {
		ui.Row().Style(s.Height(36), s.Align(s.Center)).Role(ui.RoleRow).Children(func() {
			for i, col := range columns {
				head := ui.Column().Style(s.PaddingX(Space4), s.Justify(s.Center), s.Height(Space4)).Role(ui.RoleColumnHeader).Label(col.Title)
				col.style(head)
				if i < len(columns)-1 {
					head.Style(s.BorderWidth(0, 1, 0, 0), s.BorderColor(Separator))
				}
				head.Children(func() {
					if !col.HideTitle {
						Line(col.Title, TextXS, LineXS, Muted).Style(s.FontWeight(s.Medium))
					}
				})
			}
		})
		rows := ui.NewSignal(0).OwnedWrite() // counted as they come and go
		ui.Column().Style(
			s.When(func() bool { return rows.Get() > 0 }, s.Background(Surface)),
			s.Radius(RadiusItem), s.Align(s.Stretch), s.Overflow(s.Clip),
		).Children(func() {
			ui.For(items, key, func(item T) {
				rows.Set(rows.Peek() + 1)
				ui.OnCleanup(func() { rows.Set(rows.Peek() - 1) })
				row := ui.Row().Style(
					s.MinHeight(45), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(Separator), s.Hover(s.Background(Default.Alpha(.3))),
				).Role(ui.RoleRow)
				row.Children(func() {
					for i, col := range columns {
						td := ui.Column().Style(s.Padding(Space3, Space4), s.Align(s.Start)).Role(ui.RoleCell)
						col.style(td)
						td.Children(func() { cell(item, i) })
					}
				})
			})
			if len(empty) > 0 {
				ui.Show(func() bool { return rows.Get() == 0 }, empty[0])
			}
		})
	})
	return table
}
