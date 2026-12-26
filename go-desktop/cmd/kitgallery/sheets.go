package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// at places what fn makes, w wide or as wide as it is when w is 0.
func at(x, y, w float32, fn func()) {
	box := ui.Column().Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Align(s.Start))
	if w > 0 {
		box.Style(s.Width(w), s.Align(s.Stretch))
	}
	box.Children(fn)
}

// window wraps a sheet as the app's window does.
func window(fn func()) func() {
	return func() {
		c := ui.Current()
		kit.Themes(c)
		c.Root().Style(s.Background(kit.Background), s.TextColor(kit.Foreground))
		fn()
	}
}

var agents = []string{"Claude Code", "Codex", "Cursor"}

func options(names ...string) []kit.Option {
	out := make([]kit.Option, len(names))
	for i, n := range names {
		out[i] = kit.Option{ID: n, Label: n}
	}
	return out
}

func sheets() []sheet {
	var all []sheet
	add := func(name string, view func(), open func(*ui.Tester) error, states ...forced) {
		all = append(all, sheet{name: name, view: window(view), open: open, forced: states})
	}
	buttonStates := []forced{}
	for _, v := range buttonVariants {
		buttonStates = append(buttonStates, forced{how: hover, name: v.name, nth: 1}, forced{how: press, name: v.name, nth: 2},
			forced{how: focus, name: v.name, nth: 3})
	}
	buttonStates = append(buttonStates, forced{how: hover, name: "Remove", nth: 1}, forced{how: focus, name: "Delete", nth: 1},
		forced{how: hover, name: "Dismiss", nth: 1})
	add("buttons", buttons, nil, buttonStates...)
	add("fields", fields, nil,
		forced{how: focus, name: "Name", nth: 2},
		forced{how: hover, name: "Name", nth: 3},
		forced{how: focus, name: "Name", nth: 5},
		forced{how: focus, name: "Name", nth: 7},
		// The ring is the group's, round the icon and the clear button.
		forced{how: focus, name: "Search skills", nth: 2, margin: 44},
	)
	add("choices", choiceStates, nil,
		forced{how: hover, name: "Include", nth: 3},
		forced{how: focus, name: "Include", nth: 4},
		forced{how: hover, name: "switch", nth: 2},
		forced{how: focus, name: "switch", nth: 3},
		forced{how: focus, name: "Light", nth: 1, keys: []ui.Key{ui.KeyRight}},
	)
	add("selects", selects, nil,
		forced{how: hover, name: "Agent", nth: 2},
		forced{how: focus, name: "Agent", nth: 3},
		forced{how: hover, name: "Codex", nth: 2},
	)
	add("tabs", tabsAndTable, nil,
		forced{how: hover, name: "Integrations", nth: 1},
		forced{how: focus, name: "Agents", nth: 2},
	)
	add("display", display, nil)
	add("alerts", alerts, nil)
	add("form", forms, nil)
	add("disclosure", folds, nil,
		forced{how: hover, name: "Environment", nth: 1},
		forced{how: focus, name: "Environment", nth: 2},
	)
	add("modal", modal, nil)
	add("confirm", confirm(false), nil)
	add("pending", confirm(true), nil)
	add("menu", menu, func(tt *ui.Tester) error { return tt.Click("More") })
	add("select-open", openSelect, func(tt *ui.Tester) error { return tt.Click("Agent") })
	add("tooltip", tip, func(tt *ui.Tester) error { return tt.Hover("Refresh") })
	add("toasts", toasts(
		kit.ToastOptions{Status: kit.StatusSuccess, Title: "Skill installed"},
		kit.ToastOptions{Status: kit.StatusWarning, Title: "One agent was skipped"},
		kit.ToastOptions{Status: kit.StatusDanger, Title: "Failed to delete skill"},
	), nil)
	add("toast", toasts(kit.ToastOptions{Status: kit.StatusSuccess, Title: "Skill installed"}), nil)
	// One at a time: behind the front toast a collapsed stack shows nothing.
	add("toast-action", toasts(kit.ToastOptions{
		Status: kit.StatusSuccess, Title: "Update installed", Description: "Restart to use the new version.",
		Action: "Restart now", ActionVariant: kit.Tertiary, Persist: true,
	}), nil)
	add("toast-lines", toasts(kit.ToastOptions{
		Status: kit.StatusWarning, Title: "2 skills could not be checked",
		Description: "release-checklist: authentication required\ndataviz: network unreachable", Persist: true,
	}), nil)
	add("toast-error", toasts(kit.ToastOptions{
		Status: kit.StatusDanger, Title: "Connection lost", Description: "Switched back to this computer.", Action: "Reconnect",
	}), nil)
	add("patterns", patterns, nil)
	add("extras", extras, nil,
		forced{how: focus, name: "Port", nth: 2, margin: 48},
		forced{how: focus, name: "Port", nth: 5, margin: 48},
		forced{how: hover, name: "API key", nth: 1, margin: 44},
		forced{how: focus, name: "API key", nth: 3, margin: 48},
		forced{how: hover, name: "Generate token", nth: 1},
		forced{how: focus, name: "Generate token", nth: 2},
	)
	add("menu-sections", sectionMenu(connections()), func(tt *ui.Tester) error { return tt.Click("More") })
	add("menu-add", sectionMenu(addMenu()), func(tt *ui.Tester) error { return tt.Click("More") })
	add("select-action", selectAction, func(tt *ui.Tester) error { return tt.Click("Credential") })
	add("accordions", accordions, nil, forced{how: focus, name: "anthropics/skills", nth: 1})
	add("lists", lists, nil,
		forced{how: hover, name: "Codex", nth: 1},
		forced{how: focus, name: "Codex", nth: 3},
	)
	preset := func(loading bool) func() {
		return func() { at(24, 24, 420, func() { presetSelect("none", loading) }) }
	}
	add("select-search", preset(false), openPreset(""))
	add("select-none", preset(false), openPreset("zz"))
	add("select-loading", preset(true), openPreset(""))
	add("select-narrow", narrowSelect, func(tt *ui.Tester) error { return tt.Click("Transport") })
	add("confirm-warning", pluginConfirm, nil)
	return all
}

