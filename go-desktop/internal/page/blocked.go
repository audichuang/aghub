package page

// The way past a network where git is blocked (issue #120, native app only):
// what each route said, the ZIP's page and the file chooser.

import (
	"context"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// PickZIP asks for a downloaded ZIP, "" when cancelled. It blocks, so it runs
// off the UI thread; tests replace it.
var PickZIP = func() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: mygo.FocusedWindow(), Filters: []mygo.FileFilter{{Name: "ZIP", Extensions: []string{"zip"}}},
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// ViaZIP says in a success message that the web's ZIP stood in for git.
func ViaZIP(t i18n.Table, message string, n *api.ZIPNote) string {
	if !n.Used() {
		return message
	}
	return t.T("viaZipDownload", "message", message)
}

type zipAsk struct {
	blocked api.Blocked
	answer  chan string // buffered, sent once
}

// askZIP is api.Client.AskZIP: it shows the dialog and waits for it.
func (e *Env) askZIP(ctx context.Context, b api.Blocked) string {
	ask := &zipAsk{b, make(chan string, 1)}
	if e.window == nil {
		return ""
	}
	e.Post(func() {
		if e.asking != nil { // left by the connection before
			e.asking.answer <- ""
		}
		e.asking = ask
	})
	select {
	case path := <-ask.answer:
		return path
	case <-ctx.Done():
		e.Post(func() {
			if e.asking == ask {
				e.asking = nil
			}
		})
		return ""
	}
}

func (e *Env) answerZIP(ask *zipAsk, path string) {
	if ask != nil && e.asking == ask {
		e.asking = nil
		ask.answer <- path
		e.Changed()
	}
}

// ZIPDialog shows the question of askZIP. The window's view mounts it once.
func (e *Env) ZIPDialog() {
	open := ui.NewSignal(false)
	shown := ui.NewSignal[*zipAsk](nil) // kept while the dialog closes
	ui.Watch(func() *zipAsk { e.Version(); return e.asking }, func(ask, _ *zipAsk) {
		if ask != nil {
			shown.Set(ask)
		}
		open.Set(ask != nil)
	})
	ui.Watch(open.Get, func(o, _ bool) {
		if !o {
			e.answerZIP(shown.Peek(), "")
		}
	})
	kit.DynamicOn(shown.Get, func(ask *zipAsk) {
		if ask == nil {
			return
		}
		t := e.T
		options := kit.ModalOptions{Title: t.T("blockedTitle", "source", ask.blocked.Source), Width: 520, Close: t.T("menu.close")}
		kit.Modal(open, options, func() {
			e.blockedRoutes(ask.blocked)
		}, func() {
			kit.Button(kit.Tertiary, kit.ButtonMd, "", t.T("cancel"), func() { open.Set(false) })
			e.zipActions(ask.blocked, func(path string) { e.answerZIP(ask, path) })
		})
	})
}

// Blocked is the dialog's content where a page shows the failure itself; picked
// gets the chosen ZIP.
func (e *Env) Blocked(b api.Blocked, picked func(path string)) {
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
		e.blockedRoutes(b)
		ui.Row().Style(s.Gap(kit.Space2), s.Wrap(true), s.Justify(s.End)).Children(func() { e.zipActions(b, picked) })
	})
}

func (e *Env) blockedRoutes(b api.Blocked) {
	t := e.T
	names := map[string]string{"github-api": "GitHub API", "git-https": "git (HTTPS)", "zip-download": t.T("routeZipDownload")}
	ui.Column().Style(s.Gap(kit.Space3), s.Align(s.Stretch)).Children(func() {
		for _, r := range b.Routes {
			ui.Column().Style(s.Gap(kit.Space0_5), s.Align(s.Stretch)).Children(func() {
				kit.Text(names[r.Route], kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
				kit.Text(r.Reason, kit.TextXS, kit.LineXS, kit.Muted).Selectable()
			})
		}
		kit.Text(t.T("blockedHint"), kit.TextSm, kit.LineSm, kit.Foreground)
	})
}

func (e *Env) zipActions(b api.Blocked, picked func(path string)) {
	t, c := e.T, ui.Current()
	if b.Download != "" {
		kit.Button(kit.Secondary, kit.ButtonMd, "", t.T("openDownloadPage"), func() {
			c.OpenURLThen(b.Download, func(err error) {
				if err != nil {
					e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("openDownloadPage"), Description: err.Error()})
				}
			})
		})
	}
	kit.Button(kit.Primary, kit.ButtonMd, "", t.T("chooseDownloadedZip"), func() {
		go func() {
			path, err := PickZIP()
			e.Post(func() {
				if err != nil {
					kit.ShowToast(e.window, kit.ToastOptions{Status: kit.StatusDanger, Title: t.T("chooseDownloadedZip"), Description: err.Error()})
				} else if path != "" {
					picked(path)
				}
			})
		}()
	})
}
