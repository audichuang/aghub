package settings

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"runtime"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"

	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/platform"
	"github.com/audichuang/aghub/go-desktop/internal/updater"
)

// Schedule is the scheduled skill check as the desktop knows it.
type Schedule struct {
	// Unavailable: this build cannot register the task.
	Unavailable bool
	// Enabled: the system has the job and will run it.
	Enabled bool
	// CLIPath is the aghub-cli found on PATH, "" when none is.
	CLIPath string
	// Gone is the program the job runs when that file no longer exists.
	Gone string
	// LastExit is the status of the job's last run, 0 when it did not fail.
	LastExit int
	// Last is what the latest scheduled run wrote, the zero value when none has;
	// Unread is why it could not be read.
	Last   logic.LastSkillCheck
	Unread string
}

// Host is what the page asks of the desktop beyond the API and the preferences
// file.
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

	// CanUpdate reports that this build can update itself.
	CanUpdate() bool
	// CheckUpdate is the version on offer, "" when this one is current. It
	// blocks, as do the calls below that return an error.
	CheckUpdate() (version string, err error)
	// InstallUpdate downloads and installs it, reporting the percentage, -1
	// while the size is unknown.
	InstallUpdate(progress func(percent int)) error
	Restart()

	Schedule() (Schedule, error)
	// ResolveCLI checks a path the user gave and returns the one to keep.
	ResolveCLI(path string) (string, error)
	SetSchedule(on bool, cliPath string) (Schedule, error)
}

type desktop struct{}

func (desktop) Name() string    { return mygo.App.Name() }
func (desktop) Version() string { return mygo.App.Version() }

func (desktop) ApplyTheme(theme string) { mygo.Theme.SetSource(mygo.ThemeSource(theme)) }

// SetLocale would also keep an override of its own beside the preferences.
func (desktop) ApplyLanguage(tag string) { mygo.App.SetLanguages(tag) }

func (desktop) Autostart() (bool, bool) { return platform.Autostart() }

func (desktop) SetAutostart(on bool) error {
	if on {
		return platform.SetAutostart("on")
	}
	return platform.SetAutostart("off")
}

func (desktop) LogDir() (string, error) { return mygo.App.Path(mygo.PathLogs) }

func (desktop) SavePath(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      mygo.FocusedWindow(), // or the dialog can hide behind the app
		DefaultPath: name,
		Filters:     []mygo.FileFilter{{Name: "ZIP", Extensions: []string{"zip"}}},
	})
}

func (desktop) Reveal(path string)       { mygo.Shell.ShowItemInFolder(path) }
func (desktop) OpenURL(url string) error { return mygo.Shell.OpenExternal(url) }

func (desktop) Picture(url string) func() ui.ImageSource { return netimage.Load(url).Get }

// offered is the update of the last check. The page never checks and installs at
// the same time.
var offered *updater.Update

func (desktop) CanUpdate() bool { return updater.Enabled() }

func (d desktop) CheckUpdate() (string, error) {
	var err error
	if offered, err = updater.Check(context.Background(), d.Version()); offered == nil || err != nil {
		return "", err
	}
	return offered.Version, nil
}

func (desktop) InstallUpdate(progress func(percent int)) error {
	err := offered.Install(context.Background(), progress)
	if err == nil && runtime.GOOS == "windows" {
		// The installer replaces this exe once it is gone and starts the new
		// one, so there is no restart to offer.
		mygo.App.Quit()
		select {}
	}
	return err
}

func (desktop) Restart() { mygo.App.Relaunch() }

func lastCheckPath() string {
	return logic.LastCheckPath(runtime.GOOS, os.Getenv, os.UserHomeDir)
}

func (desktop) Schedule() (Schedule, error) {
	system, err := platform.SystemScheduler()
	if err != nil {
		return Schedule{}, err
	}
	job, err := system.Job()
	if err != nil {
		return Schedule{}, err
	}
	out := Schedule{Unavailable: !system.Supported(), Enabled: job.On, Gone: job.Gone, LastExit: job.LastExit}
	out.CLIPath, _ = platform.ResolveCLI("") // none is what the page then says
	b, err := os.ReadFile(lastCheckPath())
	if err == nil {
		err = json.Unmarshal(b, &out.Last)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		out.Last, out.Unread = logic.LastSkillCheck{}, err.Error()
	}
	return out, nil
}

func (desktop) ResolveCLI(path string) (string, error) { return platform.ResolveCLI(path) }

func (d desktop) SetSchedule(on bool, cliPath string) (Schedule, error) {
	system, err := platform.SystemScheduler()
	if err == nil && on {
		err = system.Enable(cliPath, lastCheckPath())
	} else if err == nil {
		err = system.Disable()
	}
	if err != nil {
		return Schedule{}, err
	}
	return d.Schedule()
}
