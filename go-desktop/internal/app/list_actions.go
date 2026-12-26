package app

// The actions of the list column of pages/settings/skills.tsx: selection, the
// add menu, refresh, "update all" and the status strip's rows.

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	skillui "github.com/audichuang/aghub/go-desktop/internal/page/skills"
)

// openPanel shows one of the add menu's panels over whatever was selected.
func (m *Model) openPanel(mode string) {
	m.sel.Set()
	m.replaceSkills(nil)
	m.panelMode.Set(mode)
	m.changed()
}

// showSource opens the source view of coordinate, which a group header gives
// as the lock's source id.
func (m *Model) showSource(coordinate string) {
	if row, ok := m.sourceRow(coordinate); ok {
		coordinate = logic.SourceCoordinate(row.Source, row.SourceURL)
	}
	m.sel.Set()
	m.multi.Set(false)
	m.panelMode.Set("")
	m.importing = false
	m.replaceSkills(url.Values{"source": {coordinate}})
}

// clickSkill selects as use-multi-select.ts: outside multi-select the shown
// skill is the selection, and a second key enters the mode.
func (m *Model) clickSkill(name string, ordered []string, mods ui.Modifiers) {
	multi := m.multi.Peek()
	if !multi {
		if g, ok := m.active(); ok {
			m.sel.Set(g.Name)
		} else {
			m.sel.Set()
		}
	}
	m.sel.Click(name, ordered, mods, multi, true)
	n := len(m.sel.Keys())
	if !multi {
		m.selectSkill(name)
	}
	if n > 1 || n == 0 {
		m.multi.Set(n > 1)
	}
	m.panelMode.Set("")
	m.changed()
}

func (m *Model) toggleMulti() {
	m.panelMode.Set("")
	g, ok := m.active()
	switch {
	case m.multi.Peek():
		m.multi.Set(false)
		m.sel.Set()
	case ok:
		// From what is on screen, not from what a click once left behind.
		m.multi.Set(true)
		m.sel.Set(g.Name)
	default:
		m.multi.Set(true)
		m.sel.Set()
	}
	m.changed()
}

// checked are the selected skills that are still there.
func (m *Model) checked() []group {
	return slices.DeleteFunc(slices.Clone(m.groups), func(g group) bool { return !m.sel.Has(g.Name) })
}

func (m *Model) floatingBar() {
	count := func() int {
		if !m.multi.Get() {
			return 0
		}
		return len(m.sel.Keys())
	}
	total := func() int { m.version.Get(); return len(m.groups) }
	page.FloatingBar(m.t, count, total, nil,
		func() { m.dialogs.Tags(m.sel.Keys()) },
		func() {
			sel, multi := m.sel, m.multi
			m.dialogs.BulkDelete(m.checked(), m.scope.path, func() {
				sel.Set()
				multi.Set(false)
			})
		})
}

// resolveAuth shows the skill and asks which credential reads its source.
func (m *Model) resolveAuth(name string) {
	m.selectSkill(name)
	if i := slices.IndexFunc(m.lock, func(e skillui.LockEntry) bool { return e.Name == name }); i >= 0 {
		if source := m.lock[i].Binding(m.scope.scope); source != "" {
			m.dialogs.BindCredential(source)
		}
	}
}

// manageGroup opens the agent dialog for the rows the list shows of source.
func (m *Model) manageGroup(source string) {
	data := m.list.Data()
	groups := slices.DeleteFunc(slices.Clone(data.Groups), func(g group) bool {
		return data.Sources[g.Name] != source || !g.HeldBy(data.Agent) || !matchesSearch(g, data.Query)
	})
	m.dialogs.BulkManage(source, groups, m.scope.scope, m.scope.path)
}

// refreshing the page reads the list, the sources and the layout again, and
// then says what an update check found.
func (m *Model) refreshSkills() {
	if m.refreshing || m.loadingSkills || m.checking || !m.scope.ready() {
		return
	}
	m.refreshing = true
	m.changed()
	k, queries, client := m.scope, m.env.Queries, m.api
	go func() {
		queries.SkillsRefreshed()
		rows, err := query.FetchFresh(context.Background(), queries, query.UpdateChecks(client, k.scope, k.path, false))
		m.update(func() {
			m.refreshing = false
			m.env.Toast(m.checkToast(rows, err))
		})
	}()
}

