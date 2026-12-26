package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
)

// Start is the window's content: the app over the API at the address connect
// gives, or why it gave none, with a way to try again. show makes the app, once.
func Start(t i18n.Table, connect func() (string, error), show func(base string) *Model) func() {
	base, err := connect()
	failed := ui.NewSignal(err != nil)
	var model *Model
	return func() {
		kit.DynamicOn(failed.Get, func(down bool) {
			if !down {
				if model == nil {
					model = show(base)
				}
				model.View()
				return
			}
			c := ui.Current()
			kit.Themes(c)
			why := ui.NewSignal(err.Error())
			fullWindow(func() {
				kit.DynamicOn(why.Get, func(reason string) {
					page.ErrorCard(t.T("connStatusError"), t.T("connErrorTitle", "label", t.T("connLocal")), reason, func() {
						kit.Button(kit.Primary, kit.ButtonMd, "", t.T("connRetry"), func() {
							if base, err = connect(); err == nil {
								failed.Set(false)
								return
							}
							why.Set(err.Error())
						})
					})
				})
			})
		})
	}
}
