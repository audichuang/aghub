// Package pagetest runs one page over the stub's recordings, without the app
// around it.
package pagetest

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// Page is a page under test, in zh-Hant, with a preferences file of its own.
type Page struct {
	*ui.Tester
	Env  *page.Env
	Stub *stub.Server
}

// Open shows view at the location at, and waits for what it reads. prepare,
// which may be nil, seeds the preferences.
func Open(t *testing.T, at string, view func(*page.Env, *ui.Route), o stub.Options, prepare func(*store.Store) error) Page {
	t.Helper()
	handler := stub.New(o)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	prefs := store.Open(filepath.Join(t.TempDir(), "store.json"))
	// Migrating a file with no version empties it, so before seeding.
	if err := prefs.Migrate(); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		if err := prepare(prefs); err != nil {
			t.Fatal(err)
		}
	}
	env := page.NewEnv(i18n.Load("zh-Hant"), api.New(server.URL+"/api/v1"), prefs)
	env.Go(at)
	tt := ui.NewTester(func() {
		c := ui.Current()
		kit.Themes(c)
		env.Mount()
		kit.Toasts("Close")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			env.Router.View(func(r *ui.Route) { view(env, r) }).Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch))
		})
	}, 1200, 800)
	t.Cleanup(tt.Close)
	p := Page{Tester: tt, Env: env, Stub: handler}
	p.Settle(t)
	return p
}

// Settle advances the window until nothing is being fetched.
func (p Page) Settle(t *testing.T) {
	t.Helper()
	quiet := 0
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		p.Advance(50 * time.Millisecond)
		a := p.Env.Agents()
		if (a.Loaded || a.Err != nil) && !p.Env.Busy() {
			// A page opens its queries a frame after it may.
			quiet++
		} else {
			quiet = 0
		}
		if quiet >= 5 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the page did not settle: %q", p.Texts())
}