func (m *Model) checkToast(rows []api.SkillUpdateResponse, err error) kit.ToastOptions {
	if err != nil {
		// The reason is in the strip above the list.
		return kit.ToastOptions{Status: kit.StatusDanger, Title: m.t.T("skillUpdateCheckError")}
	}
	updates, unchecked := 0, 0
	for _, r := range rows {
		switch r.Status {
		case "updateAvailable", "renamed":
			updates++
		case "uncheckable":
			unchecked++
		}
	}
	// A bare count leaves nothing to act on: name the skills and why.
	details := logic.UncheckableDetails(rows, 3)
	var lines []string
	for _, item := range details.Items {
		why := m.t.T(item.ReasonKey) //keys: skillUncheckableUnsupported skillUncheckableAuth skillUncheckableNetwork skillUncheckableZip skillUncheckableLocal skillUncheckableNoPath skillUncheckableNotUpstream skillUncheckableTimeout skillUncheckableAmbiguousHost skillUncheckableGeneric
		lines = append(lines, item.Name+" — "+why)
	}
	if details.More > 0 {
		lines = append(lines, m.t.T("skillUncheckableMore", "count", details.More))
	}
	switch {
	case updates > 0:
		return kit.ToastOptions{Status: kit.StatusAccent, Title: m.t.T("skillCheckCompleteWithUpdates", "count", updates), Description: strings.Join(lines, "\n")}
	case unchecked > 0:
		return kit.ToastOptions{Status: kit.StatusWarning, Title: m.t.T("skillCheckCompleteSomeUncheckable", "count", unchecked), Description: strings.Join(lines, "\n"), Persist: true}
	}
	return kit.ToastOptions{Status: kit.StatusSuccess, Title: m.t.T("skillCheckCompleteAllGood")}
}

// lastChecked is the second line of the refresh button's tooltip.
func (m *Model) lastChecked() string {
	if m.checkedAt.IsZero() {
		return m.t.T("lastCheckedNever")
	}
	return m.t.T("lastCheckedAgo", "time", relativeTime(m.language(), time.Since(m.checkedAt)))
}

// language is the tag of the app's own language, which the system's may differ
// from. A Table does not say, so it is told by one of its strings.
func (m *Model) language() string {
	switch m.t.T("language") {
	case "語言":
		return "zh-Hant"
	case "语言":
		return "zh-Hans"
	}
	return "en"
}

func relativeTime(locale string, ago time.Duration) string {
	value, unit := ago.Seconds(), i18n.RelativeSecond
	switch {
	case ago >= 24*time.Hour:
		value, unit = ago.Hours()/24, i18n.RelativeDay
	case ago >= time.Hour:
		value, unit = ago.Hours(), i18n.RelativeHour
	case ago >= time.Minute:
		value, unit = ago.Minutes(), i18n.RelativeMinute
	}
	return i18n.FormatRelativeTime(locale, -math.Round(value), unit, i18n.RelativeTimeOptions{Auto: true})
}

// updates is what "update all" would send, and what it would leave.
func (m *Model) pendingBatches() logic.GroupedUpdates {
	lock := make([]logic.LockSource, len(m.lock))
	for i, e := range m.lock {
		lock[i] = logic.LockSource{Name: e.Name, Source: e.Source, SourceURL: e.SourceURL}
	}
	var root *string
	if m.scope.path != "" {
		path := m.scope.path
		root = &path
	}
	return logic.GroupUpdatesBySource(m.updates, lock, m.scope.scope, root)
}