var buttonVariants = []struct {
	v    kit.Variant
	name string
}{
	{kit.Primary, "Primary"}, {kit.Secondary, "Secondary"}, {kit.Tertiary, "Tertiary"}, {kit.Ghost, "Ghost"},
	{kit.Outline, "Outline"}, {kit.Destructive, "Danger"}, {kit.DangerSoftButton, "Soft"},
}

func buttons() {
	for row, v := range buttonVariants {
		y := float32(24 + row*48)
		for col := range 4 {
			at(float32(24+col*130), y, 0, func() { kit.Button(v.v, kit.ButtonMd, "", v.name, func() {}) })
		}
		at(24+4*130, y, 0, func() { kit.Button(v.v, kit.ButtonMd, "", v.name, func() {}).Disabled(true) })
		at(24+5*130, y, 0, func() {
			kit.PendingButton(v.v, kit.ButtonMd, "", v.name+" pending", func() bool { return true }, nil)
		})
	}
	at(24, 368, 0, func() { kit.Button(kit.Primary, kit.ButtonSm, "", "Small", func() {}) })
	at(154, 368, 0, func() { kit.Button(kit.Primary, kit.ButtonMd, "", "Medium", func() {}) })
	at(284, 368, 0, func() { kit.Button(kit.Primary, kit.ButtonLg, "", "Large", func() {}) })
	at(414, 368, 0, func() { kit.Button(kit.Secondary, kit.ButtonSm, "Plus", "Add pair", func() {}) })
	at(544, 368, 0, func() { kit.Button(kit.Secondary, kit.ButtonMd, "ArrowPath", "Reload", func() {}) })
	at(24, 424, 0, func() { kit.IconOnly(kit.Ghost, kit.ButtonSm, "XMark", "Remove", func() {}) })
	at(72, 424, 0, func() { kit.IconOnly(kit.Ghost, kit.ButtonSm, "XMark", "Remove", func() {}) })
	at(120, 424, 0, func() { kit.IconOnly(kit.Secondary, kit.ButtonMd, "Trash", "Delete", func() {}) })
	at(168, 424, 0, func() { kit.IconOnly(kit.Secondary, kit.ButtonMd, "Trash", "Delete", func() {}) })
	at(216, 424, 0, func() { kit.IconOnly(kit.Tertiary, kit.ButtonLg, "Tag", "Tags", func() {}) })
	at(272, 428, 0, func() { kit.CloseButton("Dismiss", func() {}) })
	at(312, 428, 0, func() { kit.CloseButton("Dismiss", func() {}) })
}

