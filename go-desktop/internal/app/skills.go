package app

// The skills page's data: its queries, what they hold, its URL state and the
// actions on a skill.

import (
	"bytes"
	"encoding/json"
	"io"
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
	usage    *page.Query[[]api.SkillUsageResponse]
	stars    *page.Query[[]string]
	editors  *page.Query[[]api.ToolInfoDto]
	prefs    *page.Query[logic.IntegrationPreferences]
	content  *page.Query[string]
	tags     *page.Query[logic.SkillTags]
	withheld *page.Query[[]api.SkillResponse]
	repairs  *page.Query[api.RepairResponse]
	tree     *page.Query[api.SkillTreeNodeResponse]
}

// skillsPage is /skills, with ?scope=, and ?skill= or ?source=.
func (m *Model) skillsPage(r *ui.Route) {
	// The search and the filters are lost on leaving, as in the React app.
	m.query, m.agent = ui.NewSignal(""), ui.NewSignal("")
	m.selected = ui.NewSignal(ui.Untrack(func() string { return r.Query("skill") }))
	ui.Watch(func() string { return r.Query("skill") }, func(name, _ string) { m.selected.Set(name) })
	m.source = ui.NewSignal(ui.Untrack(func() string { return r.Query("source") }))
	ui.Watch(func() string { return r.Query("source") }, func(name, _ string) { m.source.Set(name) })
	m.tagFilter = ui.NewSignalFunc[[]string](nil, slices.Equal[[]string])
	m.list = m.skillListView()
	ui.OnCleanup(func() { m.q, m.list = nil, nil })

	scope := func() scopeKey { return scopeOf(r.Query("scope"), m.env.Projects()) }
	ui.DynamicOn(scope, func(k scopeKey) {
		// A checked name does not carry over to another data root.
		m.sel, m.multi = page.NewSelection(), ui.NewSignal(false)
		m.bind(k)
		// Only an update check, not a reload of the list, offers the hint.
		ui.Watch(m.hintDue, func(due, _ bool) {
			if due {
				m.speedHint()
			}
		})
		// The detail follows whatever skill the panel is showing.
		ui.Watch(m.activePath, func(path, _ string) {
			if path != m.detailPath {
				m.loadDetail(path)
			}
		})
		ui.DynamicOn(func() bool { m.version.Get(); return m.fatal() != nil }, func(failed bool) {
			if failed {
				m.loadFailed()
				return
			}
			m.skillsColumns()
		})
		// A dialog is about one data root and does not follow to another.
		m.dialogs = skillui.New(m.env)
		m.dialogs.View()
	})
}

