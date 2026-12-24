package platform

import (
	"os"
	"slices"
	"testing"
	"time"

	mygo "github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

// A fake desktop: nothing is shown or registered.
func TestMain(m *testing.M) { os.Exit(apptest.Run(m)) }

func newWindow(t *testing.T) *mygo.Window {
	w := mygo.NewWindow(mygo.WindowOptions{Content: ui.View(func() {})})
	t.Cleanup(w.Destroy)
	return w
}

func TestWindowsKeepsTheWindowInTheTray(t *testing.T) {
	w := newWindow(t)
	attach("windows", w, i18n.Load("en"), nil)

	w.Close()
	if w.IsDestroyed() || w.IsVisible() {
		t.Fatalf("close: destroyed %v, visible %v", w.IsDestroyed(), w.IsVisible())
	}
	restore()
	if !w.IsVisible() {
		t.Fatal("not shown again")
	}
	w.Minimize()
	if w.IsVisible() {
		t.Error("minimize left it in the taskbar")
	}
	restore()
	if !w.IsVisible() || w.IsMinimized() {
		t.Errorf("after restore: visible %v, minimized %v", w.IsVisible(), w.IsMinimized())
	}
}

func TestElsewhereCloseCloses(t *testing.T) {
	w := newWindow(t)
	attach("linux", w, i18n.Load("en"), nil)
	w.Close()
	if !w.IsDestroyed() {
		t.Error("the window outlived its close")
	}
}

func TestMacMenu(t *testing.T) {
	var went []string
	attach("darwin", newWindow(t), i18n.Load("en"), func(route string) { went = append(went, route) })
	var labels []string
	var chosen []*mygo.MenuItem
	for _, top := range mygo.App.Menu().Items() {
		labels = append(labels, top.Label)
		for _, item := range top.Submenu {
			if item.Click != nil {
				chosen = append(chosen, item)
			}
		}
	}
	if want := []string{"aghub", "Agent", "Edit", "Control"}; !slices.Equal(labels, want) {
		t.Errorf("menus %q, want %q", labels, want)
	}
	for _, item := range chosen {
		item.Click(item, nil)
	}
	want := []string{"/settings?tab=application", "/settings", "/skills-sh", "/mcp"}
	if !slices.Equal(went, want) {
		t.Errorf("went to %q, want %q", went, want)
	}
}

// As lib.rs localized_tray_text.
func TestTrayText(t *testing.T) {
	for locale, want := range map[string]string{
		"zh-Hant-TW": "顯示 aghub", "zh_TW": "顯示 aghub", "zh-HK": "顯示 aghub",
		"zh-CN": "显示 aghub", "zh-Hans-TW": "显示 aghub", "en-US": "Show aghub", "": "Show aghub",
	} {
		if show, _ := trayText(locale); show != want {
			t.Errorf("trayText(%q) = %q, want %q", locale, show, want)
		}
	}
}

func TestDoubleClick(t *testing.T) {
	at, n := time.Unix(1000, 0), 0
	click := doubleClick(func() time.Time { return at }, func() { n++ })
	for _, step := range []struct {
		after time.Duration
		want  int
	}{{0, 0}, {100 * time.Millisecond, 1}, {100 * time.Millisecond, 1}, {time.Second, 1}, {400 * time.Millisecond, 2}} {
		at = at.Add(step.after)
		if click(); n != step.want {
			t.Errorf("after %v: %d, want %d", step.after, n, step.want)
		}
	}
}