func (m *Model) updateAll() {
	pending := m.pendingBatches()
	if m.applyingAll || logic.BatchedSkillCount(pending.Batches) == 0 {
		return
	}
	m.applyingAll = true
	m.changed()
	queries, client, t := m.env.Queries, m.api, m.t
	go func() {
		var via api.ZIPNote
		out, _ := logic.ApplyAll(via.Context(context.Background()), pending.Batches, func(ctx context.Context, req api.ApplySkillUpdatesRequest) (api.ApplySkillUpdatesResponse, error) {
			header, err := logic.ForwardForSource(client, req.Source)
			if err != nil {
				return api.ApplySkillUpdatesResponse{}, err
			}
			res, err := client.ApplySkillUpdates(ctx, req, header)
			queries.SkillBatchApplied()
			return res, err
		})
		queries.AllUpdatesApplied(out.Unconfirmed || len(out.Failures)+out.DefiniteFailureCount > 0)
		m.update(func() {
			m.applyingAll = false
			view := logic.ApplyAllToast(out, func(id string, count *int) string {
				if count == nil {
					return t.T(id) //keys: unknownError sourceUpdateUnconfirmed
				}
				return t.T(id, "count", *count) //keys: sourceUpdatePartialUnconfirmed sourceUpdateSomeFailedOne sourceUpdateSomeFailedMany sourceUpdatesApplied
			})
			status := kit.StatusSuccess
			if view.Kind == "danger" {
				status = kit.StatusDanger
			} else {
				view.Title = page.ViaZIP(t, view.Title, &via)
			}
			m.env.Toast(kit.ToastOptions{Status: status, Title: view.Title, Description: view.Description, Persist: view.Persistent})
			if out.Unconfirmed {
				return
			}
			// What the run left alone on purpose, not what it failed at.
			if n := len(pending.Renamed); n > 0 {
				m.env.Toast(kit.ToastOptions{Status: kit.StatusAccent, Title: t.T("skillUpdateRenamedExcluded", "count", n)})
			}
			if n := len(pending.Unresolved); n > 0 {
				m.env.Toast(kit.ToastOptions{Status: kit.StatusWarning, Title: t.T("skillUpdateUnresolvedSource", "count", n)})
			}
		})
	}()
}

