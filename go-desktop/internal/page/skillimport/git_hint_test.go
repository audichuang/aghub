package skillimport_test

import (
	"io"
	"net/http"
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
	"github.com/audichuang/aghub/go-desktop/internal/page/skillimport"
	"github.com/audichuang/aghub/go-desktop/internal/store"
)

// A refused scan advises checking the token only when one was sent: without
// one, the source is gone or private.
func TestScanHintWithoutAToken(t *testing.T) {
	table := i18n.Load("zh-Hant")
	for noToken, want := range map[string]string{"1": "scanSourceGoneOrPrivate", "": "scanFailedHint"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path != "/api/v1/skills/git/scan" {
				http.NotFound(w, r)
				return
			}
			if noToken != "" {
				w.Header().Set("X-Aghub-No-Token", noToken)
			}
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"Failed to access repository: authentication required","code":"CLONE_FAILED"}`)
		}))
		env := page.NewEnv(table, api.New(server.URL+"/api/v1"), store.Open(filepath.Join(t.TempDir(), "store.json")))
		tt := ui.NewTester(func() {
			kit.Themes(ui.Current())
			env.Mount()
			kit.Toasts("Close")
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				skillimport.ImportGitPanel(env, skillimport.GitOptions{InitialURL: "https://github.com/o/gone", OnDone: func() {}})
			})
		}, 1200, 1600)
		if err := tt.Click(table.T("scanRepo")); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); !tt.HasText(table.T("scanFailed")) && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			tt.Advance(100 * time.Millisecond)
		}
		if !tt.HasText(table.T(want)) {
			t.Errorf("token header %q: no %q in %q", noToken, table.T(want), tt.Texts())
		}
		tt.Close()
		server.Close()
	}
}
