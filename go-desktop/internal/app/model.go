// Package app is the native window: the frame, the sidebar and the skills
// page, over the data of an aghub-api.
package app

import (
	"context"
	"net/url"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

// Model is the state of a window. Its fields are read and written on the UI
// thread; every change of one bumps the version the view follows.
type Model struct {
	t   i18n.Table
	api *api.Client

	version  *ui.Signal[int]
	query    *ui.Signal[string]
	selected *ui.Signal[string]
	agent    *ui.Signal[string] // the agent filter; "" shows all
	post     func(func())

	ready   bool // agents, availability and the disabled set arrived
	offline error
	agents  []api.Agent
	usable  map[string]bool

	skills        []api.Skill
	groups        []group
	loadingSkills bool
	lock          []api.LockEntry
	loadingLock   bool
	updates       []api.Update
	checking      bool
	usage         []api.Usage

	detailPath   string
	content      string
	tree         *api.TreeNode
	collapsed    map[string]bool
	starred      map[string]bool // shortcut: lives as long as the window, persist with the store port
	allLocations bool
	showContent  *ui.Signal[bool]
	showFiles    *ui.Signal[bool]
}

// New returns the state of a window reading from client, in the language of t.
// selected, when not empty, is the skill it opens on.
func New(client *api.Client, t i18n.Table, selected string) *Model {
	return &Model{
		t: t, api: client,
		version:     ui.NewSignal(0),
		query:       ui.NewSignal(""),
		selected:    ui.NewSignal(selected),
		agent:       ui.NewSignal(""),
		showContent: ui.NewSignal(false),
		showFiles:   ui.NewSignal(false),
		usable:      map[string]bool{},
		collapsed:   map[string]bool{},
		starred:     map[string]bool{},
	}
}

// Loaded reports that nothing is being fetched.
func (m *Model) Loaded() bool {
	return m.offline != nil || m.ready && !m.loadingSkills && !m.loadingLock && !m.checking
}

func (m *Model) changed() { m.version.Set(m.version.Peek() + 1) }

// update applies a change on the UI thread.
func (m *Model) update(fn func()) {
	m.post(func() {
		fn()
		m.changed()
	})
}

// load reads the agents first, as the React app mounts its pages only once it
// knows them, then everything the skills page shows.
func (m *Model) load() {
	m.offline, m.ready = nil, false
	m.loadingSkills, m.loadingLock, m.checking = true, true, true
	m.changed()
	go func() {
		ctx := context.Background()
		var agents []api.Agent
		var avail []api.Availability
		var disabled api.Disabled
		err := m.api.Get(ctx, "agents", nil, &agents)
		if api.Unreachable(err) {
			m.update(func() { m.offline = err })
			return
		}
		// An answered failure leaves a list empty, as react-query's
		// default does in the React app (see FINDINGS.md).
		_ = m.api.Get(ctx, "agents/availability", nil, &avail)
		_ = m.api.Get(ctx, "agents/disabled", nil, &disabled)
		m.update(func() {
			m.ready, m.agents = true, agents
			off := map[string]bool{}
			for _, id := range disabled.Agents {
				off[id] = true
			}
			m.usable = map[string]bool{}
			for _, a := range avail {
				if a.IsAvailable && !off[a.ID] {
					m.usable[a.ID] = true
				}
			}
		})
		m.refresh()
	}()
}

// refresh reads the skills, their lock, the update check and the usage, each
// shown as it arrives. It may be called from any goroutine.
func (m *Model) refresh() {
	ctx := context.Background()
	global := url.Values{"scope": {"global"}}
	m.update(func() { m.loadingSkills, m.checking = true, true })
	go func() {
		var skills []api.Skill
		err := m.api.Get(ctx, "agents/all/skills", url.Values{"scope": {"global"}, "include_managed": {"false"}}, &skills)
		m.update(func() {
			m.loadingSkills = false
			if err == nil {
				m.skills = skills
			}
			m.groups = groupByName(m.skills, m.usable)
		})
	}()
	go func() {
		var lock api.Lock
		err := m.api.Get(ctx, "skills/lock/global", nil, &lock)
		m.update(func() {
			m.loadingLock = false
			if err == nil {
				m.lock = lock.Skills
			}
		})
	}()
	go func() {
		var updates []api.Update
		err := m.api.Get(ctx, "skills/check-updates", global, &updates)
		m.update(func() {
			m.checking = false
			if err == nil {
				m.updates = updates
			}
		})
	}()
	go func() {
		var usage []api.Usage
		if m.api.Get(ctx, "skills/usage", nil, &usage) == nil {
			m.update(func() { m.usage = usage })
		}
	}()
}

// loadDetail reads the SKILL.md and the file tree of the skill at path.
func (m *Model) loadDetail(path string) {
	m.detailPath, m.content, m.tree = path, "", nil
	m.allLocations = false
	m.showContent.Set(false)
	m.showFiles.Set(false)
	m.changed()
	if path == "" {
		return
	}
	q := url.Values{"path": {path}, "scope": {"global"}}
	// An answer for a skill no longer shown is dropped.
	apply := func(fn func()) {
		m.update(func() {
			if m.detailPath == path {
				fn()
			}
		})
	}
	go func() {
		var content string
		if m.api.Get(context.Background(), "skills/content", q, &content) == nil {
			apply(func() { m.content = content })
		}
	}()
	go func() {
		var tree api.TreeNode
		if m.api.Get(context.Background(), "skills/tree", q, &tree) == nil {
			apply(func() { m.tree = &tree })
		}
	}()
}

// send posts to the API off the UI thread.
func (m *Model) send(path string, body any) {
	// shortcut: a failure is silent, report it once the toast component is in kit.
	go func() { _ = m.api.Post(context.Background(), path, body) }()
}
