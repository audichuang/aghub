package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// The same markup is in gallery.tsx.
var (
	photo = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" width="40" height="40"><path fill="#d97757" d="M0 0h40v40H0z"/><path fill="#2456a6" d="M0 20h40v20H0z"/></svg>`))
	mark  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="currentColor" d="M2 2h20v20H2z"/><path fill="#d97757" d="M8 8h8v8H8z"/></svg>`))
)

func picture(svg *ui.SVG) func() ui.ImageSource {
	return func() ui.ImageSource {
		if svg == nil {
			return nil
		}
		return svg
	}
}

func pluginFolds(open bool) {
	var items []kit.FoldItem
	for i, title := range []string{"anthropics/skills", "acme/tools", "local"} {
		items = append(items, kit.FoldItem{
			Title: title, Open: ui.NewSignal(open && i == 0), Bare: true,
			Head: func() {
				kit.Icon("GlobeAlt", kit.Space3_5, kit.Muted)
				kit.Line(title, kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
				kit.Text(string(rune('2'+i)), kit.TextXS, kit.LineXS, kit.Muted)
			},
			Body: func() {
				kit.ListBox("Agents", options(agents...), ui.NewSignalFunc([]string{"Codex"}, nil), true)
			},
		})
	}
	kit.PlainAccordion(items).Style(s.Padding(kit.Space2))
}

func accordions() {
	at(24, 24, 360, func() { pluginFolds(true) })
	at(416, 24, 420, func() {
		var items []kit.FoldItem
		for _, title := range []string{"GPT", "Other"} {
			items = append(items, kit.FoldItem{
				Title: title, Open: ui.NewSignal(title == "GPT"),
				Head: func() {
					kit.Line(title, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)))
					kit.Text("4 models", kit.TextXS, kit.LineXS, kit.Muted)
				},
				Body: func() { ui.Text("No models yet.") },
			})
		}
		kit.QuietAccordion(items).Style(s.Background(kit.SurfaceSecondary), s.Radius(kit.Radius))
	})
	at(24, 360, 360, func() { pluginFolds(false) })
}

func follow(chosen ...string) {
	rows := options(agents...)
	for i := range rows {
		name := rows[i].Label
		rows[i].Content = func() {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.MinWidth(s.Px(0))).Children(func() {
				kit.Icon("Folder", kit.Space4, kit.Muted)
				kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
			})
		}
	}
	kit.FollowListBox("Coding agents", rows, ui.NewSignalFunc(chosen, nil)).Style(s.Padding(kit.Space2))
}

func agentRow(name string, on, disabled bool, tint s.Color) {
	faded := s.When(func() bool { return disabled }, s.Opacity(.5))
	kit.CheckboxRow(ui.NewSignal(on), name, tint, func() {
		kit.Icon("Folder", 32, kit.Foreground).Style(s.AlignSelf(s.Start))
		ui.Column().Style(s.Grow(1), s.Gap(kit.Space0_5)).Children(func() {
			kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), faded)
			kit.Description("Not installed").Style(faded)
		})
	}).Disabled(disabled)
}

func lists() {
	at(24, 24, 248, func() { follow("Codex") })
	at(296, 24, 248, func() { follow("Codex") })
	at(568, 24, 280, func() {
		ui.Column().Style(s.Gap(kit.Space0_5), s.Align(s.Stretch)).Children(func() {
			agentRow("Claude Code", true, false, kit.SurfaceSecondary)
			agentRow("Codex", false, false, kit.SurfaceSecondary)
			agentRow("Cursor", false, true, kit.SurfaceSecondary)
		})
	})
	accent := kit.Accent.Alpha(.1)
	at(568, 224, 280, func() { agentRow("Claude Code", true, false, accent) })
	at(568, 296, 280, func() { agentRow("Codex", false, false, accent) })
	at(24, 192, 0, func() { kit.AvatarImage("egoist", kit.AvatarLg, picture(photo), nil) })
	at(96, 192, 0, func() { kit.AvatarImage("egoist", kit.AvatarLg, picture(nil), nil) })
	at(168, 208, 0, func() { kit.Logo(picture(mark)) })
	at(208, 208, 0, func() { kit.Logo(picture(nil)) })
	at(296, 196, 0, func() {
		kit.ToggleGroupSurface(ui.NewSignal(0), "Filter", []kit.ToggleItem{{Label: "All"}, {Label: "Enabled"}, {Label: "Disabled"}})
	})
	at(24, 264, 248, func() {
		ui.Row().Children(func() {
			field, _ := kit.SearchFieldSecondary(ui.NewSignal(""), "Search models")
			field.Disabled(true)
		})
	})
	at(296, 264, 248, func() { presetSelect("cerebras", false) })
	at(24, 384, 520, func() {
		kit.Table("Credentials", []kit.Column{{Title: "Name"}, {Title: "Type"}}, []string{}, strings.Clone, func(string, int) {}, func() {
			kit.Text("No credentials yet", kit.TextSm, kit.LineSm, kit.Muted).Style(s.PaddingY(32), s.TextAlign(s.Center))
		})
	})
}

type preset struct{ id, name, about string }

var presets = []preset{
	{"none", "No preset", ""}, {"anthropic", "Anthropic", "Claude models"}, {"cerebras", "Cerebras", ""}, {"openai", "OpenAI", "GPT models"},
}

func presetOf(id string) preset {
	for _, p := range presets {
		if p.id == id {
			return p
		}
	}
	return preset{}
}

func presetSelect(chosen string, loading bool) {
	match := func(query string) []string {
		ids := []string{"none"}
		for _, p := range presets[1:] {
			if !loading && strings.Contains(strings.ToLower(p.name), strings.ToLower(query)) {
				ids = append(ids, p.id)
			}
		}
		return ids
	}
	text := func(p preset) {
		color := kit.Foreground
		if p.id == "none" {
			color = kit.Muted
		}
		kit.Line(p.name, kit.TextSm, kit.LineSm, color)
	}
	kit.SelectBox(ui.NewSignal(chosen), nil, kit.SelectOptions{
		Secondary: true,
		Name:      func(id string) string { return presetOf(id).name },
		Value: func(id string) {
			ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.MinWidth(s.Px(0))).Children(func() {
				if id != "none" {
					kit.Logo(picture(mark))
				}
				text(presetOf(id))
			})
		},
		Content: func(id string) {
			p := presetOf(id)
			if id == "none" {
				text(p)
				return
			}
			ui.Row().Style(s.Grow(1), s.MinWidth(s.Px(0)), s.Align(s.Center), s.Gap(kit.Space2)).Children(func() {
				kit.Logo(picture(mark))
				ui.Column().Style(s.Grow(1), s.MinWidth(s.Px(0)), s.Gap(kit.Space0_5)).Children(func() {
					text(p)
					if p.about != "" {
						kit.Line(p.about, kit.TextXS, kit.LineXS, kit.Muted)
					}
				})
				kit.Text("OpenAI format", kit.TextXS, kit.LineXS, kit.Muted).Style(s.NoShrink(true), s.MarginLeft(kit.Space1))
			})
		},
		Search: &kit.SelectSearch{
			Label: "Search presets", Placeholder: "Search by name", Match: match,
			Note: func(query string) string {
				if loading || len(match(query)) > 1 {
					return ""
				}
				return "No matching preset"
			},
			Loading: func() string {
				if loading {
					return "Loading presets"
				}
				return ""
			},
		},
	}).Label("Preset")
}

func openPreset(typed string) func(tt *ui.Tester) error {
	return func(tt *ui.Tester) error {
		// From the keyboard, as the page's defaultOpen shows its focus ring.
		if err := tt.Focus("Preset"); err != nil {
			return err
		}
		tt.Key(0, ui.KeyEnter)
		if typed == "" {
			return nil
		}
		if err := tt.Focus("Search presets"); err != nil {
			return err
		}
		tt.Type(typed)
		return tt.Focus("No preset")
	}
}

func narrowSelect() {
	at(24, 24, 112, func() {
		kit.SelectBox(ui.NewSignal("stdio"), []string{"stdio", "Streamable HTTP transport"}, kit.SelectOptions{Secondary: true, NoMark: true}).Label("Transport")
	})
}

func pluginConfirm() {
	kit.AlertDialog(ui.NewSignal(true), kit.AlertOptions{
		Title: "Disable this plugin?", Body: "Its skills stop showing until you enable it.",
		Width: 420, Circle: kit.StatusWarning, Cancel: "Cancel", Confirm: "Disable",
		Disabled: func() bool { return true },
	})
}
