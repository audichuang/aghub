package kit

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// MenuItem is one row of a Dropdown: an item, or with Header or Separator
// set, what divides them.
type MenuItem struct {
	Label, Icon string
	// Danger shows it red, as a delete.
	Danger, Disabled bool
	OnClick          func()

	// Header titles the section of the items after it, up to the next
	// Separator or Header. Icon, when set, gives it the unified add menu's
	// look: an icon and the title in capitals.
	Header    string
	Separator bool
	// Checked, when set, makes the item one choice of its section, marked
	// while it returns true.
	Checked func() bool
	// Leading draws before the label, as a connection's status dot.
	Leading func()
	// Description is muted text after the label.
	Description string
	// Indent sets the item in under a header with an icon, in regular weight.
	Indent bool
}

// Dropdown makes trigger, a button that keeps its look, open HeroUI's dropdown
// menu at its end, 220 DIPs wide at least or minWidth.
func Dropdown(trigger ui.Element, items []MenuItem, minWidth ...float32) {
	menu := trigger.MenuBase(ui.NewSignal(false))
	width := float32(220)
	if len(minWidth) > 0 {
		width = minWidth[0]
	}
	menu.Popup(func(panel ui.Element) {
		popoverLook(panel)
		panel.Style(s.MinWidth(width), s.Gap(Space0_5))
		for i := 0; i < len(items); i++ {
			switch item := items[i]; {
			case item.Separator:
				menu.Separator().Style(s.Height(1), s.Margin(0, Space1_5), s.Background(Separator))
			case item.Header != "":
				end := i + 1
				for end < len(items) && !items[end].Separator && items[end].Header == "" {
					end++
				}
				// A section's items have no gap between them.
				ui.Column().Role(ui.RoleGroup).Label(item.Header).Style(s.Align(s.Stretch)).Children(func() {
					menuHeader(item)
					for _, child := range items[i+1 : end] {
						menuRow(menu, child)
					}
				})
				i = end - 1
			default:
				menuRow(menu, item)
			}
		}
	}, ui.Placement{Align: s.End, Offset: 8, EdgeMargin: 12})
}

func menuHeader(item MenuItem) {
	row := ui.Row().Style(s.Padding(Space1_5, Space2, Space1, Space2), s.Align(s.Center))
	row.Children(func() {
		if item.Icon == "" {
			Line(item.Header, TextXS, LineXS, Muted).Style(s.FontWeight(s.Medium))
			return
		}
		ui.Row().Style(s.Padding(Space1_5, Space2), s.Gap(Space2), s.Align(s.Center)).Children(func() {
			Icon(item.Icon, Space4, Muted)
			Line(strings.ToUpper(item.Header), TextXS, LineXS, Muted).Style(s.FontWeight(s.Medium), s.LetterSpacing(.6))
		})
	})
}

func menuRow(menu *ui.MenuParts, item MenuItem) {
	fg, mark, weight := Foreground, Muted, s.Medium
	if item.Danger {
		fg, mark = Danger, Danger
	}
	if item.Indent {
		mark, weight = fg, s.Regular
	}
	row := menu.Item().Label(item.Label)
	optionLook(row)
	row.Style(s.PaddingX(Space2_5), s.Focused(s.Background(Default))).Disabled(item.Disabled)
	if item.Checked != nil {
		row.Role(ui.RoleMenuItemRadio).Checked(item.Checked).Style(s.PaddingLeft(28))
	}
	if item.OnClick != nil {
		row.OnClick(item.OnClick)
	}
	// React Aria keeps Tab inside the menu; MyGo's closes on it.
	row.OnKey(func(k ui.KeyEvent) bool { return k.Key == ui.KeyTab })
	row.Children(func() {
		if item.Checked != nil {
			ui.Show(item.Checked, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(Space2), s.Top(13), s.Padding(0, 3)).Children(func() {
					Icon("Check", 10, Muted)
				})
			})
		}
		if item.Leading != nil {
			item.Leading()
		}
		content := ui.Row().Style(s.Grow(1), s.MinWidth(s.Px(0)), s.Align(s.Center), s.Gap(Space3))
		if item.Indent {
			content.Style(s.Gap(Space2), s.PaddingLeft(Space6))
		}
		content.Children(func() {
			if item.Icon != "" {
				Icon(item.Icon, Space4, mark)
			}
			// The app's Label and Description are inline, so they share a line.
			ui.Row().Style(s.Grow(1), s.MinWidth(s.Px(0)), s.Align(s.Baseline)).Children(func() {
				Line(item.Label, TextSm, LineSm, fg).Style(s.FontWeight(weight))
				if item.Description != "" {
					Line(item.Description, TextXS, LineXS, Muted)
				}
			})
		})
	})
}

