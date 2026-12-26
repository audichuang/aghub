// Package skills is what the installed skills page opens over itself: the
// dialogs of components/{skill-detail-dialogs,edit-skill-tags-dialog,
// manage-skill-agents-dialog,transfer-dialog,...}.tsx.
package skills

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Dialogs holds the one dialog of the page that is open.
type Dialogs struct {
	e       *page.Env
	current *ui.Signal[*dialog]
	open    *ui.Signal[bool]
}

type dialog struct{ build func() }

func New(e *page.Env) *Dialogs {
	return &Dialogs{e, ui.NewSignal[*dialog](nil), ui.NewSignal(false)}
}

// View draws the open dialog; it goes once in the page.
func (d *Dialogs) View() {
	kit.DynamicOn(d.current.Get, func(c *dialog) {
		if c != nil {
			c.build()
		}
	})
}

// show opens a dialog with nothing left of the last one. build makes it, where
// it may call page.Use, and closes it by setting open to false.
func (d *Dialogs) show(build func(open *ui.Signal[bool])) {
	open := ui.NewSignal(true)
	d.open.Set(true)
	d.current.Set(&dialog{func() {
		// Posted: the focus is back on the opener before anything is made anew.
		ui.Watch(open.Get, func(on, _ bool) {
			if !on {
				d.e.Post(func() { d.open.Set(false) })
			}
		})
		build(open)
	}})
}

// Open reports whether a dialog shows. What made its opener must not be made
// anew meanwhile: MyGo gives the focus back to that very element.
func (d *Dialogs) Open() bool { return d.open.Get() }

// Close drops the open dialog, as the page's data root changes.
func (d *Dialogs) Close() {
	d.current.Set(nil)
	d.open.Set(false)
}

func (d *Dialogs) toast(status kit.Status, title string) {
	d.e.Toast(kit.ToastOptions{Status: status, Title: title})
}

// text is logic.Text over the locale files; no string has other placeholders.
func (d *Dialogs) text(key string, values map[string]string) string {
	return d.e.T.T(key, "name", values["name"], "path", values["path"]) //keys: deleteSkillKeptGit deleteSkillRetryWithUnmanaged bulkDeleteKept bulkDeletePartial deleteSkillKeptSharedMaster deleteSkillPartial sourceRemovedCleanLockOnly failedToDeleteSkill
}

// bodyInset is the p-4 of a dialog's body, less the 3 HeroUI's -m-[3px] takes
// back at the sides.
var bodyInset = s.Padding(kit.Space4, 13)

// readFailed is the React delete dialogs' error box, with the retry they lack.
func (d *Dialogs) readFailed(err error, retry func()) {
	ui.Column().Style(s.Padding(kit.Space3), s.Gap(kit.Space2), s.Align(s.Start), s.Radius(kit.Radius), s.Background(kit.Danger.Alpha(.1))).Children(func() {
		kit.Text(err.Error(), kit.TextSm, kit.LineSm, kit.Danger)
		kit.Button(kit.Secondary, kit.ButtonSm, "", d.e.T.T("retry"), retry)
	})
}

// loadFailed stands where a dialog's data would, had it been read.
func (d *Dialogs) loadFailed(err error, retry func()) {
	t := d.e.T
	kit.Notice(kit.NoticeOptions{
		Status: kit.StatusDanger, Title: t.T("errorBoundaryTitle"), Description: err.Error(),
		Action: func() { kit.Button(kit.Secondary, kit.ButtonSm, "", t.T("retry"), retry) },
	})
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func sourceOf(sk api.SkillResponse) string {
	if sk.Source != nil && *sk.Source == api.ConfigSourceProject {
		return "project"
	}
	return "global"
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
