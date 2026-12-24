// Package coverage is the coverage page (pages/settings/coverage.tsx): skills
// and MCP servers against the usable agents, each cell a reconcile.
package coverage

import (
	"context"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Tokens of theme.css that kit does not have.
var (
	surfaceTertiary = s.LightDark(s.Oklch(.9373, .0016, 253.83), s.Oklch(.2721, .003, 253.83))
	shadowXS        = []s.BoxShadow{{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, .05)}}
)

const (
	nameWidth  = 220
	agentWidth = 96
)

// scope is "global", or "project" with the root of one.
type scope struct{ Scope, Root string }

type column struct{ ID, Name string }

// row is one line of the table: a section's title, with Count, or a resource.
// It is compared to tell whether a line on screen changed.
type row struct {
	Head       bool
	Kind, Name string
	Count      int
	Even       bool
	// Installed lists the agents that have it, Cells has one of "x" (has it),
	// "o" (can take it) or "-" (does not apply) per column.
	Installed, Cells string
}

type view struct {
	e               *page.Env
	scope           *ui.Signal[scope]
	search, pending *ui.Signal[string]
	skills          *page.Query[[]api.SkillResponse]
	mcps            *page.Query[[]api.McpResponse] // nil in a project
}

// View makes the page.
func View(e *page.Env, _ *ui.Route) {
	v := &view{e: e, scope: ui.NewSignal(scope{Scope: "global"}), search: ui.NewSignal(""), pending: ui.NewSignal("")}
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch), s.Overflow(s.Clip)).Children(func() {
		v.header()
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Padding(kit.Space6), s.Align(s.Stretch)).Children(func() {
			// MCP servers are global only in this app, so a project is skills only.
			ui.DynamicOn(v.scope.Get, func(sc scope) {
				v.skills = page.Use(e, query.SkillList(e.API, sc.Scope, sc.Root))
				v.mcps = nil
				if sc.Scope == "global" {
					v.mcps = page.Use(e, query.McpList(e.API, "global", ""))
				}
				v.body()
			})
		})
	})
}

func (v *view) header() {
	t := v.e.T
	ui.Row().Style(
		s.Padding(kit.Space4, kit.Space6), s.Gap(kit.Space3), s.Align(s.Center), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Separator), s.Background(kit.Surface.Alpha(.5)),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(s.Px(0)), s.Gap(kit.Space0_5)).Children(func() {
			kit.Line(t.T("coverage"), kit.TextBase, kit.LineBase, kit.Foreground).Style(s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
			kit.Text(t.T("coverageDescription"), kit.TextXS, kit.LineXS, kit.Muted)
		})
		ui.Row().Style(s.Width(176), s.NoShrink(true)).Children(func() {
			// In a browser the input is no narrower than twenty characters,
			// which pushes the clear button past the edge of a field this
			// narrow. Up to the edge, 148, still shows the caret of a long
			// query, which the browser's 170 hides.
			_, in := kit.SearchField(v.search, t.T("search"))
			in.Style(s.MinWidth(s.Px(148)))
		})
		picker := ui.Row().Style(s.NoShrink(true))
		picker.Children(func() {
			// The names of the projects arrive after the page.
			key := func() string {
				k := v.scope.Get().Root
				for _, p := range v.e.Projects() {
					k += "\x00" + p.Path + "\x00" + p.Name
				}
				return k
			}
			ui.DynamicOn(key, func(string) {
				sc := v.scope.Peek()
				current := logic.PageScope{Scope: sc.Scope}
				if sc.Root != "" {
					current.ProjectPath = &sc.Root
				}
				// HeroUI's select is as wide as what it shows; kit's takes a
				// share of its row, so the row is measured.
				shown := t.T("scopeSwitchGlobal")
				for _, p := range v.e.Projects() {
					if p.Path == sc.Root {
						shown = p.Name
					}
				}
				picker.Style(s.Width(ui.Current().ShapeText(shown, s.FontSize(kit.TextSm), 0).Width + 40))
				page.ScopeControl(t, v.e.Projects(), current, 1, func(name, root string) {
					v.scope.Set(scope{Scope: name, Root: root})
				})
			})
		})
	})
}