// DialogWidth is HeroUI's default (sm:max-w-md).
const DialogWidth = 448

// Appearing and going, as HeroUI's dialogs: from 105%, to 95%.
var dialogMotion = s.Of(
	ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 250 * time.Millisecond}, ExitDuration: 100 * time.Millisecond}),
	s.Enter(s.Opacity(0), s.Scale(1.05)),
	s.Exit(s.Opacity(0), s.Scale(.95)),
)

// dialogPanel styles the box of a dialog. Focusable and no stop of Tab, it is
// the first thing inside to take the focus as the dialog opens, as with React
// Aria.
func dialogPanel(panel ui.Element, width float32, title string) {
	if width == 0 {
		width = DialogWidth
	}
	panel.Label(title).TabStop(false).FocusRing(false).Style(
		s.Width(width), s.MaxHeight(s.Percent(86)), s.Padding(Space6), s.Radius(RadiusCard), s.Background(Overlay),
		s.Shadow(OverlayShadow), s.Align(s.Stretch), s.Gap(0), s.BorderWidth(0), dialogMotion,
	)
}

func heading(text string) ui.Element {
	return ui.Text(text).Role(ui.RoleHeading).Level(2).Style(
		s.FontSize(TextBase), s.FixedLineHeight(LineBase), s.FontWeight(s.Medium), s.TextColor(Foreground),
	)
}

// closeAt puts a dialog's close button in the corner.
func closeAt(label string, click func()) {
	CloseButton(label, click).Style(s.Position(s.Absolute), s.Top(Space4), s.Right(Space4))
}

// dialogBody and dialogFooter are the Modal.Body and Modal.Footer of both
// dialogs.
func dialogBody(body func()) ui.Element {
	el := ui.Column().Style(s.PaddingTop(Space2), s.MinHeight(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Scroll),
		s.TextColor(Muted), s.FontSize(TextSm), s.FixedLineHeight(LineSm))
	el.Children(body)
	return el
}

func dialogFooter(footer func()) {
	ui.Row().Style(s.PaddingTop(Space5), s.Gap(Space2), s.Justify(s.End), s.Align(s.Center), s.NoShrink(true)).Children(footer)
}

// ModalOptions describe a Modal.
type ModalOptions struct {
	Title string
	// Width is DialogWidth when 0.
	Width float32
	// Close names the X in the corner; "" leaves it out.
	Close string
}

// Modal is HeroUI's Modal, shown while open is true. Escape, the X and a
// press outside set open to false; an app that must keep it, as while saving,
// sets it back to true. The focus is trapped inside, and goes back where it
// was. footer may be nil.
func Modal(open *ui.Signal[bool], o ModalOptions, body, footer func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(Backdrop))
		dialogPanel(panel, o.Width, o.Title)
		panel.Children(func() {
			if o.Close != "" {
				closeAt(o.Close, func() { open.Set(false) })
			}
			if o.Title != "" {
				heading(o.Title)
			}
			dialogBody(body)
			if footer != nil {
				dialogFooter(footer)
			}
		})
	})
}

// AlertOptions describe an AlertDialog.
type AlertOptions struct {
	Title, Body string
	// Width is DialogWidth when 0.
	Width float32
	// Danger shows the warning circle over the title and a red Confirm.
	Danger bool
	// Circle is the status of the circle when it is not Danger's, as over the
	// plain Confirm of the plugin dialogs; StatusDefault for none.
	Circle                 Status
	Cancel, Confirm, Close string
	OnConfirm              func()
	// Disabled keeps Confirm from being pressed while it returns true; may be
	// nil.
	Disabled func() bool
	// Pending is true while the confirmed action runs: Confirm spins, and
	// the dialog keeps itself open.
	Pending func() bool
}

