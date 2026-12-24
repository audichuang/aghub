package skillssh

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

const (
	batch     = 20  // rows the table adds at a time
	fetchSize = 100 // rows asked of skills.sh at a time
	rowHeight = 48
)

// search is one query and the pages of it read so far.
type search struct {
	e     *page.Env
	q     string
	pages []*page.Query[[]api.MarketSkill]
	shown *ui.Signal[int]
	// opened counts the pages, which what reads them has to follow.
	opened *ui.Signal[int]
}

func (x *search) open(offset int) {
	x.pages = append(x.pages, page.Open(x.e, query.MarketPage(x.e.API, x.q, offset)))
}

// all is what the pages hold, in order.
func (x *search) all() []api.MarketSkill {
	x.opened.Get()
	var out []api.MarketSkill
	for _, p := range x.pages {
		out = append(out, p.State().Data...)
	}
	return out
}

// found is a row of the table or, with At -1, its end, which is made anew as
// the numbers under it change: being in view is what asks for more, so a page
// that arrives while the reader waits at the bottom is followed by the next.
type found struct {
	At       int
	Skill    api.MarketSkill
	Total    int
	Shown    int
	Fetching bool   // the next page
	Failed   string // why it did not come
}

func (x *search) rows() []found {
	all := x.all()
	n := min(x.shown.Get(), len(all))
	out := make([]found, n, n+1)
	for i := range out {
		out[i] = found{At: i, Skill: all[i]}
	}
	end := found{At: -1, Total: len(all), Shown: n}
	end.Fetching, end.Failed = x.nextPage()
	return append(out, end)
}

// more runs as the end comes into view: it shows the next batch, and asks
// for the next page once fewer than a page's worth are left unshown.
func (x *search) more() {
	total, before := len(x.all()), x.shown.Peek()
	if before >= total || x.pages[0].State().Fetching {
		return
	}
	x.shown.Set(min(before+batch, total))
	last := x.pages[len(x.pages)-1].State()
	if total-before >= fetchSize || !last.HasData {
		return
	}
	if offset, ok := query.NextMarketOffset(last.Data, total); ok {
		x.open(offset)
		x.opened.Set(len(x.pages))
	}
}

// nextPage reports a page after the first that has not arrived: fetching it, or
// why it failed.
func (x *search) nextPage() (fetching bool, failed string) {
	x.opened.Get()
	if len(x.pages) < 2 {
		return false, ""
	}
	last := x.pages[len(x.pages)-1].State()
	switch {
	case last.HasData:
		return false, ""
	case last.Fetching || last.Err == nil:
		return true, ""
	}
	return false, last.Err.Error()
}

func (x *search) status() string {
	first := x.pages[0].State()
	switch {
	case first.HasData && len(first.Data) == 0:
		return "empty"
	case first.HasData:
		return "table"
	case first.Err != nil && !first.Fetching:
		return "error"
	}
	return "loading"
}

// results is /skills-sh/search (search.tsx).
func results(e *page.Env, locks *installed, in *installer, q string) {
	x := &search{e: e, q: q, shown: ui.NewSignal(batch), opened: ui.NewSignal(1)}
	x.open(0)
	ui.OnCleanup(func() {
		for _, p := range x.pages {
			p.Close()
		}
	})
	text := ui.NewSignal(q)
	ui.Row().Style(s.PaddingBottom(kit.Space4), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		title(e, kit.TextLg, kit.LineLg)
		searchRow(e, text, func(next string) {
			if next != x.q {
				e.Router.Replace(searchURL(next))
				return
			}
			x.shown.Set(batch)
		})
	})
	locks.notice()
	ui.DynamicOn(x.status, func(status string) {
		switch status {
		case "loading":
			ui.Row().Style(s.Justify(s.Center), s.PaddingY(kit.Space12)).Children(func() { kit.Spinner(32) })
		case "error":
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Dynamic(func() {
					if err := x.pages[0].State().Err; err != nil {
						page.LoadError(e, err.Error(), x.pages[0].Refetch)
					}
				})
			})
		case "empty":
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(kit.Space2)).Children(func() {
				kit.Icon("MagnifyingGlass", 32, kit.Muted)
				kit.Text(e.T.T("noResults"), kit.TextSm, kit.LineSm, kit.Muted)
			})
		case "table":
			x.table(locks, in)
		}
	})
}

