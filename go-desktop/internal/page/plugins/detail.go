package plugins

// components/plugin-detail.tsx and components/plugin-detail/.

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// detailQueries is what a plugin's detail reads besides the list.
type detailQueries struct {
	detail  *page.Query[api.CCPluginDetailResponse]
	editors *page.Query[[]api.ToolInfoDto]
	prefs   *page.Query[logic.IntegrationPreferences]
}

func (v *view) detailPane() {
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Stretch)).Children(func() {
		kit.DynamicOn(v.activeID, func(id string) {
			if id == "" {
				v.emptyDetail()
				return
			}
			q := detailQueries{
				detail:  page.Use(v.e, query.PluginDetail(v.e.API, id)),
				editors: page.Use(v.e, query.CodeEditors(v.e.API)),
				prefs:   page.Use(v.e, query.IntegrationPreferences(v.e.Store)),
			}
			ui.ScrollView().Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch)).Children(func() {
				ui.Column().Style(s.Padding(kit.Space6), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
					ui.Dynamic(func() { v.card(id, q) })
				})
			})
		})
	})
}

func (v *view) emptyDetail() {
	t := v.e.T
	kit.Centered().Style(s.Padding(kit.Space12), s.Gap(kit.Space4)).Children(func() {
		// EmptyMedia's mb-2 adds to the gap.
		ui.Box().Style(
			s.MarginBottom(kit.Space2), s.Width(64), s.Height(64), s.Radius(32), s.Background(kit.SurfaceSecondary), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() { kit.Icon("PuzzlePiece", 32, kit.Muted) })
		ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			kit.Text(t.T("plugins"), kit.TextLg, kit.LineLg, kit.Foreground).Style(s.FontWeight(s.Medium))
			kit.Text(t.T("pluginsEmptyStateHint"), kit.TextSm, 22.75, kit.Muted)
		})
		kit.Button(kit.Primary, kit.ButtonMd, "", t.T("browseMarketplace"), func() { v.market.open.Set(true) })
	})
}

// fromDetail is the part of a detail the list also has.
func fromDetail(d api.CCPluginDetailResponse) api.CCPluginResponse {
	return api.CCPluginResponse{
		ID: d.ID, Name: d.Name, Version: d.Version, DisplayScope: d.DisplayScope, Description: d.Description,
		Enabled: d.Enabled, Source: d.Source, HasSkills: d.HasSkills, HasHooks: d.HasHooks, HasMCP: d.HasMCP,
		Author: d.Author, Repository: d.Repository, License: d.License, Keywords: d.Keywords,
		SourceInfo: d.SourceInfo, Scopes: d.Scopes,
	}
}

func (v *view) card(id string, q detailQueries) {
	p, ok := find(v.plugins(), id)
	if !ok {
		return
	}
	detail := q.detail.State()
	if detail.HasData {
		p = fromDetail(detail.Data)
	}
	scope := v.scopeFor(p)
	kit.Card().Style(s.Align(s.Stretch)).Children(func() {
		v.header(p, scope)
		ui.Column().Style(s.Gap(kit.Space6), s.Align(s.Stretch)).Children(func() {
			if p.Description != nil && *p.Description != "" {
				kit.Text(*p.Description, kit.TextSm, kit.LineSm, kit.Foreground)
			}
			v.sourceCard(p, scope)
			v.location(p, scope)
			switch {
			case detail.Err != nil:
				v.failure(detail.Err, q.detail.Refetch)
			case !detail.HasData:
				// Not yet known is not the same as none.
				ui.Column().Style(s.Align(s.Center)).Children(func() { kit.Spinner(24) })
			}
			if detail.HasData {
				v.providedSkills(id, scope, detail.Data.ProvidedSkills, q)
				v.mcpServers(id, detail.Data.MCPConfig)
			}
		})
	})
}

func iconButton(icon string, box float32, label string, click func()) ui.Element {
	return kit.IconButton(icon, 16, box, kit.Muted, label, click)
}

