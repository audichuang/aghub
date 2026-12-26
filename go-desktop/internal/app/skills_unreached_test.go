package app

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// No route reaches either source: opening the page says so in a banner and asks
// nothing. Its one action goes through the sources, and a ZIP chosen there takes
// its source off the list while the other stays.
func TestUnreachedSourcesAreABannerNotAQuestion(t *testing.T) {
	blocked := base64.StdEncoding.EncodeToString([]byte(`[
		{"source":"https://github.com/o/one","routes":[{"route":"git-https","reason":"one is blocked"}]},
		{"source":"https://github.com/o/two","routes":[{"route":"git-https","reason":"two is blocked"}]}]`))
	recorded := stub.New(stub.Options{})
	m, tt := open(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/archives":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(201)
			io.WriteString(w, `{"id":"z1"}`)
		case r.URL.Path == "/api/v1/skills/check-updates":
			w.Header().Set("Content-Type", "application/json")
			if r.Header.Get("X-Aghub-Archive") != "" {
				io.WriteString(w, `{"results":[{"name":"pdf","scope":"global","status":"updateAvailable"}]}`)
				return
			}
			w.Header().Set("X-Aghub-Blocked", blocked)
			io.WriteString(w, `{"results":[{"name":"pdf","scope":"global","status":"uncheckable","reason":"network"}]}`)
		default:
			recorded.ServeHTTP(w, r)
		}
	}))
	file := filepath.Join(t.TempDir(), "one.zip")
	if err := os.WriteFile(file, []byte("zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	real := page.PickZIP
	page.PickZIP = func() (string, error) { return file, nil }
	t.Cleanup(func() { page.PickZIP = real })

	banner, title := zh.T("unreachedSources", "count", 2), zh.T("unreachedSourcesTitle")
	if !tt.HasText(banner) {
		t.Fatalf("no banner: %q", tt.Texts())
	}
	for _, unasked := range []string{title, "one is blocked", zh.T("chooseDownloadedZip")} {
		if tt.HasText(unasked) {
			t.Fatalf("%q is shown with no action of the user: %q", unasked, tt.Texts())
		}
	}
	click(t, m, tt, zh.T("unreachedSourcesShow"))
	for _, want := range []string{title, "https://github.com/o/one", "one is blocked", "https://github.com/o/two", "two is blocked"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	// The first of the two buttons is the first source's.
	click(t, m, tt, zh.T("chooseDownloadedZip"))
	if err := m.Settle(tt, func() bool { return tt.HasText(zh.T("unreachedSources", "count", 1)) }); err != nil {
		t.Fatalf("%v: %q", err, tt.Texts())
	}
	if tt.HasText("one is blocked") || !tt.HasText("two is blocked") {
		t.Errorf("the list after the first ZIP: %q", tt.Texts())
	}
}