// AlertDialog is HeroUI's AlertDialog, shown while open is true. As there,
// neither Escape nor a press outside closes it. Confirm leaves it open; the
// app closes it when the action is done.
func AlertDialog(open *ui.Signal[bool], o AlertOptions) {
	pending := func() bool { return o.Pending != nil && o.Pending() }
	cancel := func() {
		if !pending() {
			open.Set(false)
		}
	}
	// ui.DialogBase would close on Escape and a press outside.
	ui.Show(open.Get, func() {
		ui.Overlay(func() {
			back := ui.Column().Style(
				s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center), s.Background(Backdrop),
				ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 150 * time.Millisecond}}),
				s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
			).Modal()
			back.Children(func() {
				panel := ui.Column().Role(ui.RoleAlertDialog)
				dialogPanel(panel, o.Width, o.Title)
				panel.Children(func() {
					if o.Close != "" {
						closeAt(o.Close, cancel)
					}
					circle := o.Circle
					if o.Danger {
						circle = StatusDanger
					}
					if circle != StatusDefault {
						ui.Box().Style(
							s.Width(Space10), s.Height(Space10), s.Radius(RadiusCard), s.Background(circle.soft()),
							s.Align(s.Center), s.Justify(s.Center), s.AlignSelf(s.Start), s.MarginBottom(Space3),
						).Children(func() { Icon(circle.icon(), Space5, circle.text()) })
					}
					heading(o.Title)
					// The 3px the body keeps for focus rings, which the Modal's
					// callers replace with a padding of their own.
					dialogBody(func() { ui.Text(o.Body) }).Style(s.Padding(Space2+3, 0, 3, 0))
					dialogFooter(func() {
						Button(Tertiary, ButtonMd, "", o.Cancel, cancel).Disabled(pending)
						v := Primary
						if o.Danger {
							v = Destructive
						}
						confirm := PendingButton(v, ButtonMd, "", o.Confirm, pending, o.OnConfirm)
						if o.Disabled != nil {
							confirm.Disabled(o.Disabled)
						}
					})
				})
			})
		})
	})
}

// Status is the color of an Alert, a Chip or a toast.
type Status int

const (
	StatusDefault Status = iota
	StatusAccent
	StatusSuccess
	StatusWarning
	StatusDanger
)

// text is the status's color on a soft or a plain background.
func (st Status) text() s.Color {
	switch st {
	case StatusAccent:
		return AccentSoftForeground
	case StatusSuccess:
		return SuccessSoftForeground
	case StatusWarning:
		return WarningSoftForeground
	case StatusDanger:
		return DangerSoftForeground
	}
	return Foreground
}

// soft is the status's pale background.
func (st Status) soft() s.Color {
	return [...]s.Color{DefaultSoft, AccentSoft, SuccessSoft, WarningSoft, DangerSoft}[st]
}

func (st Status) icon() string {
	switch st {
	case StatusSuccess:
		return "Success"
	case StatusWarning:
		return "Warning"
	case StatusDanger:
		return "Danger"
	}
	return "Info"
}

// ToastOptions describe a toast as HeroUI's toast() options do.
type ToastOptions struct {
	Status Status
	Title  string
	// Description is muted text under the title; "\n" starts a new line.
	Description string
	// Action labels a button running OnAction, which closes the toast.
	// ActionVariant is its look, HeroUI's primary unless said otherwise.
	Action        string
	OnAction      func()
	ActionVariant Variant
	// Persist keeps the toast until closed, the app's timeout: 0.
	Persist bool
}

// Toast shows message near the bottom right for four seconds: HeroUI's
// toast.info is StatusAccent, toast.success StatusSuccess and so on. The
// window's view must call Toasts.
func Toast(c *ui.Context, status Status, message string) string {
	return ShowToast(c, ToastOptions{Status: status, Title: message})
}

// ShowToast is Toast with more than a message.
func ShowToast(c *ui.Context, o ToastOptions) string {
	t := ui.Toast{
		Title: o.Title, Description: o.Description, Action: o.Action, OnAction: o.OnAction,
		// ui.Toast has no member of its own for the two, so Type carries them.
		Type: fmt.Sprintf("%d %d", o.Status, o.ActionVariant),
	}
	if o.Persist {
		t.Timeout = -1
	}
	return c.AddToast(t)
}

