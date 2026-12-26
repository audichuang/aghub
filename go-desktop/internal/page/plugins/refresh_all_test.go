package plugins

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// With every route blocked, "refresh all" offers each source its ZIP, as
// refreshing one does: the server can only use a ZIP for the source named.
func TestRefreshAllOffersEveryBlockedSourceItsZIP(t *testing.T) {
	f := open(t, stub.Options{})
	recorded := f.inner
	f.set(func() {
		f.inner = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
			name, update := strings.CutPrefix(path, "plugins/marketplaces/")
			name, update2 := strings.CutSuffix(name, "/update")
			switch {
			case path == "archives":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(201)
				io.WriteString(w, `{"id":"z1"}`)
			case update && update2 && r.Header.Get("X-Aghub-Archive") == "" && name == "superpowers-marketplace",
				update && update2 && r.Header.Get("X-Aghub-Archive") == "" && name == "claude-plugins-official":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Aghub-Blocked", base64.StdEncoding.EncodeToString(
					[]byte(`[{"source":"https://github.com/o/`+name+`","marketplace":"`+name+`","routes":[]}]`)))
				w.WriteHeader(502)
				io.WriteString(w, `{"error":"could not fetch","code":"PLUGIN_MARKETPLACE_UPDATE_FAILED"}`)
			default:
				recorded.ServeHTTP(w, r)
			}
		})
	})
	file := filepath.Join(t.TempDir(), "m.zip")
	if err := os.WriteFile(file, []byte("zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	var asked []string
	f.Env.API.AskZIP = func(_ context.Context, b api.Blocked) string {
		asked = append(asked, b.Marketplace)
		return file
	}
	f.sourcesTab()
	f.click(f.tr("marketplaceRefreshAll"))
	f.see(f.tr("marketplaceUpdatedCount", "count", 3))
	slices.Sort(asked)
	if got := strings.Join(asked, " "); got != "claude-plugins-official superpowers-marketplace" {
		t.Errorf("asked for %q", got)
	}
}
