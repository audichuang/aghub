package main

// The dialog that adds a project on a remote connection, and its directory
// picker.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/project"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

func projectRemoteScenes() {
	tr := i18n.Load("zh-Hant")
	listing := project.DirectoryListing{Path: "/home/demo", Entries: []project.DirectoryEntry{
		{Name: "..", Path: "/home"},
		{Name: "work", Path: "/home/demo/work"},
		{Name: "工作區", Path: "/home/demo/工作區"},
		{Name: "a-project-with-a-very-long-directory-name", Path: "/home/demo/a-project-with-a-very-long-directory-name"},
	}}
	answers := func(l project.DirectoryListing, err error) func(context.Context) (project.DirectoryListing, error) {
		return func(context.Context) (project.DirectoryListing, error) { return l, err }
	}
	press := func(tt *ui.Tester, key string) error {
		var found *ui.AccessInfo
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && n.Name == tr.T(key) && n.Bounds.W > 0 { //keys: addProject create browseRemoteDirectory
				found = &n
			}
		}
		if found == nil {
			return fmt.Errorf("no button %q in %q", key, tt.Texts())
		}
		tt.ClickAt(found.Bounds.Center())
		tt.Advance(500 * time.Millisecond)
		return nil
	}
	var id string
	var prefs *store.Store
	shoot := func(name string, list func(context.Context) (project.DirectoryListing, error), act func(*ui.Tester) error) {
		scenes = append(scenes, scene{
			name: "project-remote-" + name, at: "/projects/none",
			prefs: func(p *store.Store) error {
				project.ListRemoteDirectories = func(ctx context.Context, _ logic.Connection, _ string) (project.DirectoryListing, error) {
					return list(ctx)
				}
				added, err := p.AddConnection(logic.Connection{Label: "-", SSHTarget: "demo@lab"})
				prefs, id = p, added.ID
				return err
			},
			act: func(m *app.Model, tt *ui.Tester) error {
				// The window cannot switch connections yet, and nothing
				// exported reaches the one it is on.
				env := (*page.Env)(reflect.ValueOf(m).Elem().FieldByName("env").UnsafePointer())
				env.Connection = id
				// The switcher is remade only when the connections change.
				if err := prefs.UpdateConnection(logic.Connection{ID: id, Label: "lab", SSHTarget: "demo@lab"}); err != nil {
					return err
				}
				env.Queries.ConnectionsChanged()
				if err := m.Settle(tt, nil); err != nil {
					return err
				}
				if err := press(tt, "addProject"); err != nil {
					return err
				}
				return act(tt)
			},
		})
	}
	opened := func(*ui.Tester) error { return nil }
	shoot("new", answers(listing, nil), opened)
	shoot("new-invalid", answers(listing, nil), func(tt *ui.Tester) error { return press(tt, "create") })
	browse := func(tt *ui.Tester) error {
		if err := press(tt, "browseRemoteDirectory"); err != nil {
			return err
		}
		for range 20 {
			tt.Advance(100 * time.Millisecond)
			time.Sleep(10 * time.Millisecond)
		}
		return nil
	}
	shoot("picker", answers(listing, nil), browse)
	shoot("picker-empty", answers(project.DirectoryListing{Path: "/home/demo"}, nil), browse)
	shoot("picker-error", answers(project.DirectoryListing{}, errors.New("ssh: connect to host lab port 22: Connection refused")), browse)
	shoot("picker-loading", func(ctx context.Context) (project.DirectoryListing, error) {
		<-ctx.Done()
		return project.DirectoryListing{}, ctx.Err()
	}, browse)
}
