package page

// What an update check could not reach (native app only). The check runs by
// itself, so it asks nothing: the page says so and the user opens this.

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
)

// UnreachedDialog lists, while open is true, the sources the last check of the
// scope could not reach, each with the ways past it. A chosen ZIP runs the check
// again, which takes its source off the list. A page mounts it once; of says
// which scope it shows.
func (e *Env) UnreachedDialog(open *ui.Signal[bool], of func() (scope, root string)) {
	list := func() []api.Blocked { return e.API.Unreached(of()) }
	busy := map[string]bool{} // by Blocked.Name
	ui.Watch(func() bool { e.Version(); return len(list()) == 0 }, func(none, _ bool) {
		if none {
			open.Set(false)
		}
	})
	kit.Modal(open, kit.ModalOptions{Title: e.T.T("unreachedSourcesTitle"), Width: 520, Close: e.T.T("menu.close")}, func() {
		kit.DynamicOn(func() string {
			e.Version()
			var key strings.Builder
			for _, b := range list() {
				key.WriteString(b.Name())
				if busy[b.Name()] {
					key.WriteByte('*')
				}
				key.WriteByte('\n')
			}
			return key.String()
		}, func(string) {
			ui.Column().Style(s.Gap(kit.Space6), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
				for _, b := range list() {
					ui.Column().Style(s.Gap(kit.Space2), s.Align(s.Stretch), s.NoShrink(true)).Children(func() {
						kit.Text(b.Name(), kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Bold)).Selectable()
						if busy[b.Name()] {
							kit.Spinner(16)
							return
						}
						scope, root := of()
						e.Blocked(b, func(path string) {
							busy[b.Name()] = true
							e.Changed()
							e.checkWithZIP(scope, root, b, path, func() { delete(busy, b.Name()) })
						})
					})
				}
			})
		})
	}, nil)
}

// checkWithZIP uploads the ZIP chosen for b and checks the scope again.
func (e *Env) checkWithZIP(scope, root string, b api.Blocked, path string, done func()) {
	client, queries := e.API, e.Queries
	go func() {
		ctx := context.Background()
		_, err := client.UseZIP(ctx, b, path)
		if err == nil {
			_, err = query.FetchFresh(ctx, queries, query.UpdateChecks(client, scope, root, false, nil))
		}
		e.Post(func() {
			done()
			switch {
			case err != nil:
				e.Toast(kit.ToastOptions{Status: kit.StatusDanger, Title: e.T.T("skillUpdateCheckError"), Description: Reason(err)})
			// The check drops a ZIP it could judge nothing by.
			case slices.ContainsFunc(client.Unreached(scope, root), func(x api.Blocked) bool { return x.Name() == b.Name() }):
				e.Toast(kit.ToastOptions{Status: kit.StatusWarning, Title: b.Name(), Description: e.T.T("skillUncheckableZip")})
			}
			e.Changed()
		})
	}()
}
