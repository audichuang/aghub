// Package app is the native window: the frame, the sidebar, the routes and the
// skills page, over the data of an aghub-api. The other pages are under
// internal/page.
package app

import (
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	skillui "github.com/audichuang/aghub/go-desktop/internal/page/skills"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

// Model is the state of a window. Its fields are read and written on the UI
// thread; every change of one bumps the version the view follows.
type Model struct {
	env *page.Env
	t   i18n.Table
	api *api.Client

	version  *ui.Signal[int]
	offline  error // set while no aghub-api answers
	storeErr error // the preferences file could not be brought up to date

	// The rest is the skills page, made anew each time it shows.
	query    *ui.Signal[string]
	selected *ui.Signal[string] // follows ?skill=
	agent    *ui.Signal[string] // the agent filter; "" shows all
	list     *page.TaggedSkillList
	dialogs  *skillui.Dialogs
	q        *skillsQueries // nil while the page is not shown
	scope    scopeKey

	// What the queries hold, copied by sync.
	agents        page.Agents
	skills        []api.SkillResponse
	groups        []group
	loadingSkills bool
	lock          []lockEntry
	loadingLock   bool
	haveLock      bool // a lock answered at least once
	updates       []api.SkillUpdateResponse
	checking      bool
	usage         []api.SkillUsageResponse
	starred       map[string]bool

	// A failed read is kept until it is tried again, so it never passes for
	// an empty answer.
	skillsErr error
	lockErr   error
	updateErr error

	detailPath   string
	content      string
	contentErr   error
	tree         *api.SkillTreeNodeResponse
	treeErr      error
	actionErr    *failure // the last action of the detail that did not work
	allLocations bool
	applying     string // the skill whose update is being applied
	applyingAll  bool
	refreshing   bool // the refresh button's own update check is running
	checkedAt    time.Time

	// The list's selection and filters, and what the right panel shows
	// instead of a skill.
	sel       *page.Selection
	multi     *ui.Signal[bool]
	tagFilter *ui.Signal[[]string]
	tags      logic.SkillTags
	panelMode *ui.Signal[string] // create, import, import-github or ""
	source    *ui.Signal[string] // follows ?source=
	withheld  int
	repairs   []api.RepairReportDto
	lastCheck *logic.LastSkillCheck
	// lastCheckFile is what the scheduled CLI check writes; "" reads none.
	lastCheckFile string
	editor        string // the code editor files open in, "" for none
	showContent   *ui.Signal[bool]
	showFiles     *ui.Signal[bool]
}

// failure is an action that did not work, named by the string of its button.
type failure struct {
	title, reason string
	retry         func()
}

// lockEntry is a record of either lock, global or of a project.
type lockEntry struct {
	Name, Source, SourceType, SourceURL, Hash string
	SkillPath                                 string // within the repository; global only
}

// sourceURL is where the record's source can be opened, derived for a GitHub
// one that stores none; "" for no address.
func (e lockEntry) sourceURL() string {
	if e.SourceURL == "" && e.SourceType == "github" && e.Source != "" {
		return "https://github.com/" + strings.TrimPrefix(e.Source, "github/")
	}
	return e.SourceURL
}

// bindingSource is what a credential is bound to for this record.
func (e lockEntry) bindingSource(scope string) string {
	if scope == "project" {
		return e.Source
	}
	return e.SourceURL
}

// New returns the state of a window reading from client, in the language of t.
// selected, when not empty, is the skill it opens on. prefs is the preferences
// file; left out, it is the installed app's.
func New(client *api.Client, t i18n.Table, selected string, prefs ...*store.Store) *Model {
	var file *store.Store
	var err error
	if len(prefs) > 0 {
		file = prefs[0]
	} else if file, err = store.OpenDefault(); err != nil {
		// The window shows err and nothing else, so this one is never written.
		file = store.Open("")
	}
	if err == nil {
		err = file.Migrate()
	}
	m := &Model{
		env: page.NewEnv(t, client, file), t: t, api: client, storeErr: err,
		version:     ui.NewSignal(0),
		query:       ui.NewSignal(""),
		selected:    ui.NewSignal(selected),
		agent:       ui.NewSignal(""),
		showContent: ui.NewSignal(false),
		showFiles:   ui.NewSignal(false),
		panelMode:   ui.NewSignal(""),
	}
	// Only the installed app's window reads the machine's sidecar: a test or a
	// screenshot, which brings its own preferences, sets the path itself.
	if len(prefs) == 0 {
		m.lastCheckFile = lastCheckPath(runtime.GOOS, os.Getenv, os.UserHomeDir)
	}
	if selected != "" {
		m.env.Router.Replace("/skills?" + url.Values{"skill": {selected}}.Encode())
	}
	return m
}

// Navigate shows the page at path, as the platform's menu does. Call it on the
// UI thread.
func (m *Model) Navigate(path string) { m.env.Go(path) }

// Location is the path and query of the page shown.
func (m *Model) Location() string { return m.env.Router.Location() }

// Loaded reports that nothing is being fetched.
func (m *Model) Loaded() bool {
	if m.storeErr != nil || m.offline != nil {
		return true
	}
	a := m.env.Agents()
	return (a.Loaded || a.Err != nil) && !m.env.Busy()
}

// watchConnection tells an aghub-api that does not answer at all from one that
// answers with a failure, which only the content shows.
func (m *Model) watchConnection() {
	a := m.env.Agents()
	switch {
	case a.Info == nil && api.Unreachable(a.Err):
		m.offline = a.Err
	// Retrying clears Err; the error stays until something answers.
	case a.Info != nil || a.Err != nil:
		m.offline = nil
	}
}

func (m *Model) changed() { m.version.Set(m.version.Peek() + 1) }

// update applies a change on the UI thread.
func (m *Model) update(fn func()) {
	m.env.Post(func() {
		fn()
		m.changed()
	})
}

func agentIDs(a page.Agents) []string {
	ids := make([]string, len(a.Info))
	for i, x := range a.Info {
		ids[i] = x.ID
	}
	return ids
}

func scopeOf(raw string, projects []logic.Project) scopeKey {
	paths := make([]string, len(projects))
	for i, p := range projects {
		paths[i] = p.Path
	}
	parsed := logic.ParseScopeParam(raw, paths)
	k := scopeKey{scope: parsed.Scope}
	if parsed.ProjectPath != nil {
		k.path = *parsed.ProjectPath
	}
	return k
}
