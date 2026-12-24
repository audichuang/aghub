package settings

import (
	"runtime"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"github.com/audichuang/aghub/go-desktop/internal/platform"
)

// Host is what the page asks of the desktop beyond the API and the preferences
// file. The update check, the scheduled skill check and the onboarding replay
// have nothing behind them yet and are not here: their controls are disabled.
type Host interface {
	Name() string
	Version() string
	// ApplyTheme takes "light", "dark" or "system".
	ApplyTheme(theme string)
	ApplyLanguage(tag string)
	// Autostart is a setting of Windows alone.
	Autostart() (enabled, supported bool)
	SetAutostart(on bool) error
	LogDir() (string, error)
	// SavePath asks where to save a ZIP file, "" when the user cancels. It
	// blocks: call it off the UI thread.
	SavePath(name string) (string, error)
	Reveal(path string)
	OpenURL(url string) error
	// Picture follows the picture at url. Call it while the view is made.
	Picture(url string) func() ui.ImageSource
}

type desktop struct{}

func (desktop) Name() string    { return mygo.App.Name() }
func (desktop) Version() string { return mygo.App.Version() }

func (desktop) ApplyTheme(theme string) { mygo.Theme.SetSource(mygo.ThemeSource(theme)) }

// SetLocale would also keep an override of its own beside the preferences.
func (desktop) ApplyLanguage(tag string) { mygo.App.SetLanguages(tag) }

func (desktop) Autostart() (bool, bool) {
	if runtime.GOOS != "windows" {
		return false, false
	}
	return mygo.App.OpenAtLogin(), true
}

func (desktop) SetAutostart(on bool) error {
	if on {
		return platform.SetAutostart("on")
	}
	return platform.SetAutostart("off")
}

func (desktop) LogDir() (string, error) { return mygo.App.Path(mygo.PathLogs) }

func (desktop) SavePath(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		DefaultPath: name,
		Filters:     []mygo.FileFilter{{Name: "ZIP", Extensions: []string{"zip"}}},
	})
}

func (desktop) Reveal(path string)       { mygo.Shell.ShowItemInFolder(path) }
func (desktop) OpenURL(url string) error { return mygo.Shell.OpenExternal(url) }

func (desktop) Picture(url string) func() ui.ImageSource { return netimage.Load(url).Get }
