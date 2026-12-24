package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	// The React run opens the same skill through ?skill=.
	const at = "/skills?skill=pdf"
	scenes = append(scenes,
		scene{name: "selected", at: at},
		scene{name: "search", at: at, act: func(_ *app.Model, tt *ui.Tester) error {
			// Typed as the browser run typed it, which leaves the field focused.
			if err := tt.Focus(i18n.Load("zh-Hant").T("searchSkills")); err != nil {
				return err
			}
			tt.Type("doc")
			return nil
		}},
		scene{name: "empty", at: at, stub: stub.Options{Empty: true}},
		scene{name: "loading", at: at, stub: stub.Options{Delay: time.Hour}, loading: true},
		scene{name: "error", at: at, stub: stub.Options{Fail: true}},
		scene{name: "conn-error", at: at, refused: true},
	)
}