func (v *view) header(p api.CCPluginResponse, scope string) {
	t := v.e.T
	ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Start)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Align(s.Start)).Children(func() {
			kit.Line(p.Name, kit.TextXl, kit.LineXl, kit.Foreground).Style(s.FontWeight(s.Semibold), s.AlignSelf(s.Stretch)).
				Role(ui.RoleHeading).Level(2)
			if len(p.Scopes) < 2 {
				return
			}
			picked := ui.NewSignal(scope)
			ui.Box().Style(s.Width(128), s.MarginTop(kit.Space2), s.Align(s.Stretch)).Children(func() {
				kit.SelectBox(picked, scopeNames(p), kit.SelectOptions{Secondary: true}).Label(t.T("scope")).
					OnChange(func() {
						v.scopeOf, v.scope = p.ID, picked.Peek()
						v.e.Changed()
					})
			})
		})
		ui.Row().Style(s.Gap(kit.Space1), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if p.SourceInfo.CanReinstall {
				b := iconButton("ArrowPath", 44, t.T("reinstallPlugin"), func() { v.askReinstall(p, scope) })
				if v.busy["reinstall "+p.ID] {
					b.Disabled(true)
					kit.Spin(b, time.Second)
				}
			}
			if v.busy["uninstall "+p.ID] {
				ui.Box().Style(s.Width(44), s.Height(44), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					kit.SpinnerColor(16, kit.Muted)
				})
			} else {
				iconButton("Trash", 44, t.T("uninstallPlugin"), func() { v.askUninstall(p, scope, p.Name) })
			}
			v.enableSwitch(p, "")
		})
	})
}

// enableSwitch turns p on and off; name, unless "", tells the switches of a
// list apart.
func (v *view) enableSwitch(p api.CCPluginResponse, name string) {
	label := v.e.T.T("enablePlugin")
	if p.Enabled {
		label = v.e.T.T("disablePlugin")
	}
	on := ui.NewSignal(p.Enabled)
	sw := kit.Switch(on, "").Label(strings.TrimSpace(label + " " + name)).Tooltip(label)
	sw.Disabled(v.busy["toggle "+p.ID])
	sw.Style(s.AlignSelf(s.Center))
	sw.OnChange(func() { v.toggle(p) })
}

func pairsTitle(title string) {
	ui.Text(strings.ToUpper(title)).Role(ui.RoleHeading).Level(4).Style(
		s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.FontWeight(s.Medium), s.TextColor(kit.Muted), s.LetterSpacing(0.6),
	)
}

func sourceIcon(github bool) string {
	if github {
		return "GitHub"
	}
	return "GlobeAlt"
}

func (v *view) sourceCard(p api.CCPluginResponse, scope string) {
	t := v.e.T
	c := ui.Current()
	version := ""
	for _, sc := range p.Scopes {
		if sc.Scope == scope {
			version = strings.TrimSpace(sc.Version)
		}
	}
	version = cmp.Or(version, strings.TrimSpace(p.Version))
	kit.Section(t.T("installedFrom"), func() {
		ui.Row().Style(
			s.Padding(kit.Space2_5, kit.Space3), s.Gap(kit.Space3), s.Align(s.Start), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0))).Children(func() {
				ui.Row().Style(s.Gap(kit.Space1_5), s.Align(s.Center)).Children(func() {
					kit.Icon(sourceIcon(p.SourceInfo.IsGithub), 14, kit.Muted)
					kit.Line(p.SourceInfo.Label, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.Shrink(1), s.MinWidth(s.Px(0)))
				})
				if version != "" {
					kit.Text(logic.FormatPluginVersion(version), kit.TextXS, kit.LineXS, kit.Muted).
						Style(s.Font("monospace"), s.MarginTop(kit.Space1))
				}
			})
			ui.Row().Style(s.Gap(kit.Space1), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if p.SourceInfo.CanReinstall {
					b := iconButton("ArrowPath", 44, t.T("updatePlugin"), func() { v.update(p, scope) })
					if v.busy["update "+p.ID] {
						b.Disabled(true)
						kit.Spin(b, time.Second)
					}
				}
				if url := p.SourceInfo.URL; url != nil && *url != "" {
					iconButton("Link", 44, t.T("openRepository"), func() { v.openURL(c, *url) })
				}
			})
		})
	})
}

func (v *view) location(p api.CCPluginResponse, scope string) {
	t := v.e.T
	path := "—"
	for _, name := range []string{displayScope(p), scope} {
		for _, sc := range p.Scopes {
			if sc.Scope == name {
				path = sc.FolderPath
			}
		}
	}
	kit.Section(t.T("pluginInfo"), func() {
		ui.Row().Style(
			s.Padding(kit.Space2, kit.Space3), s.Gap(kit.Space3), s.Align(s.Center), s.Radius(kit.Radius), s.Background(kit.SurfaceSecondary),
		).Children(func() {
			ui.Text(path).Selectable().Style(
				s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.BreakAll(true), s.Font("monospace"),
				s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineXS), s.TextColor(kit.Foreground),
			).Tooltip(path)
			iconButton("Folder", 32, t.T("openFolder"), func() { v.openFolder(p.ID, scope) })
		})
	})
}