func usable(a page.Agents, keep func(api.AgentInfo) bool) []string {
	var out []string
	for _, x := range a.List {
		if x.IsUsable && keep(x.AgentInfo) {
			out = append(out, x.ID)
		}
	}
	return out
}

// kinds are the agents that can carry a skill in this scope, and those that can
// carry an MCP server.
func (v *view) kinds(a page.Agents) (skill, mcp []string) {
	sc := v.scope.Peek().Scope
	skill = usable(a, func(x api.AgentInfo) bool { return logic.SupportsSkillMutation(x, sc) })
	if v.mcps != nil {
		mcp = usable(a, func(x api.AgentInfo) bool { return logic.SupportsMcpScope(x, "global") })
	}
	return skill, mcp
}

// columns is every agent that can carry either kind.
func (v *view) columns() []column {
	a := v.e.Agents()
	skill, mcp := v.kinds(a)
	var out []column
	for _, id := range append(skill, mcp...) {
		if !slices.ContainsFunc(out, func(c column) bool { return c.ID == id }) {
			out = append(out, column{id, a.Name(id)})
		}
	}
	return out
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// section turns a listing into the rows of one kind, and reports how many there
// are before the search.
func (v *view) section(kind string, items []logic.NamedResource, applicable []string, cols []column) ([]row, int) {
	ids := make([]string, len(cols))
	for i, c := range cols {
		ids[i] = c.ID
	}
	all := logic.BuildCoverageRows(logic.GroupResourcesByName(items, applicable), ids, applicable)
	q := strings.ToLower(strings.TrimSpace(v.search.Get()))
	out := []row{{Head: true, Kind: kind}}
	for _, r := range all {
		if !strings.Contains(strings.ToLower(r.Name), q) {
			continue
		}
		cells := make([]byte, len(r.Cells))
		for i, c := range r.Cells {
			switch {
			case !c.Applicable:
				cells[i] = '-'
			case c.Installed:
				cells[i] = 'x'
			default:
				cells[i] = 'o'
			}
		}
		out = append(out, row{Kind: kind, Name: r.Name, Even: len(out)%2 == 1, Installed: strings.Join(r.InstalledAgents, ","), Cells: string(cells)})
	}
	if out[0].Count = len(out) - 1; out[0].Count == 0 {
		return nil, len(all)
	}
	return out, len(all)
}

// rows are the lines of the table, and total the resources before the search.
func (v *view) rows() (rows []row, total int) {
	a, cols := v.e.Agents(), v.columns()
	skill, mcp := v.kinds(a)
	var skills []logic.NamedResource
	for _, x := range v.skills.State().Data {
		skills = append(skills, logic.NamedResource{Name: x.Name, Agent: deref(x.Agent)})
	}
	rows, total = v.section("skill", skills, skill, cols)
	if v.mcps != nil {
		var servers []logic.NamedResource
		for _, x := range v.mcps.State().Data {
			servers = append(servers, logic.NamedResource{Name: x.Name, Agent: deref(x.Agent)})
		}
		more, n := v.section("mcp", servers, mcp, cols)
		rows, total = append(rows, more...), total+n
	}
	return rows, total
}

// failure is why a read behind the page last failed, "" when none did.
func (v *view) failure() string {
	if err := v.skills.State().Err; err != nil {
		return err.Error()
	}
	if v.mcps != nil {
		if err := v.mcps.State().Err; err != nil {
			return err.Error()
		}
	}
	return ""
}

func (v *view) retry() {
	if v.skills.State().Err != nil {
		v.skills.Refetch()
	}
	if v.mcps != nil && v.mcps.State().Err != nil {
		v.mcps.Refetch()
	}
}

func (v *view) status() string {
	a := v.e.Agents()
	if !a.Loaded {
		if a.Err != nil {
			return "agents"
		}
		return "loading"
	}
	skills := v.skills.State()
	waiting := !skills.HasData && (skills.Fetching || skills.Err == nil)
	mcpFailed := false
	if v.mcps != nil {
		mcps := v.mcps.State()
		waiting = waiting || !mcps.HasData && (mcps.Fetching || mcps.Err == nil)
		mcpFailed = !mcps.HasData && mcps.Err != nil
	}
	switch {
	case waiting:
		return "loading"
	case len(v.columns()) == 0:
		return "noAgents"
	case !skills.HasData:
		return "error"
	}
	rows, total := v.rows()
	switch {
	case total == 0 && mcpFailed:
		return "error"
	case total == 0:
		return "empty"
	case len(rows) == 0:
		return "noResults"
	}
	return "table"
}

func message(text string) {
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(2*kit.Space4)).Children(func() {
		kit.Text(text, kit.TextSm, kit.LineSm, kit.Muted).Style(s.TextAlign(s.Center))
	})
}

