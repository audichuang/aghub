package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

func port(value string, invalid bool) ui.Element {
	return kit.NumberField(ui.NewSignal(value), 1, 65535, kit.NumberOptions{
		Name: "Port", Placeholder: "22", Decrease: "Decrease Port", Increase: "Increase Port",
	}).Invalid(func() bool { return invalid }).Element
}

func secret() ui.Element {
	group, in := kit.InputGroup(ui.NewSignal("secret"), func() {
		kit.IconOnly(kit.Ghost, kit.ButtonSm, "Eye", "Show", func() {})
	})
	in.Password(true).Placeholder("Enter API key").Label("API key")
	return group.Element
}

func required(label string, control func() ui.Element) func() {
	return func() {
		kit.Field(label, kit.FieldOptions{Error: func() string { return "Required" }}, control)
	}
}

func extras() {
	c := func(col int) float32 { return float32(24 + col*272) }
	at(c(0), 24, 192, func() { port("", false) })
	at(c(1), 24, 192, func() { port("2222", false) })
	at(c(2), 24, 192, func() { port("22", false) })
	at(c(0), 76, 192, func() { port("65535", false) })
	at(c(1), 76, 192, func() { port("", true) })
	at(c(0), 128, 248, func() { secret() })
	at(c(1), 128, 248, func() { secret() })
	at(c(2), 128, 192, func() { port("22", true) })
	at(c(0), 440, 192, required("Port", func() ui.Element { return port("", false) }))
	at(c(1), 440, 248, required("API key", secret))
	at(c(2), 440, 248, required("API key", secret))
	for col := range 3 {
		at(c(col), 184, 0, func() {
			kit.Link("Generate token", func() {}).Style(
				s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.FontWeight(s.Regular),
			)
		})
	}
	at(c(0), 220, 300, func() {
		kit.Card().Children(func() {
			kit.CardHeader(func() {
				kit.CardTitle("Claude Code")
				kit.CardDescription("Detected via CLI")
			})
			kit.CardContent(func() { kit.Text("Two skills installed.", kit.TextBase, kit.LineBase, kit.Foreground) })
			kit.CardFooter(func() {
				kit.Button(kit.Secondary, kit.ButtonMd, "", "Transfer", func() {})
				kit.Button(kit.Primary, kit.ButtonMd, "", "Add to agent", func() {})
			}).Style(s.Gap(kit.Space3))
		})
	})
	at(348, 220, 200, func() {
		kit.SecondarySurface().Style(s.Padding(kit.Space3)).Children(func() {
			kit.Text("Sidebar surface", kit.TextBase, kit.LineBase, kit.Foreground)
		})
	})
	for i, top := range []float32{0, 60} {
		at(float32(572+i*148), 220, 140, func() {
			scroll := ui.NewScrollState()
			kit.ScrollShadow(kit.Space6, func() {
				for n := range 12 {
					kit.Text(fmt.Sprintf("Remote host %d", n+1), kit.TextSm, kit.LineSm, kit.Foreground)
				}
			}).Style(s.Height(160)).TrackScroll(scroll)
			scroll.ScrollTo(0, top)
		})
	}
}

func connections() []kit.MenuItem {
	chosen := func(on bool) func() bool { return func() bool { return on } }
	dot := func() {
		ui.Box().Style(s.Width(kit.Space2), s.Height(kit.Space2), s.Radius(kit.Space1), s.Background(kit.Success), s.NoShrink(true))
	}
	return []kit.MenuItem{
		{Header: "Select connection"},
		{Label: "Local", Leading: dot, Checked: chosen(true)},
		{Label: "NAS", Leading: dot, Checked: chosen(false)},
		{Separator: true},
		{Label: "ubuntu", Description: "192.168.1.20"},
		{Separator: true},
		{Label: "Manage connections", Icon: "Tag"},
	}
}

func addMenu() []kit.MenuItem {
	item := func(label string) kit.MenuItem { return kit.MenuItem{Label: label, Icon: "Plus", Indent: true} }
	return []kit.MenuItem{
		{Header: "MCP servers", Icon: "Server"},
		item("Create manually"),
		item("Import from JSON"),
		{Separator: true},
		{Header: "Skills", Icon: "BookOpen"},
		item("Create custom skill"),
	}
}

func sectionMenu(items []kit.MenuItem) func() {
	return func() {
		at(400, 24, 0, func() {
			kit.Dropdown(kit.IconOnly(kit.Ghost, kit.ButtonSm, "Plus", "More", nil), items)
		})
	}
}

func selectAction() {
	at(24, 24, 248, func() {
		kit.SelectBox(ui.NewSignal("Work token"), []string{"Work token", "Personal token"},
			kit.SelectOptions{Secondary: true, Action: "Add token"}).Label("Credential")
	})
}