// editor is the code editor files open in: the preferred one, else the first
// installed, "" for none.
func editor(q detailQueries) api.CodeEditorType {
	if preferred := q.prefs.State().Data.CodeEditor; preferred != "" {
		return api.CodeEditorType(preferred)
	}
	for _, tool := range q.editors.State().Data {
		if tool.Installed {
			return api.CodeEditorType(tool.ID)
		}
	}
	return ""
}

func (v *view) providedSkills(id, scope string, skills []api.CCPluginSkillInfo, q detailQueries) {
	if len(skills) == 0 {
		return
	}
	t := v.e.T
	chosen := editor(q)
	kit.Section(t.T("providedSkills"), func() {
		// Without the editors there is no button to edit with; say why.
		if st := q.editors.State(); chosen == "" && st.Err != nil && !st.HasData {
			v.failure(st.Err, q.editors.Refetch)
		}
		ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
			for _, skill := range skills {
				ui.Column().Style(
					s.Padding(kit.Space2_5, kit.Space3), s.Gap(kit.Space1_5), s.Align(s.Stretch), s.Radius(kit.Radius),
					s.Background(kit.SurfaceSecondary), s.BorderWidth(1), s.BorderColor(kit.Separator),
				).Children(func() {
					ui.Row().Style(s.Gap(kit.Space3), s.Align(s.Start)).Children(func() {
						kit.Text(skill.Name, kit.TextSm, kit.LineSm, kit.Foreground).
							Style(s.FontWeight(s.Medium), s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.BreakAll(true))
						if chosen != "" {
							iconButton("CodeBracket", 32, t.T("editInEditor"), func() { v.openInEditor(id, scope, skill.Name, chosen) }).
								Label(t.T("editInEditor") + " " + skill.Name)
						}
					})
					if skill.Description != nil && *skill.Description != "" {
						kit.Text(*skill.Description, kit.TextXS, kit.LineSm, kit.Muted).Style(s.MaxLines(2))
					}
				})
			}
		})
	})
}

// copyMark is the copy button that says it did.
type copyMark struct{ server, mode string }

func (v *view) copy(c *ui.Context, server api.CCPluginMcpServerResponse, mode string) {
	value, err := copyText(server, mode)
	if err != nil {
		v.danger(v.e.T.T("copyConfigError"), err.Error())
		return
	}
	if value == "" {
		return
	}
	c.WriteClipboardThen(value, func(err error) {
		if err != nil {
			v.danger(v.e.T.T("copyConfigError"), err.Error())
			return
		}
		if v.cancelCopied != nil {
			v.cancelCopied()
		}
		v.copied = copyMark{server.Name, mode}
		v.cancelCopied = c.After(2*time.Second, func() {
			v.copied = copyMark{}
			v.e.Changed()
		})
		v.e.Changed()
		v.success(v.e.T.T("copyConfigSuccess"), "")
	})
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// copyText is the server's config as other tools read it, or with mode "value"
// its command line or URL.
func copyText(server api.CCPluginMcpServerResponse, mode string) (string, error) {
	command, url := deref(server.Command), deref(server.URL)
	if mode == "value" {
		if command != "" {
			return strings.Join(append([]string{command}, server.Args...), " "), nil
		}
		return url, nil
	}
	transport := api.TransportDto{Type: "stdio", Command: command, Args: server.Args}
	if server.Env != nil {
		transport.Env = &server.Env
	}
	if command == "" {
		transport = api.TransportDto{Type: "sse", URL: url}
		if server.TransportType == "streamable_http" {
			transport.Type = server.TransportType
		}
		if server.Headers != nil {
			transport.Headers = &server.Headers
		}
	}
	return logic.McpImportJSON(server.Name, transport)
}

func (v *view) mcpServers(id string, config *api.CCPluginMcpConfigResponse) {
	if config == nil || len(config.Servers) == 0 {
		return
	}
	kit.Section(v.e.T.T("mcpServers"), func() {
		for _, server := range config.Servers {
			v.mcpServer(id+" "+server.Name, server)
		}
	})
}

// line11 is the inherited line height of 11px text: text-[11px] sets none.
const line11 = 16.5

func fieldLabel(text string) {
	kit.Text(strings.ToUpper(text), 11, line11, kit.Muted).Style(s.FontWeight(s.Medium), s.LetterSpacing(0.3))
}

func codeBox(text string, bordered bool) {
	box := ui.Column().Style(
		s.Padding(kit.Space2, kit.Space3), s.Align(s.Stretch), s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary),
	)
	if bordered {
		box.Style(s.Radius(kit.Radius), s.BorderWidth(1), s.BorderColor(kit.Separator))
	}
	box.Children(func() {
		ui.Text(text).Selectable().Style(
			s.Font("monospace"), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Foreground),
		)
	})
}