func (v *view) body() {
	t := v.e.T
	ui.DynamicOn(v.status, func(status string) {
		switch status {
		case "loading":
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Spinner(32) })
		case "agents", "error":
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Dynamic(func() {
					if status == "agents" {
						err := v.e.Agents().Err
						if err != nil {
							page.LoadError(v.e, err.Error(), v.e.RetryAgents)
						}
						return
					}
					page.LoadError(v.e, v.failure(), v.retry)
				})
			})
		case "noAgents":
			message(t.T("noTargetAgents"))
		case "empty":
			message(t.T("coverageEmpty"))
		case "noResults":
			message(t.T("noResults"))
		case "table":
			// A refetch that failed, or one section that never answered.
			ui.DynamicOn(v.failure, func(reason string) {
				if reason != "" {
					page.LoadError(v.e, reason, v.retry).Style(s.MarginBottom(kit.Space3))
				}
			})
			// Keyed by the columns alone, so that a change of the rows keeps the
			// table where it is scrolled.
			key := func() string {
				var k strings.Builder
				for _, c := range v.columns() {
					k.WriteString(c.ID + "\x00" + c.Name + "\x00")
				}
				return k.String()
			}
			ui.DynamicOn(key, func(string) { v.table(v.columns()) })
		}
	})
}

func (v *view) table(cols []column) {
	card := ui.Box().Style(
		s.Radius(12), s.BorderWidth(1), s.BorderColor(kit.Separator), s.Background(kit.Surface), s.Shadow(shadowXS),
		s.Overflow(s.ScrollBoth), s.MinHeight(s.Px(0)), s.Shrink(1), s.Align(s.Stretch),
	).Role(ui.RoleTable).Label(v.e.T.T("coverage"))
	// As a browser lays the table out: the names take what the agents leave,
	// wrapping, and only too many agents scroll it sideways.
	room := card.Size()
	width := func() float32 { return max(room.Get().Width-2, float32(nameWidth+agentWidth*len(cols))) }
	card.Children(func() {
		ui.Column().Style(s.Width(width), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
			v.head(cols)
			ui.For(func() []row { rows, _ := v.rows(); return rows }, func(r row) string {
				return strconv.FormatBool(r.Head) + r.Kind + "\x00" + r.Name
			}, func(r row) {
				if r.Head {
					v.sectionRow(r)
					return
				}
				v.resourceRow(r, cols)
			})
		})
	})
}

func nameCell() ui.Element {
	return ui.Row().Style(
		s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(nameWidth), s.Padding(kit.Space2, kit.Space4), s.Align(s.Center),
		s.Position(s.Sticky), s.Left(0), s.ZIndex(1), s.BorderWidth(0, 1, 1, 0), s.BorderColor(kit.Separator.Alpha(.3)),
	)
}

func agentCell() ui.Element {
	return ui.Column().Style(
		s.Width(agentWidth), s.NoShrink(true), s.PaddingX(kit.Space3), s.PaddingY(kit.Space2), s.Align(s.Center), s.Justify(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Separator.Alpha(.2)),
	)
}