// Toasts places HeroUI's toasts, the newest in front of the older ones, which
// peek out above it, cut to its height; close names each one's X.
func Toasts(close string) {
	type shown struct {
		id   string
		size ui.Reader[ui.Size]
	}
	// The toasts showing, oldest first, from which each knows how deep it is.
	live := ui.NewSignalFunc[[]shown](nil, nil).OwnedWrite()
	ui.ToastViewportBase(func(v ui.Element) {
		v.Style(s.Position(s.Absolute), s.Right(Space4), s.Bottom(Space4), s.Width(460))
	}, func(t ui.ToastParts) {
		var status Status
		var variant Variant
		// A toast of ui's own has no Type to read: it stays plain.
		_, _ = fmt.Sscan(t.Type, &status, &variant)
		color := status.text()
		id := t.ID
		// A toast changed under its ID is made anew before the old one goes.
		same := func(other shown) bool { return other.id == id }
		me := shown{id, t.Root.Size()}
		live.Set(append(slices.DeleteFunc(slices.Clone(live.Peek()), same), me))
		ui.OnCleanup(func() {
			live.Set(slices.DeleteFunc(slices.Clone(live.Peek()), func(other shown) bool { return other == me }))
		})
		depth := func() int {
			list := live.Get()
			return max(0, len(list)-1-slices.IndexFunc(list, same))
		}
		// behind is the height of the front toast, for those behind it.
		behind := func(otherwise float32) float32 {
			if list := live.Get(); depth() > 0 {
				return list[len(list)-1].size.Get().Height
			}
			return otherwise
		}
		t.Root.Group()
		t.Root.Style(
			s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0),
			s.Padding(Space3, Space4), s.Radius(RadiusCard), s.Background(Surface), s.BorderWidth(0), s.Shadow(OverlayShadow),
			s.Y(func() float32 { return float32(-12 * depth()) }),
			s.Scale(func() float32 { return 1 - .055*float32(depth()) }),
			ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 350 * time.Millisecond}}),
			s.Enter(s.Opacity(0), s.Y(48)), s.Exit(s.Opacity(0)),
			s.MinHeight(func() float32 { return behind(0) }), s.MaxHeight(func() float32 { return behind(10000) }),
		)
		// A message alone sits level with its icon; with more under it, all
		// three columns start at the top.
		align := s.Align(s.Center)
		if t.Description != "" || t.Action != "" {
			align = s.Align(s.Start)
		}
		ui.Row().Style(s.Gap(Space1_5), align, s.Overflow(s.Clip), s.MinHeight(s.Px(0)), s.Shrink(1), s.Opacity(func() float32 {
			if depth() > 0 {
				return 0
			}
			return 1
		})).Children(func() {
			ui.Box().Style(s.Padding(Space1), s.NoShrink(true)).Children(func() { Icon(status.icon(), Space4, color) })
			ui.Column().Style(s.Grow(1), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
				ui.Text(t.Title).Style(s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.FontWeight(s.Medium), s.TextColor(color))
				if t.Description != "" {
					ui.Text(t.Description).Style(s.FontSize(TextSm), s.FixedLineHeight(LineSm), s.TextColor(Muted))
				}
			})
			if t.Action != "" {
				bg, hover, _ := variant.colors()
				t.ActionButton().Style(
					s.Height(ButtonMd), s.PaddingX(Space4), s.Gap(Space2), s.Radius(RadiusCard), s.NoShrink(true), s.Align(s.Center),
					s.Justify(s.Center), s.Background(bg), s.Hover(s.Background(hover)), s.Pressed(s.Scale(.97)), s.Cursor(s.CursorPointer),
				).Children(func() { buttonContent(variant, ButtonMd, 0, "", t.Action) })
			}
		})
		x := t.CloseButton()
		x.Label(close).Style(
			s.Position(s.Absolute), s.Top(-Space1), s.Right(-Space1), s.Width(Space5), s.Height(Space5), s.Radius(10),
			s.Align(s.Center), s.Justify(s.Center), s.Background(Overlay), s.BorderWidth(1), s.BorderColor(Border),
			s.Opacity(0), s.GroupHover(s.Opacity(1)), s.FocusVisible(s.Opacity(1)),
		)
		x.Children(func() { Icon("Close", Space3, Muted) })
	})
}
