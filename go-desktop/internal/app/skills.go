package app

// The skills page's data: its queries, what they hold, its URL state and the
// actions on a skill.

import (
	"net/url"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	skillui "github.com/audichuang/aghub/go-desktop/internal/page/skills"
)

// scopeKey is what ?scope= resolves to; a project scope with no path is one
// whose path is not among the projects, which must not read global data.
type scopeKey struct{ scope, path string }

func (k scopeKey) ready() bool { return k.scope == "global" || k.path != "" }

type skillsQueries struct {
	skills   *page.Query[[]api.SkillResponse]
	global   *page.Query[api.GlobalSkillLockResponse]
	project  *page.Query[api.ProjectSkillLockResponse]
	updates  *page.Query[[]api.SkillUpdateResponse]
	stars    *page.Query[[]string]
	tags     *page.Query[logic.SkillTags]
	withheld *page.Query[[]api.SkillResponse]
	repairs  *page.Query[api.RepairResponse]
	sources  *page.Query[api.SourcesListResponse]
}

// skillsPage is /skills, with ?scope=, and ?skill= or ?source=.
func (m *Model) skillsPage(r *ui.Route) {
	// The search, the filters and an open form are lost on leaving, as in the
	// React app.
	m.query, m.agent = ui.NewSignal(""), ui.NewSignal("")
	m.panelMode, m.importing = ui.NewSignal(""), false
	m.selected = ui.NewSignal(ui.Untrack(func() string { return r.Query("skill") }))
	ui.Watch(func() string { return r.Query("skill") }, func(name, _ string) { m.selected.Set(name) })
	m.source = ui.NewSignal(ui.Untrack(func() string { return r.Query("source") }))
	ui.Watch(func() string { return r.Query("source") }, func(name, _ string) { m.source.Set(name) })
	m.tagFilter = ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])
	m.list = m.skillListView()
	ui.OnCleanup(func() { m.q, m.list, m.wantUpdates = nil, nil, false })

	scope := func() scopeKey { return scopeOf(r.Query("scope"), m.env.Projects()) }
	kit.DynamicOn(scope, func(k scopeKey) {
		// A checked name does not carry over to another data root.
		m.sel, m.multi = page.NewSelection(), ui.NewSignal(false)
		m.bind(k)
		// Only an update check, not a reload of the list, offers the hint.
		ui.Watch(m.hintDue, func(due, _ bool) {
			if due {
				m.speedHint()
			}
		})
		// Made before the columns: the detail keeps the one it is made with, and a
		// cached list shows it at once.
		m.dialogs = skillui.New(m.env)
		kit.DynamicOn(func() bool { m.version.Get(); return m.fatal() != nil }, func(failed bool) {
			if failed {
				m.loadFailed()
				return
			}
			m.skillsColumns()
		})
		// A dialog is about one data root and does not follow to another.
		m.dialogs.View()
		m.unreachedOpen = ui.NewSignal(false)
		m.env.UnreachedDialog(m.unreachedOpen, func() (string, string) { return k.scope, k.path })
		if do := m.onceShown; do != nil {
			m.onceShown = nil
			m.env.Post(do)
		}
	})
}

// bind opens the queries of one scope, for as long as it shows.
func (m *Model) bind(k scopeKey) {
	a, e := m.api, m.env
	q := &skillsQueries{}
	m.q, m.scope = q, k
	m.skills, m.lock, m.updates, m.haveLock = nil, nil, nil, false

	list := query.SkillList(a, k.scope, k.path)
	list.Disabled = !k.ready()
	q.skills = page.Use(e, list)
	if k.scope == "global" {
		q.global = page.Use(e, query.GlobalSkillLock(a))
	} else {
		lock := query.ProjectSkillLock(a, k.path)
		lock.Disabled = !k.ready()
		q.project = page.Use(e, lock)
	}
	checks := query.UpdateChecks(a, k.scope, k.path, false, nil)
	checks.Disabled = !k.ready()
	q.updates = page.Use(e, checks)
	q.stars = page.Use(e, query.StarredSkills(e.Store))
	q.tags = page.Use(e, query.SkillTags(e.Store))
	sources := query.SkillSources(a, k.scope, k.path)
	sources.Disabled = !k.ready()
	q.sources = page.Use(e, sources)
	withheld := query.WithheldSkills(a, k.scope, k.path)
	q.withheld = page.Use(e, withheld)
	q.repairs = page.Use(e, query.RepairPreview(a, k.scope, k.path))
	m.readLastCheck()
	// A file that cannot be read hides no hint; writing to it says why.
	m.hints = logic.Hints{}
	_, _ = m.env.Store.Get(logic.HintsKey, &m.hints)
	ui.Untrack(func() bool { m.sync(); return true })
}

