package main

import (
	"errors"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/onboarding"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	// Every scene has fresh preferences; only these show the welcome.
	onboarding.FirstRunWelcome = false
	// The clips are on a CDN, which the baselines cut off too.
	onboarding.OpenVideo = func(string) (*ui.VideoPlayer, error) { return nil, errors.New("offline") }

	welcome := func(name string, steps ...connStep) {
		scenes = append(scenes, scene{
			name: "onboarding-" + name, at: "/skills",
			prefs: func(*store.Store) error {
				onboarding.FirstRunWelcome = true
				return nil
			},
			act: func(_ *app.Model, tt *ui.Tester) error {
				onboarding.FirstRunWelcome = false
				for _, step := range steps {
					if err := step(tt); err != nil {
						return err
					}
				}
				tt.MoveTo(ui.Point{X: 600, Y: 20})
				connWait(tt)
				return nil
			},
		})
	}
	tour := []connStep{connClick("下一步", "下一步", "開始使用")}
	next := connClick("下一步")
	welcome("welcome")
	welcome("welcome-projects", connClick("下一步", "下一步"))
	welcome("tour-sidebar", tour...)
	welcome("tour-mcp", append(tour, next)...)
	welcome("tour-settings", append(tour, next, next, next)...)
	welcome("tour-setup", append(tour, next, next, next, connClick("繼續"))...)

	for i, name := range []string{"resources", "search", "add", "detail", "bulk"} {
		scenes = append(scenes, scene{
			name: "onboarding-tour-project-" + name, at: "/skills", stub: stub.Options{Page: "project"},
			prefs: func(prefs *store.Store) error {
				_, err := prefs.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
				return err
			},
			act: func(m *app.Model, tt *ui.Tester) error {
				onboarding.StartProjectTour(m.Env())
				for range 6 {
					connWait(tt)
				}
				// Until the project's page names its parts (page.TourAnchor) the
				// picture is the toast saying the tour could not start.
				if _, ok := page.Anchored(m.Env(), "project-resources"); !ok {
					return nil
				}
				for range i {
					if err := next(tt); err != nil {
						return err
					}
				}
				tt.MoveTo(ui.Point{X: 600, Y: 20})
				connWait(tt)
				return nil
			},
		})
	}
}
