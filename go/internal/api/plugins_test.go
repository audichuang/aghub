package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/plugins"
	"github.com/audichuang/aghub/go/internal/testhome"
)

// The routes the desktop uses, on a network that blocks git (Go only).
func TestPluginRoutesWithGitBlocked(t *testing.T) {
	s, _ := testServer(t, nil)
	w := testhome.NewPluginWorld(t, "fail")
	zips := map[string]string{}
	serve := func(version string) {
		zips["https://github.com/acme/market.git"] = w.Zip("acme/market", 'a', map[string]string{
			".claude-plugin/marketplace.json": `{"name":"acme","plugins":[{"name":"near","source":"./near"}]}`,
			"near/.claude-plugin/plugin.json": `{"name":"near","version":"` + version + `"}`,
		})
	}
	real := plugins.OpenArchive
	plugins.OpenArchive = func(source git.SourceRef) *git.Archive {
		if file, ok := zips[source.URL]; ok {
			return git.NewFileArchive(file)
		}
		return git.NewFileArchive(w.Dir + "/blocked.zip")
	}
	t.Cleanup(func() { plugins.OpenArchive = real })

	var reply http.Header
	archive := ""
	check := func(method, path, body string, status int, wants ...string) {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1/api/v1"+path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if archive != "" {
			r.Header.Set(archiveHeader, archive)
		}
		recorded := httptest.NewRecorder()
		s.ServeHTTP(recorded, r)
		code, got := recorded.Code, recorded.Body.String()
		reply = recorded.Header()
		if code != status {
			t.Fatalf("%s %s: %d %s\n%v", method, path, code, got, w.Calls())
		}
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s %s: %q missing in %s", method, path, want, got)
			}
		}
		if strings.Contains(got, w.Dir) && code != 200 {
			t.Errorf("a local path in %s", got)
		}
	}
	check("POST", "/plugins/marketplaces", `{"source":"acme/market"}`, 400,
		"PLUGIN_MARKETPLACE_ADD_FAILED", "Routes tried:", "plugin marketplace add acme/market --archive", "archive/HEAD.zip")
	if reply.Get(blockedHeader) == "" {
		t.Error("a marketplace no route reached is not reported")
	}
	// The ZIP of another branch does not become the default one's content.
	s.archives.add("dev", w.ZipOf("acme/market", "dev", 'd', map[string]string{
		".claude-plugin/marketplace.json": `{"name":"acme","plugins":[]}`}))
	archive = "dev"
	check("POST", "/plugins/marketplaces", `{"source":"acme/market"}`, 400, "'market-dev'", "the default branch")
	archive = ""
	serve("1.0.0")
	check("POST", "/plugins/marketplaces", `{"source":"acme/market"}`, 200,
		"Added marketplace 'acme'. git could not reach github.com; used the ZIP download: acme/market@aaaaaaa")
	if reply.Get(viaZipHeader) != "1" {
		t.Error("the ZIP stood in for git unsaid")
	}
	check("POST", "/plugins/install", `{"plugin_id":"near@acme"}`, 200, "installed successfully (version: 1.0.0)")
	serve("2.0.0")
	check("POST", "/plugins/update", `{"plugin_id":"near@acme"}`, 200, "updated successfully (version: 2.0.0)", "new major version")
	serve("2.1.0")
	check("POST", "/plugins/marketplaces/acme/update", "", 200, "Updated marketplace 'acme'", "ZIP download")
	serve("1.0.0")
	check("POST", "/plugins/update", `{"plugin_id":"near@acme"}`, 400, "PLUGIN_UPDATE_FAILED", "older than the installed")
	serve("2.2.0")
	check("POST", "/plugins-market/update", "", 200, `"updated_count":1`)
}