type fieldSpec struct {
	value                                       string
	invalid, disabled, secondary, area, require bool
}

func field(f fieldSpec) {
	o := kit.FieldOptions{Description: "Shown in the list", Required: f.require}
	if f.invalid {
		o.Error = func() string { return "Name is required" }
	}
	if f.disabled {
		o.Disabled = func() bool { return true }
	}
	value := ui.NewSignal(f.value)
	kit.Field("Name", o, func() ui.Element {
		if f.area {
			return kit.TextArea(value, 3, f.secondary).Placeholder("Server name").Element
		}
		return kit.Input(value, f.secondary).Placeholder("Server name").Element
	})
}

func fields() {
	c := func(col int) float32 { return float32(24 + col*272) }
	for i, f := range []fieldSpec{
		{}, {value: "filesystem"}, {value: "filesystem"},
		{require: true}, {invalid: true}, {invalid: true},
		{disabled: true, value: "filesystem"}, {secondary: true}, {secondary: true, value: "filesystem"},
		{area: true, value: "one\ntwo"}, {area: true, secondary: true}, {invalid: true, secondary: true},
	} {
		at(c(i%3), float32(24+i/3*96), 248, func() { field(f) })
	}
	search := func(value string, secondary bool) func() {
		return func() {
			q := ui.NewSignal(value)
			ui.Row().Children(func() {
				if secondary {
					kit.SearchFieldSecondary(q, "Search skills")
				} else {
					kit.SearchField(q, "Search skills")
				}
			})
		}
	}
	at(c(0), 448, 248, search("", false))
	at(c(1), 448, 248, search("doc", false))
	at(c(2), 448, 248, search("doc", false))
	at(c(0), 500, 248, search("", true))
	at(c(1), 500, 248, func() { kit.ErrorText("Keys must be unique") })
}

func choiceStates() {
	c := func(col int) float32 { return float32(24 + col*150) }
	box := func(col int, y float32, on, disabled, secondary bool) {
		at(c(col), y, 0, func() {
			kit.Checkbox(ui.NewSignal(on), "Include", kit.CheckOptions{Secondary: secondary}).Disabled(disabled)
		})
	}
	box(0, 24, false, false, false)
	box(1, 24, true, false, false)
	at(c(2), 24, 0, func() { kit.CheckboxMixed(ui.NewSignal(ui.CheckMixed), "Include", kit.CheckOptions{}) })
	box(3, 24, false, false, false)
	box(4, 24, false, false, false)
	box(0, 60, false, true, false)
	box(1, 60, true, true, false)
	box(2, 60, false, false, true)
	box(3, 60, true, false, true)
	at(c(0), 108, 200, func() {
		kit.CheckboxGroup("Notifications", func() {
			for _, name := range []string{"Mail", "Calendar", "Chat"} {
				kit.Checkbox(ui.NewSignal(name == "Mail"), name, kit.CheckOptions{})
			}
		})
	})
	toggle := func(col int, on, disabled bool) {
		at(c(col), 260, 0, func() { kit.Switch(ui.NewSignal(on), "").Label("switch").Disabled(disabled) })
	}
	toggle(0, false, false)
	toggle(1, true, false)
	toggle(2, false, false)
	toggle(3, true, false)
	toggle(4, false, true)
	toggle(5, true, true)
	at(c(0), 296, 0, func() { kit.Switch(ui.NewSignal(true), "Autostart") })
	themes := []kit.ToggleItem{{Icon: "Sun", Label: "Light"}, {Icon: "Moon", Label: "Dark"}, {Icon: "ComputerDesktop", Label: "System"}}
	at(c(0), 340, 0, func() { kit.ToggleGroup(ui.NewSignal(0), "Theme", themes) })
	at(c(0)+320, 340, 0, func() { kit.ToggleGroup(ui.NewSignal(0), "Theme", themes) })
}

func picker(value string, o kit.SelectOptions) ui.Element {
	o.Placeholder = "Select an agent"
	return kit.SelectBox(ui.NewSignal(value), agents, o).Label("Agent")
}

