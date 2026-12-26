package platform

import (
	mygo "github.com/egoist/mygo"

	"github.com/audichuang/aghub/go-desktop/internal/store"
)

// Preferences brings the preferences file up to date, as the Tauri build does at
// start, and returns the user's theme and language, which an upgrade finds in
// that build's webview. An empty language means the system's.
func Preferences(prefs *store.Store) (theme mygo.ThemeSource, language string, err error) {
	theme = mygo.ThemeSystem
	if err = prefs.Migrate(); err != nil {
		return
	}
	stored, err := prefs.Theme()
	if err != nil {
		return
	}
	if t := mygo.ThemeSource(stored); t == mygo.ThemeLight || t == mygo.ThemeDark {
		theme = t
	}
	language, err = prefs.Language()
	return
}