// statusRows are the strip's facts that are not failures: updates, what the
// scheduled check found, the layout and the skills no agent reads.
func (m *Model) statusRows() {
	type fact struct {
		// id is what dismissing it is kept under; "" cannot be dismissed.
		id, icon      string
		color         s.Color
		text, button  string
		press         func()
		busy, pressed bool
		// other is a second button, which puts both below the text.
		other      string
		pressOther func()
	}
	var facts []fact
	// The scheduled check's row stands in only while the app's own count is
	// not already saying it.
	if !m.hints.Shows("updates") && !m.wantUpdates {
	} else if n := logic.BatchedSkillCount(m.pendingBatches().Batches); n > 0 {
		facts = append(facts, fact{id: "updates", icon: "ArrowPath", color: kit.Warning, text: m.t.T("updateAllSkills", "count", n), button: m.t.T("sourceUpdateAll"), press: m.updateAll, busy: m.applyingAll})
	} else if n := logic.BackgroundUpdateNews(m.lastCheck, m.checkedAt); n > 0 {
		facts = append(facts, fact{id: "updates", icon: "ArrowPath", color: kit.Accent, text: m.t.T("backgroundCheckFoundUpdates", "count", n), button: m.t.T("refreshSkills"), press: m.refreshSkills, pressed: m.refreshing || m.checking || m.loadingSkills})
	}
	if n := len(m.repairs); n > 0 && m.hints.Shows("repair") {
		hint := "skillLayoutMissingLinksRowHint"
		switch {
		case !slices.ContainsFunc(m.repairs, func(r api.RepairReportDto) bool { return !logic.IsBlocked(r) }):
			hint = "skillLayoutNeedsReviewHint"
		case logic.MigrationSummary(m.repairs).Migrating > 0:
			hint = "skillLayoutOutdatedRowHint"
		}
		text := m.t.T(hint, "count", n) //keys: skillLayoutMissingLinksRowHint skillLayoutNeedsReviewHint skillLayoutOutdatedRowHint
		facts = append(facts, fact{id: "repair", icon: "ExclamationTriangle", color: kit.Warning, text: text, button: m.t.T("skillLayoutPreviewMigration"),
			press: func() { m.dialogs.Migrate(m.scope.scope, m.scope.path) }})
	}
	if m.withheld > 0 {
		facts = append(facts, fact{icon: "ExclamationTriangle", color: kit.Warning, text: m.t.T("withheldSkillsRow", "count", m.withheld), button: m.t.T("withheldSkillsReview"),
			press: func() { m.dialogs.Withheld(m.scope.scope, m.scope.path) }})
	}
	// What is wrong goes before what could be better, and one of those is
	// enough. Without any skill the empty page offers the same itself.
	if len(facts) == 0 && m.haveLock && len(m.skills) > 0 && !m.loadingSkills {
		var holders [][]string
		for _, g := range m.groups {
			var ids []string
			for _, item := range g.Items {
				if id := deref(item.Agent); id != "" && !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
			holders = append(holders, ids)
		}
		usable := 0
		for _, a := range m.agents.List {
			if a.IsUsable {
				usable++
			}
		}
		agent, n := logic.OnlyAgent(holders)
		switch {
		case len(m.lock) == 0 && m.hints.Shows("source"):
			facts = append(facts, fact{id: "source", icon: "Info", color: kit.Accent, text: m.t.T("hintNoSource"),
				button: m.t.T("menu.discoverSkills"), press: func() { m.env.Go("/skills-sh") },
				other: m.t.T("importFromGitRepository"), pressOther: func() { m.openPanel("import-github") }})
		// The coverage page opens on the global skills.
		case agent != "" && usable > 1 && m.scope.scope == "global" && m.hints.Shows("coverage"):
			facts = append(facts, fact{id: "coverage", icon: "Info", color: kit.Accent, text: m.t.T("hintOneAgent", "count", n, "agent", m.agents.Name(agent)),
				button: m.t.T("hintOneAgentOpen"), press: func() { m.env.Go("/coverage") }})
		}
	}
	if len(facts) == 0 {
		return
	}
	ui.Column().Style(
		s.MarginX(kit.Space3), s.MarginBottom(kit.Space2), s.Align(s.Stretch), s.NoShrink(true),
		s.Radius(kit.RadiusSm), s.Background(kit.SurfaceSecondary), s.BorderWidth(1), s.BorderColor(kit.Separator),
	).Children(func() {
		for i, f := range facts {
			row := ui.Row().Role(ui.RoleStatus).Style(s.Padding(kit.Space2, kit.Space3), s.Gap(kit.Space2), s.Align(s.Center))
			if i > 0 {
				row.Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(kit.Separator))
			}
			row.Children(func() {
				if f.busy {
					kit.Spinner(16)
				} else {
					kit.Icon(f.icon, 16, f.color)
				}
				button := func() {
					kit.Button(kit.Ghost, kit.ButtonSm, "", f.button, f.press).Disabled(f.busy || f.pressed)
				}
				ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(0), s.Gap(kit.Space1)).Children(func() {
					kit.Text(f.text, kit.TextXS, kit.LineXS, kit.Foreground)
					if f.other != "" {
						ui.Row().Style(s.Wrap(true), s.Gap(kit.Space1)).Children(func() {
							button()
							kit.Button(kit.Ghost, kit.ButtonSm, "", f.other, f.pressOther)
						})
					}
				})
				if f.other == "" {
					button()
				}
				if f.id != "" && !f.busy {
					kit.IconButton("XMark", 12, 20, kit.Muted, m.t.T("hintDismiss"), func() { m.dismissHint(f.id) })
				}
			})
		}
	})
}

// dismissHint hides the hint for good; the switch in the settings brings it
// back.
func (m *Model) dismissHint(id string) {
	next := m.hints
	next.Dismissed = append(slices.Clone(next.Dismissed), id)
	if err := m.env.Store.Set(logic.HintsKey, next); err != nil {
		m.env.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: err.Error()})
		return
	}
	m.hints = next
	if id == "updates" {
		m.wantUpdates = false
	}
	m.changed()
}