func selects() {
	c := func(col int) float32 { return float32(24 + col*272) }
	at(c(0), 24, 248, func() { picker("", kit.SelectOptions{}) })
	at(c(1), 24, 248, func() { picker("Codex", kit.SelectOptions{}) })
	at(c(2), 24, 248, func() { picker("Codex", kit.SelectOptions{}) })
	at(c(0), 76, 248, func() { picker("Codex", kit.SelectOptions{}) })
	at(c(1), 76, 248, func() { picker("Codex", kit.SelectOptions{}).Disabled(true) })
	at(c(2), 76, 248, func() { picker("", kit.SelectOptions{}).Invalid(true) })
	at(c(0), 128, 248, func() { picker("", kit.SelectOptions{Secondary: true}) })
	list := func(x float32, multiple bool, chosen ...string) {
		at(x, 188, 248, func() {
			kit.ListBox("Agents", options(agents...), ui.NewSignalFunc(chosen, nil), multiple)
		})
	}
	list(c(0), false, "Codex")
	list(c(1), true, "Claude Code", "Cursor")
	list(c(2), false)
}

func tabsAndTable() {
	pages := func() {
		kit.Tabs(ui.NewSignal(1), "Settings sections", "Appearance", "Agents", "Integrations", "Logs")
	}
	at(24, 24, 0, pages)
	at(440, 24, 0, pages)
	at(24, 88, 0, pages)
	at(24, 160, 640, func() {
		columns := []kit.Column{{Title: "Name"}, {Title: "Actions", Width: 104, End: true}}
		kit.Table("Marketplaces", columns, []string{"official", "community", "local"}, strings.Clone, func(name string, col int) {
			if col == 1 {
				name = "Remove"
			}
			kit.Text(name, kit.TextSm, kit.LineSm, kit.Foreground)
		})
	})
}

func display() {
	names := []string{"default", "accent", "success", "warning", "danger"}
	for i, name := range names {
		for row, look := range []kit.ChipLook{kit.ChipSecondary, kit.ChipSoft, kit.ChipTertiary, kit.ChipSolid} {
			at(float32(24+i*100), float32(24+row*28), 0, func() { kit.StatusChip(name, kit.Status(i), look) })
		}
	}
	at(24, 144, 420, func() {
		kit.TagGroup("Tags", options("personal", "selected", "work"), ui.NewSignalFunc([]string{"selected"}, nil), false, false)
	})
	at(24, 188, 0, func() { kit.Avatar("aghub", "AC", kit.AvatarSm, false) })
	at(76, 188, 0, func() { kit.Avatar("aghub", "AC", kit.AvatarMd, false) })
	at(136, 188, 0, func() { kit.Avatar("aghub", "AC", kit.AvatarLg, false) })
	at(204, 188, 0, func() { kit.Avatar("aghub", "AC", kit.AvatarMd, true) })
	at(24, 260, 300, func() { kit.HSeparator() })
	at(344, 240, 0, func() {
		ui.Row().Style(s.Height(40)).Children(func() { kit.VSeparator() })
	})
	at(24, 292, 0, func() { kit.Spinner(16) })
	at(60, 292, 0, func() { kit.Spinner(24) })
	at(104, 292, 0, func() { kit.Spinner(32) })
}

func alerts() {
	for i := range 5 {
		at(24, float32(24+i*88), 520, func() {
			kit.Notice(kit.NoticeOptions{
				Status: kit.Status(i), Title: "Update available",
				Description: "Two skills have a newer version at their source.",
			})
		})
	}
	at(24, 464, 520, func() {
		kit.Notice(kit.NoticeOptions{
			Status: kit.StatusWarning, Description: "The layout of this skill is out of date.",
			Trailing: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", "Repair", func() {}) },
		})
	})
}

func forms() {
	at(24, 24, 360, func() {
		kit.Form(func() {
			kit.Fieldset("Server", func() {
				field(fieldSpec{})
				field(fieldSpec{value: "filesystem"})
			}, func() {
				kit.Button(kit.Primary, kit.ButtonMd, "", "Save", func() {})
				kit.Button(kit.Secondary, kit.ButtonMd, "", "Cancel", func() {})
			})
		})
	})
	at(416, 24, 420, func() {
		kit.ErrorState(kit.ErrorLabels{
			Title: "Something went wrong", Retry: "Retry", Details: "Show technical details",
			Description: "This part of the app couldn't load. You can try again, or check the technical details below.",
		}, "boom: no such file", func() {})
	})
	at(24, 400, 420, func() {
		kit.TagGroup("Agents", options(agents...), ui.NewSignalFunc([]string{"Claude Code", "Cursor"}, nil), true, true)
	})
}

