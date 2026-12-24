package main

// The frame around the pages, and the states of the toast it hosts.

import (
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

func init() {
	// The preferences make the id, so the location is known once they are seeded.
	var project logic.Project
	scenes = append(scenes,
		scene{name: "frame-project", at: "/settings", prefs: func(p *store.Store) (err error) {
			if project, err = p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app"); err != nil {
				return err
			}
			_, err = p.AddProject(logic.LocalConnectionID, "docs-site", "/Users/demo/docs-site")
			return err
		}, act: func(m *app.Model, tt *ui.Tester) error {
			m.Navigate("/projects/" + project.ID)
			return m.Settle(tt, nil)
		}},
		scene{name: "frame-settings", at: "/settings"},
	)
	// The kinds the React app raises, one at a time: behind the front toast
	// a collapsed stack shows nothing.
	for name, o := range map[string]kit.ToastOptions{
		"toast-action": {Status: kit.StatusSuccess, Title: "更新已下載完成", Description: "重新啟動後即套用新版本。", Action: "立即重新啟動", ActionVariant: kit.Tertiary, Persist: true},
		"toast-lines":  {Status: kit.StatusWarning, Title: "2 個技能無法更新", Description: "release-checklist: authentication required\ndataviz: network unreachable", Persist: true},
		"toast-error":  {Status: kit.StatusDanger, Title: "無法連線到遠端", Description: "ssh: connection refused", Action: "重試", OnAction: func() {}, Persist: true},
	} {
		scenes = append(scenes, scene{name: name, view: func() func() { return toast(o) }})
	}
}

// toast shows one, raised once.
func toast(o kit.ToastOptions) func() {
	raised := false
	return func() {
		c := ui.Current()
		kit.Themes(c)
		kit.Toasts("Close")
		if !raised {
			raised = true
			kit.ShowToast(c, o)
		}
	}
}