// tagRow filters the list by tag; nothing shows until a tag exists.
func (m *Model) tagRow() {
	m.version.Get()
	selected := m.tagFilter.Get()
	tags := logic.AllTags(m.tags)
	// A chosen tag stays after its last skill loses it, or nothing is left to
	// press.
	for _, tag := range selected {
		if tag != logic.Untagged && !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	slices.SortFunc(tags, compareNames)
	if len(tags) == 0 && !slices.Contains(selected, logic.Untagged) {
		return
	}
	chip := func(tag, label string) {
		on := slices.Contains(selected, tag)
		color, fill := kit.Muted, s.Color{}
		if on {
			color, fill = kit.Accent, kit.Accent.Alpha(.1)
		}
		b := ui.ButtonBase().Style(
			s.Padding(kit.Space0_5, kit.Space2), s.Radius(100), s.BorderWidth(1), s.BorderColor(kit.Separator),
			s.Background(fill), s.Cursor(s.CursorPointer),
		).Label(label).Selected(func() bool { return on })
		if !on {
			b.Style(s.Hover(s.Background(kit.SurfaceSecondary)))
		}
		b.OnClick(func() {
			next := slices.Clone(m.tagFilter.Peek())
			if i := slices.Index(next, tag); i >= 0 {
				next = slices.Delete(next, i, i+1)
			} else {
				next = append(next, tag)
			}
			m.tagFilter.Set(next)
			m.changed()
		}).Children(func() { kit.Line(label, kit.TextXS, kit.LineXS, color) })
	}
	ui.Row().Style(s.Wrap(true), s.Gap(kit.Space1_5), s.PaddingX(kit.Space3), s.PaddingBottom(kit.Space2), s.NoShrink(true)).Children(func() {
		for _, tag := range tags {
			chip(tag, tag)
		}
		chip(logic.Untagged, m.t.T("untagged"))
	})
}

// hintDue reports an update check running over GitHub sources.
func (m *Model) hintDue() bool {
	m.version.Get()
	return m.checking && slices.ContainsFunc(m.lock, func(e skillui.LockEntry) bool { return e.SourceType == "github" })
}

// speedHint says, once a week, that a credential makes checks faster, to a
// user who has stored none.
func (m *Model) speedHint() {
	queries, client, env, t := m.env.Queries, m.api, m.env, m.t
	go func() {
		creds, err := query.FetchFresh(context.Background(), queries, query.Credentials(client))
		if err != nil || len(creds) > 0 {
			return
		}
		env.Post(func() {
			// Said only while the check still runs, as React's effect does.
			if !m.checking {
				return
			}
			// The sources route answers "notRequired" for every row.
			sources := []logic.HintSource{{SourceType: "github", CredentialStatus: "notRequired"}}
			if logic.ClaimCredentialSpeedHint(sources, time.Now(), env.Store) {
				env.Toast(kit.ToastOptions{Status: kit.StatusAccent, Title: t.T("credentialSpeedHint")})
			}
		})
	}()
}

// lastCheckPath is where aghub-cli check --write-result writes, under the data
// root aghub_core::paths::app_data_dir() resolves.
func lastCheckPath(goos string, env func(string) string, home func() (string, error)) string {
	dir := env("AGHUB_DATA_DIR")
	if dir == "" {
		base := ""
		h, err := home()
		switch {
		case goos == "windows":
			base = env("APPDATA")
		case err != nil:
		case goos == "darwin":
			base = filepath.Join(h, "Library", "Application Support")
		// path, not filepath: goos is Linux here whatever the host is.
		case path.IsAbs(env("XDG_DATA_HOME")):
			base = env("XDG_DATA_HOME")
		default:
			base = filepath.Join(h, ".local", "share")
		}
		if base == "" {
			return ""
		}
		dir = filepath.Join(base, "aghub")
	}
	return filepath.Join(dir, "skill-check-last.json")
}

// ReadLastCheck reads the sidecar at path from now on, for a screenshot; a
// window given no preferences already reads the machine's.
func (m *Model) ReadLastCheck(path string) {
	m.lastCheckFile = path
	m.readLastCheck()
}

// readLastCheck reads the sidecar; without one there is no news.
func (m *Model) readLastCheck() {
	path := m.lastCheckFile
	m.lastCheck = nil
	if path == "" {
		return
	}
	go func() {
		b, err := os.ReadFile(path)
		var last logic.LastSkillCheck
		if err != nil || json.Unmarshal(b, &last) != nil {
			return
		}
		m.update(func() { m.lastCheck = &last })
	}()
}