// bind opens the queries of one scope, for as long as it shows.
func (m *Model) bind(k scopeKey) {
	a, e := m.api, m.env
	q := &skillsQueries{}
	m.q, m.scope = q, k
	m.skills, m.lock, m.updates, m.haveLock = nil, nil, nil, false
	m.detailPath, m.content, m.tree, m.contentErr, m.treeErr, m.actionErr = "", "", nil, nil, nil, nil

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
	q.usage = page.Use(e, query.SkillUsage(a))
	q.stars = page.Use(e, query.StarredSkills(e.Store))
	q.editors = page.Use(e, query.CodeEditors(a))
	q.prefs = page.Use(e, query.IntegrationPreferences(e.Store))
	q.tags = page.Use(e, query.SkillTags(e.Store))
	withheld := query.WithheldSkills(a, k.scope, k.path)
	q.withheld = page.Use(e, withheld)
	q.repairs = page.Use(e, query.RepairPreview(a, k.scope, k.path))
	m.readLastCheck()
	ui.OnCleanup(m.closeDetail)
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

	var entries []lockEntry
	var answered, fetching bool
	var lockErr error
	if q.global != nil {
		s := q.global.Observer.State()
		answered, fetching, lockErr = s.HasData, s.Fetching, s.Err
		for _, x := range s.Data.Skills {
			hash := x.SkillFolderHash
			if x.ContentHash != nil && *x.ContentHash != "" {
				hash = *x.ContentHash
			}
			entries = append(entries, lockEntry{x.Name, x.Source, x.SourceType, x.SourceURL, hash, deref(x.SkillPath)})
		}
	} else {
		s := q.project.Observer.State()
		answered, fetching, lockErr = s.HasData || !m.scope.ready(), s.Fetching, s.Err
		for _, x := range s.Data.Skills {
			entries = append(entries, lockEntry{Name: x.Name, Source: x.Source, SourceType: x.SourceType, Hash: x.ComputedHash})
		}
	}
	m.lock, m.haveLock, m.loadingLock, m.lockErr = entries, answered, !answered && fetching, lockErr

	updates := q.updates.Observer.State()
	m.updates, m.checking, m.updateErr = updates.Data, updates.Fetching, updates.Err
	m.checkedAt = updates.UpdatedAt
	m.tags = q.tags.Observer.State().Data
	m.withheld = len(q.withheld.Observer.State().Data)
	repairs := q.repairs.Observer.State()
	m.repairs = logic.MigrationBannerModel(repairs.Data, repairs.HasData && repairs.Err == nil).Rows
	m.usage = q.usage.Observer.State().Data
	m.starred = map[string]bool{}
	for _, name := range q.stars.Observer.State().Data {
		m.starred[name] = true
	}

	m.editor = q.prefs.Observer.State().Data.CodeEditor
	if m.editor == "" {
		editors := q.editors.Observer.State().Data
		if i := slices.IndexFunc(editors, func(t api.ToolInfoDto) bool { return t.Installed }); i >= 0 {
			m.editor = editors[i].ID
		}
	}

	if q.content != nil {
		content := q.content.Observer.State()
		m.content, m.contentErr = content.Data, nil
		if !content.HasData {
			m.contentErr = content.Err
		}
		tree := q.tree.Observer.State()
		m.tree, m.treeErr = nil, nil
		if tree.HasData {
			m.tree = &tree.Data
		} else {
			m.treeErr = tree.Err
		}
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

func (m *Model) closeDetail() {
	if m.q == nil || m.q.content == nil {
		return
	}
	m.q.content.Close()
	m.q.tree.Close()
	m.q.content, m.q.tree = nil, nil
}

// loadDetail reads the SKILL.md and the file tree of the skill at path.
func (m *Model) loadDetail(path string) {
	m.closeDetail()
	m.detailPath, m.content, m.tree = path, "", nil
	m.contentErr, m.treeErr, m.actionErr = nil, nil, nil
	m.allLocations = false
	m.showContent.Set(false)
	m.showFiles.Set(false)
	if path != "" && m.q != nil {
		m.q.content = page.Open(m.env, query.SkillContent(m.api, path, m.scope.scope, m.scope.path))
		m.q.tree = page.Open(m.env, query.SkillTree(m.api, path, m.scope.scope, m.scope.path))
		m.sync()
	}
	m.changed()
}

// selectSkill puts the skill in the URL, keeping the scope.
func (m *Model) selectSkill(name string) {
	// Whatever else holds the panel gives it up, or the press reads as dead.
	m.panelMode.Set("")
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

func (m *Model) toggleStar(name string) {
	if err := m.env.Queries.ToggleSkillStar(m.env.Store, name); err != nil {
		m.env.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: m.t.T("favoriteSaveError"), Description: err.Error()})
	}
}

// openFolder shows the folder of the skill at skillPath in the file manager.
func (m *Model) openFolder(skillPath string) {
	m.actionErr = nil
	m.changed()
	shown := m.detailPath
	go func() {
		if why := m.postOpen(skillPath); why != "" {
			m.update(func() {
				if m.detailPath == shown {
					m.actionErr = &failure{m.t.T("openFolder"), why, func() { m.openFolder(skillPath) }}
				}
			})
		}
	}()
}

// postOpen returns why skills/open did not work, "" when it did. It reads the
// body itself: the route answers 200 with the reason as text when it fails
// (Rocket's Result<(), String>), so the status says nothing.
func (m *Model) postOpen(skillPath string) string {
	body, err := json.Marshal(map[string]string{"skill_path": skillPath})
	if err != nil {
		return err.Error()
	}
	res, err := m.api.HTTP.Post(m.api.Base+"/skills/open", "application/json", bytes.NewReader(body))
	if err != nil {
		return reason(err)
	}
	defer res.Body.Close()
	text, err := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	switch {
	case err != nil:
		return err.Error()
	case len(text) > 0:
		return string(text)
	case res.StatusCode >= 300:
		return res.Status
	}
	return ""
}
