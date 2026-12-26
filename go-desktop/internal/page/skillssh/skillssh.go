// Package skillssh is the skills.sh pages (pages/skills-sh): /skills-sh and
// /skills-sh/search?q=, which r.Match and r.Query("q") tell apart.
package skillssh

import (
	_ "embed"
	"strings"
	"unicode/utf16"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// A copy of crates/desktop/src/data/featured-skills.json, which a test keeps
// equal to it: a module cannot embed a file outside itself.
//
//go:embed featured-skills.json
var featuredJSON []byte

var featured = func() []logic.FeaturedSkill {
	// A malformed catalog must not take the page down.
	list, _ := logic.ParseFeaturedCatalog(featuredJSON)
	return list
}()

// installed is what the locks say is installed, of the machine and of every
// project.
type installed struct {
	e        *page.Env
	global   *page.Query[api.GlobalSkillLockResponse]
	projects []*page.Query[api.ProjectSkillLockResponse]
}

// open starts reading the locks. It is part of the page's own body.
func (l *installed) open() {
	l.global = page.Use(l.e, query.GlobalSkillLock(l.e.API))
	paths := func() string {
		var all []string
		for _, p := range l.e.Projects() {
			all = append(all, p.Path)
		}
		return strings.Join(all, "\x00")
	}
	kit.DynamicOn(paths, func(string) {
		l.projects = nil
		for _, p := range l.e.Projects() {
			l.projects = append(l.projects, page.Use(l.e, query.ProjectSkillLock(l.e.API, p.Path)))
		}
		// What shows read the set before these queries were there.
		l.e.Post(nil)
	})
}

func (l *installed) set() map[string]bool {
	var refs []logic.InstalledSkillRef
	for _, x := range l.global.State().Data.Skills {
		refs = append(refs, logic.InstalledSkillRef{Source: x.Source, Name: x.Name})
	}
	for _, q := range l.projects {
		for _, x := range q.State().Data.Skills {
			refs = append(refs, logic.InstalledSkillRef{Source: x.Source, Name: x.Name})
		}
	}
	return logic.BuildInstalledSet(refs)
}

func (l *installed) has(source, name string) bool {
	return logic.IsSkillInstalled(l.set(), source, name)
}

// failure is why a lock could not be read, "" when all were.
func (l *installed) failure() string {
	if err := l.global.State().Err; err != nil {
		return err.Error()
	}
	for _, q := range l.projects {
		if err := q.State().Err; err != nil {
			return err.Error()
		}
	}
	return ""
}

func (l *installed) retry() {
	if l.global.State().Err != nil {
		l.global.Refetch()
	}
	for _, q := range l.projects {
		if q.State().Err != nil {
			q.Refetch()
		}
	}
}

// notice says that the "installed" marks cannot be trusted, where the React
// page just leaves them out.
func (l *installed) notice() {
	kit.DynamicOn(l.failure, func(reason string) {
		if reason != "" {
			page.LoadError(l.e, reason, l.retry).Style(s.MarginBottom(kit.Space3), s.AlignSelf(s.Start))
		}
	})
}

// searchable is the trimmed query, and whether it is long enough for skills.sh:
// two UTF-16 units, as the browser counts.
func searchable(q string) (string, bool) {
	q = strings.TrimSpace(q)
	return q, len(utf16.Encode([]rune(q))) >= 2
}

func searchURL(q string) string { return "/skills-sh/search?q=" + api.EncodeURIComponent(q) }

// searchRow is the search field and its button. Enter and the button call
// search with a query that is long enough.
func searchRow(e *page.Env, text *ui.Signal[string], search func(q string)) {
	submit := func() {
		if q, ok := searchable(text.Peek()); ok {
			search(q)
		}
	}
	ui.Row().Style(s.Gap(kit.Space2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Row().Style(s.Width(400), s.NoShrink(true)).Children(func() {
			_, in := kit.SearchField(text, e.T.T("searchMarketSkillsPlaceholder"))
			in.Label(e.T.T("searchMarketSkills"))
			in.OnSubmit(submit)
		})
		kit.Button(kit.Primary, kit.ButtonMd, "", e.T.T("search"), submit).Disabled(func() bool {
			_, ok := searchable(text.Get())
			return !ok
		})
	})
}

// title is the "skills.sh" of the headers.
func title(e *page.Env, size, line float32) {
	kit.Text("skills.sh", size, line, kit.Foreground).Style(
		s.FontWeight(s.Medium), s.LetterSpacing(-.025*size), s.Cursor(s.CursorDefault),
	).Role(ui.RoleHeading).Tooltip(e.T.T("dataFromSkillsSh"))
}

// installedChip marks what a lock already has.
func installedChip(e *page.Env) {
	// 16 high and unpadded, where kit.TextChip is 20: React's holds a text-xs
	// span, not the plain text HeroUI wraps in its own label.
	kit.Chip(kit.DefaultSoft, kit.LineXS).Children(func() {
		kit.Line(e.T.T("installed"), kit.TextXS, kit.LineXS, kit.Success).Style(s.FontWeight(s.Medium))
	})
}

// View makes the page.
func View(e *page.Env, r *ui.Route) {
	locks := &installed{e: e}
	in := newInstaller(e)
	ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinHeight(s.Px(0)), s.Align(s.Stretch), s.Padding(kit.Space6), s.Overflow(s.Clip)).Children(func() {
		locks.open()
		if r.Match("/skills-sh/search") {
			// The same page shows every query.
			kit.DynamicOn(func() string { return r.Query("q") }, func(q string) {
				// Too short to search, the app goes back to the market.
				if _, ok := searchable(q); ok {
					results(e, locks, in, q)
				}
			})
			return
		}
		market(e, locks, in)
	})
	in.dialog()
}
