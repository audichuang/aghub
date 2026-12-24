package main

import (
	"errors"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/page/onboarding"
	"github.com/audichuang/aghub/go-desktop/internal/store"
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
}
