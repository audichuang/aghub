package parity

// The routes of the desktop app that fetch a source, on networks that block git
// (#120). Rust has no way around those, so git's own result is the reference.

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestAPIBlockedNetworks(t *testing.T) {
	if oracleBin == "" {
		unavailable(t, "AGHUB_ORACLE is not set")
	}
	g := newFakeGithub(t)
	first := g.commit("r", skillFiles("v1"))
	second := g.commit("r", map[string]string{"skills/alpha/SKILL.md": skillMD("alpha", "v2"), "skills/alpha/added.txt": "new\n"})
	base := tempBase(t)
	apiBlocked := map[string]bool{"api.github.com": true}

	run := func(name string, n network) (trees []string) {
		s := g.sandbox(t, base, name, n)
		defer s.wipe()
		// No keyring, and so no stored token, on any machine.
		s.Vars["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=/nonexistent/aghub-parity-bus"
		url, server := startAPI(t, s, goBin, "dev")
		defer func() { server.Process.Kill(); server.Wait() }()
		forward := tokens()
		call := func(request, body string, wants ...string) {
			t.Helper()
			a := ask(t, s, url, send(request, body, forward))
			if a.status != http.StatusOK {
				t.Fatalf("%s: %d %s", request, a.status, a.body)
			}
			for _, want := range wants {
				if !strings.Contains(a.body, want) {
					t.Errorf("%s: no %q in %s", request, want, a.body)
				}
			}
		}
		g.reset("r", first)
		scan := apiCall{request: "POST /skills/git/scan", body: `{"url":"https://github.com/o/r"}`, header: []string{forward}}
		answer, session := askScan(t, s, url, scan, "")
		if answer.status != http.StatusOK || !strings.Contains(answer.body, `"branches":["main"],"current_branch":"main"`) {
			t.Fatalf("scan: %+v", answer)
		}
		call("POST /skills/git/install", `{"session_id":"`+session+`","skill_paths":["skills/alpha"],"agents":["claude"],"scope":"global"}`, `"success":true`)
		call("POST /skills/install", `{"source":"o/r","agents":["claude"],"skills":["beta"],"scope":"global"}`, `"success":true`)
		trees = append(trees, installedTree(s))
		call("GET /skills/check-updates?scope=global", "", `"status":"upToDate"`)
		g.reset("r", second)
		call("GET /skills/check-updates?scope=global", "", `"status":"updateAvailable"`)
		call("GET /skills/sources/diff?source=o/r&scope=global", "", `"state":"installedOutdated"`)
		call("POST /skills/apply-update", `{"name":"alpha","scope":"global","confirm":true}`, `"success":true`)
		return append(trees, installedTree(s))
	}
	want := run("o", network{git: "works", policy: policy{block: apiBlocked}})
	if slices.Contains(g.asked(), "codeload.github.com") {
		t.Fatal("the reference was not fetched by git")
	}
	if !strings.Contains(want[0], "beta") || !strings.Contains(want[1], "added.txt") {
		t.Fatal("the reference install is not what was expected:\n", want)
	}
	for _, n := range []network{
		{name: "git and API blocked", git: "fails", policy: policy{block: apiBlocked}},
		{name: "git refused by the proxy", git: "403", policy: policy{block: apiBlocked}},
	} {
		t.Run(n.name, func(t *testing.T) {
			for i, got := range run("g", n) {
				if got != want[i] {
					t.Errorf("files differ from git's\n%s", lineDiff(want[i], got))
				}
			}
		})
	}
}