// cell is one of four equal columns: the widths the React page asks for sit in a
// header that react-virtuoso never renders.
func cell() ui.Element {
	return ui.Row().Style(s.Width(s.Percent(25)), s.PaddingX(kit.Space2), s.PaddingY(kit.Space2), s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true), s.MinWidth(s.Px(0))).
		Role(ui.RoleCell)
}

// wrapped is text that breaks in its cell, whose row grows with it.
func wrapped(text string, color s.Color) ui.Element {
	return kit.Text(text, kit.TextSm, kit.LineSm, color).Style(s.Shrink(1), s.MinWidth(s.Px(0)))
}

func (x *search) table(locks *installed, in *installer) {
	t := x.e.T
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch)).Role(ui.RoleTable).Label("skills.sh").Children(func() {
		ui.Row().Style(s.Height(rowHeight), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border), s.Align(s.Center)).Role(ui.RoleRow).Children(func() {
			for _, name := range []string{t.T("name"), t.T("installs"), t.T("source"), ""} {
				cell().Role(ui.RoleColumnHeader).Children(func() {
					kit.Line(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
				})
			}
		})
		compact := compactNumber(t)
		list := ui.List(x.rows, func(f found) int { return f.At }, func(f found, _ ui.ListRow) {
			if f.At < 0 {
				x.end(f)
				return
			}
			skill := f.Skill
			ui.Row().Style(s.MinHeight(rowHeight), s.BorderWidth(0, 0, 1, 0), s.BorderColor(kit.Border), s.Align(s.Center)).Role(ui.RoleRow).Children(func() {
				cell().Children(func() {
					wrapped(skill.Name, kit.Foreground).Style(s.FontWeight(s.Medium))
					ui.Show(func() bool { return locks.has(skill.Source, skill.Name) }, func() { installedChip(x.e) })
				})
				cell().Children(func() { wrapped(compact(skill.Installs), kit.Muted) })
				cell().Children(func() { wrapped(skill.Source, kit.Muted) })
				cell().Children(func() {
					kit.Button(kit.Tertiary, kit.ButtonSm, "", t.T("install"), func() { in.show(skill) })
				})
			})
		})
		list.Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)))
	})
}

func (x *search) end(f found) {
	x.e.Post(x.more)
	switch {
	case f.Fetching:
		ui.Row().Style(s.Justify(s.Center), s.PaddingY(kit.Space3)).Children(func() { kit.Spinner(kit.Space4) })
	case f.Failed != "":
		ui.Column().Style(s.Align(s.Center), s.PaddingY(kit.Space2)).Children(func() {
			page.LoadError(x.e, f.Failed, x.pages[len(x.pages)-1].Refetch)
		})
	default:
		ui.Box().Style(s.Height(1))
	}
}

// unit is a step of the compact notation: from of one is worth name.
type unit struct {
	from float64
	name string
}

var units = map[string][]unit{
	"en":      {{1e3, "K"}, {1e6, "M"}, {1e9, "B"}, {1e12, "T"}},
	"zh-Hans": {{1e4, "万"}, {1e8, "亿"}, {1e12, "万亿"}},
	"zh-Hant": {{1e4, "萬"}, {1e8, "億"}, {1e12, "兆"}},
}

// compactNumber is Intl.NumberFormat's short compact notation in the language
// of t: two significant digits below ten of a unit, whole numbers above.
func compactNumber(t i18n.Table) func(int64) string {
	steps := units[language(t)]
	return func(n int64) string {
		at := -1
		for i, u := range steps {
			if float64(n) >= u.from {
				at = i
			}
		}
		for at >= 0 {
			v := float64(n) / steps[at].from
			digits := 0
			if v < 10 {
				digits = 1
			}
			text := strconv.FormatFloat(roundHalfUp(v, digits), 'f', digits, 64)
			// Rounding may have reached the next unit, as 999,999 does.
			if next := at + 1; next < len(steps) && roundHalfUp(v, digits)*steps[at].from >= steps[next].from {
				at = next
				continue
			}
			return strings.TrimSuffix(text, ".0") + steps[at].name
		}
		// Below the first unit: 9,999 of them round up into it.
		return strconv.FormatInt(n, 10)
	}
}

func roundHalfUp(v float64, digits int) float64 {
	scale := 1.0
	if digits == 1 {
		scale = 10
	}
	return float64(int64(v*scale+.5)) / scale
}

// language is the table's, told by a word each spells its own way: a Table
// does not say.
func language(t i18n.Table) string {
	for _, lang := range []string{"zh-Hans", "zh-Hant"} {
		if t.T("installs") == i18n.Load(lang).T("installs") {
			return lang
		}
	}
	return "en"
}