func (v *view) head(cols []column) {
	ui.Row().Role(ui.RoleRow).Style(
		s.Align(s.Stretch), s.Position(s.Sticky), s.Top(0), s.ZIndex(3), s.Background(kit.SurfaceSecondary),
	).Children(func() {
		nameCell().Role(ui.RoleColumnHeader).Style(s.Background(kit.SurfaceSecondary), s.BorderColor(kit.Separator.Alpha(.4)))
		for _, c := range cols {
			cell := agentCell().Role(ui.RoleColumnHeader).Label(c.Name).Style(
				s.PaddingX(kit.Space2), s.PaddingY(kit.Space3_5), s.Justify(s.End), s.Gap(kit.Space1_5), s.BorderColor(kit.Separator.Alpha(.4)),
			)
			cell.Children(func() {
				page.AgentIcon(c.ID, c.Name, page.IconXS, false)
				kit.Line(c.Name, kit.TextXS, kit.LineXS, kit.Muted).Style(s.FontWeight(s.Semibold), s.MaxWidth(80)).Tooltip(c.Name)
			})
		}
	})
}

func (v *view) sectionRow(r row) {
	mark, title := kit.Accent, "skills"
	if r.Kind == "mcp" {
		mark, title = kit.Success, "mcpServers"
	}
	name := v.e.T.T(title) //keys: skills mcpServers
	ui.Row().Role(ui.RoleRow).Style(
		s.Background(kit.SurfaceSecondary.Alpha(.7)), s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Separator.Alpha(.3)),
	).Children(func() {
		ui.Row().Style(s.Padding(kit.Space2_5, kit.Space4), s.Gap(kit.Space2), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(kit.Space1), s.Height(kit.Space3_5), s.Radius(2), s.Background(mark))
			kit.Line(strings.ToUpper(name), kit.TextXS, kit.LineXS, kit.Foreground.Alpha(.8)).
				Style(s.FontWeight(s.Bold), s.LetterSpacing(.6)).Role(ui.RoleHeading)
			ui.Box().Style(s.PaddingX(kit.Space1_5), s.PaddingY(kit.Space0_5), s.Radius(10), s.Background(kit.Separator.Alpha(.5))).Children(func() {
				count := func() string {
					rows, _ := v.rows()
					for _, x := range rows {
						if x.Head && x.Kind == r.Kind {
							return strconv.Itoa(x.Count)
						}
					}
					return ""
				}
				// text-[10px] inherits text-xs's 4/3, not a whole number: the thirds add up over the sections.
				ui.Text(count).Style(s.FontSize(10), s.FixedLineHeight(10*4./3), s.FontWeight(s.Semibold), s.TextColor(kit.Muted))
			})
		})
	})
}

func (v *view) resourceRow(r row, cols []column) {
	t := v.e.T
	bg := kit.Surface
	if r.Even {
		bg = kit.SurfaceSecondary
	}
	line := ui.Row().Role(ui.RoleRow).Style(s.Align(s.Stretch), s.Background(bg), s.Hover(s.Background(surfaceTertiary)))
	line.Group()
	line.Children(func() {
		nameCell().Role(ui.RoleCell).Style(s.Background(bg), s.GroupHover(s.Background(surfaceTertiary))).Children(func() {
			// The span sits on the cell's 24px lines.
			kit.Text(r.Name, kit.TextSm, kit.LineBase, kit.Foreground).Style(s.FontWeight(s.Medium), s.MinWidth(s.Px(0)))
		})
		for i, c := range cols {
			agentCell().Role(ui.RoleCell).Children(func() {
				if r.Cells[i] == '-' {
					kit.Line("–", kit.TextXS, kit.LineXS, kit.Muted.Alpha(.3)).Style(s.FontWeight(s.Semibold))
					return
				}
				installed := r.Cells[i] == 'x'
				state := "coverageStateAvailable"
				if installed {
					state = "coverageStateInstalled"
				}
				said := t.T(state) //keys: coverageStateInstalled coverageStateAvailable
				v.toggle(r, c.ID, t.T("coverageCellLabel", "resource", r.Name, "agent", c.Name, "state", said), installed)
			})
		}
	})
}