// metaLimit is how much of a URL a MetaRow shows.
const metaLimit = 200

// mcpServer is one server's card; key tells what is unfolded in it apart.
func (v *view) mcpServer(key string, server api.CCPluginMcpServerResponse) {
	t := v.e.T
	c := ui.Current()
	transport := server.TransportType
	if transport == "streamable_http" {
		transport = "Streamable HTTP"
	}
	ui.Column().Style(
		s.Padding(kit.Space3), s.Gap(kit.Space4), s.Align(s.Stretch), s.Radius(kit.RadiusField),
		s.Background(kit.SurfaceSecondary.Alpha(.6)), s.BorderWidth(1), s.BorderColor(kit.Separator.Alpha(.6)),
	).Children(func() {
		ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Baseline)).Children(func() {
			kit.Text(server.Name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium), s.Shrink(1), s.MinWidth(s.Px(0)))
			kit.Text("("+transport+")", kit.TextXS, kit.LineXS, kit.Muted).Style(s.Font("monospace"))
		})
		if note := deref(server.Note); note != "" {
			kit.Text(note, kit.TextSm, kit.LineLg-4, kit.Muted)
		}
		if command := deref(server.Command); command != "" {
			ui.Column().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
				fieldLabel(t.T("command"))
				codeBox(strings.Join(append([]string{command}, server.Args...), " "), true)
			})
		} else if url := deref(server.URL); url != "" {
			ui.Column().Style(s.PaddingY(kit.Space1), s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
				fieldLabel(t.T("url"))
				shown := url
				if r := []rune(url); len(r) > metaLimit {
					shown = string(r[:metaLimit]) + "..."
				}
				codeBox(shown, false)
			})
		}
		v.pairs(key+" env", t.T("envCount", "count", len(server.Env)), server.Env)
		v.pairs(key+" headers", t.T("headersCount", "count", len(server.Headers)), server.Headers)
		ui.Row().Style(
			s.PaddingTop(kit.Space3), s.Gap(kit.Space2), s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator.Alpha(.7)),
		).Children(func() {
			button := func(mode, icon, label string) ui.Element {
				if v.copied == (copyMark{server.Name, mode}) {
					icon, label = "CheckCircle", t.T("copied")
				}
				return kit.Button(kit.Secondary, kit.ButtonSm, icon, label, func() { v.copy(c, server, mode) }).
					Label(label + " " + server.Name)
			}
			button("config", "DocumentDuplicate", t.T("copyConfig"))
			value := button("value", "ClipboardDocument", t.T("copy"))
			if deref(server.Command) == "" && deref(server.URL) == "" {
				value.Disabled(true)
			}
		})
	})
}

// collapsedPairs is how many of the variables or headers show unasked.
const collapsedPairs = 2

func (v *view) pairs(key, title string, values map[string]string) {
	if len(values) == 0 {
		return
	}
	t := v.e.T
	keys := slices.Sorted(maps.Keys(values))
	open := ui.NewSignal(v.expanded[key])
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		pairsTitle(title)
		ui.Column().Style(s.Gap(kit.Space1_5), s.Align(s.Stretch)).Children(func() {
			kit.DynamicOn(open.Get, func(all bool) {
				shown := keys
				if !all && len(keys) > collapsedPairs {
					shown = keys[:collapsedPairs]
				}
				ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch)).Children(func() {
					for _, name := range shown {
						ui.Column().Style(
							s.Padding(kit.Space2, kit.Space3), s.Gap(kit.Space1), s.Align(s.Stretch), s.Radius(kit.Radius),
							s.Background(kit.SurfaceSecondary), s.BorderWidth(1), s.BorderColor(kit.Separator),
						).Children(func() {
							kit.Text(name, 11, line11, kit.Muted).Style(s.Font("monospace"))
							ui.Text(values[name]).Selectable().Style(
								s.Font("monospace"), s.FontSize(kit.TextXS), s.FixedLineHeight(kit.LineSm), s.TextColor(kit.Foreground),
							)
						})
					}
				})
				hidden := len(keys) - collapsedPairs
				if hidden <= 0 {
					return
				}
				icon, label := "ChevronDown", t.T("showMore", "count", hidden)
				if all {
					icon, label = "ChevronUp", t.T("showLess")
				}
				more := ui.ButtonBase().Style(s.Gap(kit.Space1), s.Align(s.Center), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer)).
					Label(label).OnClick(func() {
					v.expanded[key] = !all
					open.Set(!all)
				})
				more.Children(func() {
					kit.Icon(icon, 14, kit.Muted)
					kit.Text(label, kit.TextXS, kit.LineXS, kit.Muted)
				})
			})
		})
	})
}
