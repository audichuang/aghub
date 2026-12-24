// Package app is the native window: the frame, the sidebar and the skills
// page, over the data of an aghub-api.
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	haveLock      bool // a lock answered at least once
	updates       []api.Update
	checking      bool
	usage         []api.Usage

	// A failed read is kept until it is tried again, so it never passes for
	// an empty answer.
	loadErr   error // agents, availability or the disabled set
	skillsErr error
	lockErr   error
	updateErr error

	detailPath   string
	content      string
	contentErr   error
	tree         *api.TreeNode
	treeErr      error
	actionErr    *failure // the last action of the detail that did not work
	collapsed    map[string]bool
	starred      map[string]bool // shortcut: lives as long as the window, persist with the store port
	allLocations bool
	showContent  *ui.Signal[bool]
	showFiles    *ui.Signal[bool]
}

// failure is an action that did not work, named by the string of its button.
type failure struct {
	title, reason string
	retry         func()
}

// fatal is why the skills page has nothing to show, nil when it has.
func (m *Model) fatal() error {
	switch {
	case m.loadErr != nil:
		return m.loadErr
	case m.skills == nil && m.skillsErr != nil:
		return m.skillsErr
	case !m.haveLock && m.lockErr != nil:
		// Without the lock every skill would claim an unrecorded source.
		return m.lockErr
	}
	return nil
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
	m.loadErr, m.skillsErr, m.lockErr, m.updateErr = nil, nil, nil, nil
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
		if err == nil {
			err = m.api.Get(ctx, "agents/availability", nil, &avail)
		}
		if err == nil {
			err = m.api.Get(ctx, "agents/disabled", nil, &disabled)
		}
		if err != nil {
			// Going on would show every skill as not installed.
			m.update(func() {
				m.ready, m.loadErr = true, err
				m.loadingSkills, m.loadingLock, m.checking = false, false, false
			})
			return
		}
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
	m.update(func() {
		m.loadingSkills, m.checking = true, true
		m.loadingLock = !m.haveLock
		m.skillsErr, m.lockErr, m.updateErr = nil, nil, nil
	})
	go func() {
		var skills []api.Skill
		err := m.api.Get(ctx, "agents/all/skills", url.Values{"scope": {"global"}, "include_managed": {"false"}}, &skills)
		m.update(func() {
			m.loadingSkills, m.skillsErr = false, err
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
			m.loadingLock, m.lockErr = false, err
			if err == nil {
				m.lock, m.haveLock = lock.Skills, true
			}
		})
	}()
	go func() {
		var updates api.Updates
		err := m.api.Get(ctx, "skills/check-updates", global, &updates)
		m.update(func() {
			m.checking, m.updateErr = false, err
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
	m.contentErr, m.treeErr, m.actionErr = nil, nil, nil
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
		err := m.api.Get(context.Background(), "skills/content", q, &content)
		apply(func() { m.content, m.contentErr = content, err })
	}()
	go func() {
		var tree api.TreeNode
		err := m.api.Get(context.Background(), "skills/tree", q, &tree)
		apply(func() {
			if m.treeErr = err; err == nil {
				m.tree = &tree
			}
		})
	}()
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
