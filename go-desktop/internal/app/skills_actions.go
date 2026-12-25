package app

// The actions of the detail that write or open something.

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// updateOf is what the last check said of the skill in scope, false before one
// did.
func (m *Model) updateOf(name, scope string) (api.SkillUpdateResponse, bool) {
	i := slices.IndexFunc(m.updates, func(u api.SkillUpdateResponse) bool { return u.Name == name && u.Scope == scope })
	if i < 0 {
		return api.SkillUpdateResponse{}, false
	}
	return m.updates[i], true
}

func (m *Model) applyUpdate(update api.SkillUpdateResponse) {
	if m.applying != "" {
		return
	}
	m.applying = update.Name
	m.changed()
	yes := true
	// Install the commit the badge was judged against, or refuse.
	req := api.ApplySkillUpdateRequest{Name: update.Name, Scope: update.Scope, Confirm: &yes, JudgedCommit: update.JudgedCommit}
	if path := m.scope.path; path != "" {
		req.ProjectRoot = &path
	}
	queries, client := m.env.Queries, m.api
	go func() {
		res, err := client.ApplySkillUpdate(context.Background(), req, "")
		queries.SkillFilesRewritten()
		m.update(func() {
			m.applying = ""
			toast := kit.ToastOptions{Status: kit.StatusDanger, Title: m.t.T("skillUpdateApplyError")}
			switch {
			case err != nil:
				toast.Description = reason(err)
			case !res.Success:
				if why := deref(res.Error); why != "" {
					toast.Title = why
				}
			default:
				toast = kit.ToastOptions{Status: kit.StatusSuccess, Title: m.t.T("skillSyncedSuccessfully")}
			}
			m.env.Toast(toast)
		})
	}()
}

// checkUpdates runs the update check of the page's scope again.
func (m *Model) checkUpdates() {
	k, queries, client, env, t := m.scope, m.env.Queries, m.api, m.env, m.t
	go func() {
		_, err := query.FetchFresh(context.Background(), queries, query.UpdateChecks(client, k.scope, k.path, false, nil))
		if err != nil {
			env.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("skillUpdateCheckError"), Description: reason(err)})
		}
	}()
}

// openInEditor opens path with the chosen code editor.
func (m *Model) openInEditor(path string) {
	m.actionErr = nil
	m.changed()
	shown, editor, client := m.detailPath, api.CodeEditorType(m.editor), m.api
	go func() {
		// React says nothing when this fails. On Windows it does for VS Code,
		// installed as code.cmd, so the window says why.
		if err := client.OpenWithEditor(context.Background(), path, editor); err != nil {
			m.update(func() {
				if m.detailPath == shown {
					m.actionErr = &failure{m.t.T("editInEditor"), reason(err), func() { m.openInEditor(path) }}
				}
			})
		}
	}()
}

// updateBadge is the status chip of the detail: page.StatusBadge with the
// tooltips that need the row, and a press that asks for a credential.
func (m *Model) updateBadge(u api.SkillUpdateResponse, resolve func()) {
	hover := ""
	switch u.Status {
	case "updateAvailable":
		current, available := u.Current[:min(8, len(u.Current))], u.Available[:min(8, len(u.Available))]
		hover = m.t.T("skillUpdateAvailableTooltip", "current", current, "available", available)
		if at, err := time.Parse(time.RFC3339, deref(u.UpstreamCommitTime)); err == nil {
			day := i18n.FormatDate(ui.Current().Locale(), at.Local(), i18n.DateOptions{})
			hover = m.t.T("skillUpdateAvailableTooltipDated", "current", current, "available", available, "date", day)
		}
	case "renamed":
		hover = m.t.T("skillRenamedTooltip", "newName", u.NewName)
	case "uncheckable":
		if u.Reason == "auth" && resolve != nil {
			ui.ButtonBase().Style(s.Cursor(s.CursorPointer)).Label(m.t.T("skillNeedsCredential")).OnClick(resolve).
				Children(func() { page.StatusBadge(m.t, u.Status, "auth") })
			return
		}
	}
	badge := ui.Row()
	if hover != "" {
		badge.Tooltip(hover)
	}
	badge.Children(func() { page.StatusBadge(m.t, u.Status, u.Reason) })
}
