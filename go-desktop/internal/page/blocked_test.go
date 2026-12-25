package page_test

import (
	"context"
	"encoding/base64"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
)

// A blocked scan asks in a dialog, and the chosen ZIP finishes it.
func TestBlockedSourceOffersTheZIP(t *testing.T) {
	blocked := base64.StdEncoding.EncodeToString([]byte(`[{"source":"https://github.com/o/r","download":"https://github.com/o/r/archive/HEAD.zip","routes":[
		{"route":"git-https","reason":"fatal: unable to access: Failed to connect to github.com port 443"},
		{"route":"zip-download","reason":"proxyconnect tcp: dial tcp 127.0.0.1:9: connect: connection refused"}]}]`))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/archives":
			w.WriteHeader(201)
			io.WriteString(w, `{"id":"z1"}`)
		case r.URL.Path == "/api/v1/skills/git/scan" && r.Header.Get("X-Aghub-Archive") == "z1":
			io.WriteString(w, `{"session_id":"s","skills":[],"branches":[],"current_branch":""}`)
		case r.URL.Path == "/api/v1/skills/git/scan":
			w.Header().Set("X-Aghub-Blocked", blocked)
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"Failed to access repository","code":"CLONE_FAILED"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "r.zip")
	if err := os.WriteFile(file, []byte("zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	real := page.PickZIP
	page.PickZIP = func() (string, error) { return file, nil }
	defer func() { page.PickZIP = real }()

	env := page.NewEnv(i18n.Load("zh-Hant"), api.New(server.URL+"/api/v1"), store.Open(filepath.Join(t.TempDir(), "store.json")))
	tt := ui.NewTester(func() {
		kit.Themes(ui.Current())
		env.Mount()
		env.ZIPDialog()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
	}, 1200, 800)
	defer tt.Close()
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			tt.Advance(100 * time.Millisecond)
			if ok() {
				return
			}
		}
		t.Fatalf("no %s: %q", what, tt.Texts())
	}

	scan := func() chan error {
		done := make(chan error, 1)
		go func() {
			_, err := env.API.GitScan(context.Background(), api.GitScanRequest{URL: "https://github.com/o/r"}, "")
			done <- err
		}()
		until("dialog", func() bool { return tt.HasText("無法連到 https://github.com/o/r") })
		return done
	}
	var result error
	answered := func(done chan error) func() bool {
		return func() bool {
			select {
			case result = <-done:
				return true
			default:
				return false
			}
		}
	}

	done := scan()
	for _, text := range []string{"git (HTTPS)", "ZIP 下載", "打開下載頁", "選擇下載好的 ZIP"} {
		if !tt.HasText(text) {
			t.Errorf("no %q in %q", text, tt.Texts())
		}
	}
	if dir := os.Getenv("AGHUB_SHOTS"); dir != "" {
		tt.Advance(time.Second)
		f, err := os.Create(filepath.Join(dir, "blocked-dialog.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		png.Encode(f, tt.Image())
	}
	if err := tt.Click("打開下載頁"); err != nil {
		t.Fatal(err)
	}
	until("browser", func() bool { return len(tt.OpenedURLs()) == 1 })
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	until("the failure", answered(done))
	if result == nil {
		t.Error("cancelling succeeded")
	}

	done = scan()
	if err := tt.Click("選擇下載好的 ZIP"); err != nil {
		t.Fatal(err)
	}
	until("the scan", answered(done))
	if result != nil {
		t.Error(result)
	}
}