// sync copies what the queries hold into the fields the page reads.
func (m *Model) sync() {
	q := m.q
	if q == nil {
		return
	}
	m.agents = m.env.Agents()

	skills := q.skills.Observer.State()
	m.skills, m.loadingSkills, m.skillsErr = skills.Data, skills.Fetching, skills.Err
	if !m.scope.ready() {
		m.skills = []api.SkillResponse{}
	}
	m.groups = page.GroupSkills(m.skills, m.agents.Usable)

	var entries []skillui.LockEntry
	var answered, fetching bool
	var lockErr error
	if q.global != nil {
		s := q.global.Observer.State()
		answered, fetching, lockErr = s.HasData, s.Fetching, s.Err
		entries = skillui.GlobalEntries(s.Data)
	} else {
		s := q.project.Observer.State()
		answered, fetching, lockErr = s.HasData || !m.scope.ready(), s.Fetching, s.Err
		entries = skillui.ProjectEntries(s.Data)
	}
	m.lock, m.haveLock, m.loadingLock, m.lockErr = entries, answered, !answered && fetching, lockErr

	updates := q.updates.Observer.State()
	m.updates, m.checking, m.updateErr = updates.Data, updates.Fetching, updates.Err
	m.checkedAt = updates.UpdatedAt
	m.tags = q.tags.Observer.State().Data
	m.withheld = len(q.withheld.Observer.State().Data)
	repairs := q.repairs.Observer.State()
	m.repairs = logic.MigrationBannerModel(repairs.Data, repairs.HasData && repairs.Err == nil).Rows
	m.starred = map[string]bool{}
	for _, name := range q.stars.Observer.State().Data {
		m.starred[name] = true
	}

}

// fatal is why the skills page has nothing to show, nil when it has.
func (m *Model) fatal() error {
	switch {
	case m.skills == nil && m.skillsErr != nil:
		return m.skillsErr
	case !m.haveLock && m.lockErr != nil:
		// Without the lock every skill would claim an unrecorded source.
		return m.lockErr
	}
	return nil
}

// refresh asks again for everything the page shows.
func (m *Model) refresh() { m.env.Queries.Refetch(query.Key{"skills"}) }

// selectSkill puts the skill in the URL, keeping the scope.
func (m *Model) selectSkill(name string) {
	// Whatever else holds the panel gives it up, or the press reads as dead.
	m.panelMode.Set("")
	m.importing = false
	m.replaceSkills(url.Values{"skill": {name}})
}

// replaceSkills puts v in the URL, keeping the scope.
func (m *Model) replaceSkills(v url.Values) {
	if v == nil {
		v = url.Values{}
	}
	if scope := m.env.Router.Query("scope"); scope != "" {
		v.Set("scope", scope)
	}
	target := "/skills"
	if len(v) > 0 {
		target += "?" + v.Encode()
	}
	m.env.Router.Replace(target)
}

// selectScope changes the page's data root, which clears the selection.
func (m *Model) selectScope(scope, path string) {
	target := "/skills"
	if scope == "project" {
		target += "?" + url.Values{"scope": {logic.SerializeScopeParam(scope, path)}}.Encode()
	}
	m.env.Router.Replace(target)
}
