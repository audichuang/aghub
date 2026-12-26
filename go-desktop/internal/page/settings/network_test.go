package settings_test

import (
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/settings"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// shot keeps a picture of the window when AGHUB_SHOTS names a directory.
func shot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("AGHUB_SHOTS")
	if dir == "" {
		return
	}
	tt.Advance(time.Second)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, tt.Image())
}

func TestNetworkCheckShowsTheReportAndCopiesTheShareableOne(t *testing.T) {
	recorded := stub.New(stub.Options{Page: "settings"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/doctor/network" {
			recorded.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"proxy":{"source":"system","url":"http://alice:***@proxy:8080","authSchemes":["NTLM"]},"interceptor":"Corp CA",
			"routes":[{"route":"git-https","ok":false,"detail":"fatal: blocked"},{"route":"zip-download","ok":true,"detail":"served by codeload.github.com"}],
			"advice":["aghub will use the ZIP download automatically. Nothing to do.","The proxy asks for a sign-in (NTLM).","A newer line."],
			"adviceCodes":[{"code":"useZip"},{"code":"proxySignedIn","values":{"schemes":"NTLM"}},{"code":"fromALaterServer"}],"share":"Proxy: http://proxy:8080"}`)
	}))
	defer server.Close()
	env := page.NewEnv(i18n.Load("zh-Hant"), api.New(server.URL+"/api/v1"), store.Open(t.TempDir()+"/store.json"))
	env.Go("/settings?tab=application")
	show := settings.With(&fake{})
	tt := ui.NewTester(func() {
		kit.Themes(ui.Current())
		env.Mount()
		kit.Toasts("Close")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			env.Router.View(func(r *ui.Route) { show(env, r) }).Style(s.Grow(1), s.Basis(s.Px(0)), s.Align(s.Stretch))
		})
	}, 1200, 1600)
	defer tt.Close()
	if err := tt.Click("開始檢查"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !tt.HasText("Corp CA"); time.Sleep(10 * time.Millisecond) {
		tt.Advance(100 * time.Millisecond)
		if time.Now().After(deadline) {
			t.Fatalf("no report: %q", tt.Texts())
		}
	}
	all := strings.Join(tt.Texts(), "|")
	// A code is worded in the app's language; one it does not know stays the
	// server's English.
	for _, want := range []string{"NTLM", "git (HTTPS)", "fatal: blocked", "ZIP 下載",
		"aghub 會自動使用 ZIP 下載。", "Proxy 要求登入（NTLM）", "A newer line."} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in %s", want, all)
		}
	}
	if strings.Contains(all, "Nothing to do.") {
		t.Errorf("English advice in %s", all)
	}
	shot(t, tt, "network-check")
	if err := tt.Click("複製"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if got := tt.Clipboard(); got != "Proxy: http://proxy:8080" {
		t.Errorf("copied %q", got)
	}
}