func folds() {
	group := func(x, y float32, open bool) {
		at(x, y, 360, func() {
			body := func() { ui.Text("No variables set.") }
			kit.AccordionGroup([]kit.FoldItem{
				{Title: "Environment", Open: ui.NewSignal(open), Body: body},
				{Title: "Headers", Open: ui.NewSignal(false), Body: body},
			})
		})
	}
	group(24, 24, true)
	group(416, 24, false)
	for i, open := range []bool{false, true} {
		at(float32(24+i*392), 240, 360, func() {
			kit.Disclosure("Advanced", ui.NewSignal(open), func() {
				kit.Text("Timeout in seconds.", kit.TextBase, kit.LineBase, kit.Foreground)
			})
		})
	}
	group(24, 340, false)
}

func modal() {
	name := ui.NewSignal("")
	kit.Modal(ui.NewSignal(true), kit.ModalOptions{Title: "Edit tags for pdf", Width: 420, Close: "Close dialog"}, func() {
		ui.Column().Style(s.Padding(kit.Space4), s.Align(s.Stretch)).Children(func() {
			kit.Input(name, true).Placeholder("New tag").Label("Add tag")
		})
	}, func() {
		kit.Button(kit.Secondary, kit.ButtonMd, "", "Close", func() {})
		kit.Button(kit.Primary, kit.ButtonMd, "", "Add tag", func() {})
	})
}

func confirm(pending bool) func() {
	return func() {
		kit.AlertDialog(ui.NewSignal(true), kit.AlertOptions{
			Title: "Delete provider?", Body: "This removes the provider and its key. You can't undo this.",
			Width: 420, Danger: true, Cancel: "Cancel", Confirm: "Delete", Close: "Close dialog",
			Pending: func() bool { return pending },
		})
	}
}

func menu() {
	at(400, 24, 0, func() {
		kit.Dropdown(kit.IconOnly(kit.Ghost, kit.ButtonSm, "Plus", "More", nil), []kit.MenuItem{
			{Label: "Edit tags", Icon: "Tag"},
			{Label: "Manage agents", Icon: "UserGroup"},
			{Label: "Delete", Icon: "Trash", Danger: true},
		})
	})
}

func openSelect() {
	at(24, 24, 248, func() { picker("Codex", kit.SelectOptions{Secondary: true}) })
}

func tip() {
	at(200, 120, 0, func() {
		kit.IconOnly(kit.Ghost, kit.ButtonSm, "ArrowPath", "Refresh", func() {}).
			Tooltip("Refresh the list").TooltipPlacement(ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 3})
	})
}

func toasts(raised ...kit.ToastOptions) func() {
	return func() {
		c := ui.Current()
		kit.Toasts("Close toast")
		ui.Effect(func() {
			for _, o := range raised {
				kit.ShowToast(c, o)
			}
		})
	}
}

func patterns() {
	at(24, 24, 360, func() {
		kit.Empty("", "Something went wrong", "This part of the app couldn't load.", func() {
			kit.Button(kit.Outline, kit.ButtonSm, "", "Try again", func() {})
		})
	})
	at(416, 24, 420, func() {
		pairs := kit.NewKeyValues(kit.Pair{Key: "API_KEY", Value: "sk-test"}, kit.Pair{})
		kit.KeyValueEditor(pairs, kit.KeyValueOptions{Key: "Key", Value: "Value", Remove: "Remove", Add: "Add pair"})
	})
	at(24, 400, 832, func() {
		ui.Box().Style(s.Height(100)).Children(func() {
			kit.FloatingBar(func() string { return "2/14" }, func() {
				kit.SpacedButton(kit.Secondary, kit.ButtonSm, kit.Space1_5, "UserGroup", "Manage agents", func() {})
				kit.SpacedButton(kit.Secondary, kit.ButtonSm, kit.Space1_5, "Tag", "Manage tags", func() {})
				kit.SpacedButton(kit.Destructive, kit.ButtonSm, kit.Space1_5, "Trash", "Delete selected", func() {})
			})
		})
	})
}