// toggle is one cell's button.
func (v *view) toggle(r row, agent, label string, installed bool) {
	key := r.Kind + "\x00" + r.Name + "\x00" + agent
	b := ui.ButtonBase().Style(
		s.Width(kit.Space6), s.Height(kit.Space6), s.Radius(kit.RadiusSm), s.BorderWidth(1), s.Align(s.Center), s.Justify(s.Center),
		s.Shadow(shadowXS), s.Cursor(s.CursorPointer), s.Disabled(s.Opacity(.6), s.Cursor(s.CursorNotAllowed)),
	)
	busy := func() bool { return v.pending.Get() == key }
	mark, color := "Plus", kit.Muted
	// The cell being written is the one just clicked: a browser keeps its hover
	// look though it is disabled, which MyGo drops.
	if installed {
		mark, color = "CheckMark", kit.Accent
		b.Style(s.BorderColor(kit.Accent), s.Background(kit.Accent.Alpha(.15)), s.Hover(s.Background(kit.Accent.Alpha(.25))),
			s.When(busy, s.Background(kit.Accent.Alpha(.25))))
	} else {
		over := s.Of(s.BorderColor(kit.Accent.Alpha(.5)), s.Background(kit.Accent.Alpha(.1)))
		b.Style(s.BorderColor(kit.Separator), s.Background(kit.SurfaceSecondary.Alpha(.4)), s.Hover(over), s.When(busy, over))
	}
	// One write at a time: the next one is planned from what the list says.
	b.Label(label).AccessSelected(func() bool { return installed }).Disabled(func() bool { return v.pending.Get() != "" })
	b.Group()
	b.OnClick(func() { v.click(r, agent) })
	b.Children(func() {
		ui.DynamicOn(busy, func(busy bool) {
			if busy {
				kit.Spinner(kit.Space4)
				return
			}
			kit.Icon(mark, kit.Space3_5, color).Style(s.GroupHover(s.TextColor(kit.Accent)))
		})
	})
}

func (v *view) danger(title string) {
	v.e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: title})
}

func (v *view) failed(reason string) {
	title := v.e.T.T("coverageToggleFailed")
	if reason != "" {
		title += ": " + reason
	}
	v.danger(title)
}

func (v *view) click(r row, agent string) {
	var installed []string
	if r.Installed != "" {
		installed = strings.Split(r.Installed, ",")
	}
	plan := logic.PlanCellToggle(installed, agent)
	switch plan.Kind {
	case "blocked":
		v.danger(v.e.T.T("coverageLastInstallBlocked"))
		return
	case "noop":
		return
	}
	sc := v.scope.Peek()
	if r.Kind == "mcp" {
		sc = scope{Scope: "global"}
	}
	yes := true
	req := api.ReconcileRequest{
		Source:  api.ResourceLocatorDto{Agent: plan.SourceAgent, Scope: api.InstallScopeDto(sc.Scope), Name: r.Name},
		Confirm: &yes, // taking a cell away is the user asking to unlink it
	}
	if sc.Root != "" {
		req.Source.ProjectRoot = &sc.Root
	}
	if len(plan.Added) > 0 {
		req.Added = &plan.Added
	}
	if len(plan.Removed) > 0 {
		req.Removed = &plan.Removed
	}
	v.pending.Set(r.Kind + "\x00" + r.Name + "\x00" + agent)
	send := v.e.API.ReconcileSkill
	if r.Kind == "mcp" {
		send = v.e.API.ReconcileMcp
	}
	go func() {
		result, err := send(context.Background(), req)
		v.e.Post(func() {
			v.pending.Set("")
			// Whatever it answered: a failure may have written part of it.
			if r.Kind == "mcp" {
				v.e.Queries.McpsWritten()
			} else {
				v.e.Queries.SkillsWritten()
			}
			switch {
			case err != nil:
				v.failed(err.Error())
			case result.FailedCount > 0:
				// The reason says why a cell will not move, as an agent that
				// reads the shared master.
				reason := ""
				for _, x := range result.Results {
					if x.Error != nil && *x.Error != "" {
						reason = *x.Error
						break
					}
				}
				v.failed(reason)
			}
		})
	}()
}
