package stub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A route a page file adds answers like the built-in ones.
func TestPageRoute(t *testing.T) {
	serve("GET test/{id}", "none")
	s := New(Options{})
	get := func(method, path string) (int, string) {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/"+path, nil))
		body, _ := io.ReadAll(w.Result().Body)
		return w.Code, string(body)
	}
	if code, body := get(http.MethodGet, "test/1"); code != http.StatusOK || body == "" {
		t.Errorf("GET test/1 = %d %q", code, body)
	}
	if code, _ := get(http.MethodDelete, "test/1"); code != http.StatusNotFound {
		t.Errorf("DELETE test/1 = %d", code)
	}
	s.Set(Options{Broken: "test/1"})
	if code, _ := get(http.MethodGet, "test/1"); code != http.StatusInternalServerError {
		t.Errorf("broken GET test/1 = %d", code)
	}
}

// A route has one owner, whichever file records it.
func TestSecondOwnerPanics(t *testing.T) {
	for _, pattern := range []string{"GET agents", "POST skills/git/scan", "GET credentials", "GET agents/all/mcps"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was recorded twice without a word", pattern)
				}
			}()
			serve(pattern, "usage")
		}()
	}
}

// Page says what Fail and Delay reach, and changes no answer.
func TestPageChangesNoAnswer(t *testing.T) {
	s := New(Options{})
	get := func(o Options, path string) (int, string) {
		s.Set(o)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil))
		return w.Code, w.Body.String()
	}
	pages, err := fixtures.ReadDir("fixtures")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"agents", "agents/availability", "agents/disabled", "agents/all/skills", "agents/all/mcps", "skills/coverage", "credentials", "integrations/code-editors"} {
		_, want := get(Options{}, path)
		for _, page := range pages {
			if _, got := get(Options{Page: page.Name()}, path); page.IsDir() && got != want {
				t.Errorf("%s answers page %s otherwise", path, page.Name())
			}
		}
	}
	if code, _ := get(Options{Page: "settings", Fail: true}, "credentials"); code != http.StatusInternalServerError {
		t.Errorf("Fail on a page's route = %d", code)
	}
	if code, _ := get(Options{Page: "mcp", Fail: true}, "credentials"); code != http.StatusOK {
		t.Errorf("Fail on another page's route = %d", code)
	}
	start := time.Now()
	get(Options{Page: "settings", Delay: 50 * time.Millisecond}, "credentials")
	if time.Since(start) < 50*time.Millisecond {
		t.Error("Delay did not hold a page's route back")
	}
}

// Repositories and sessions are told apart by what the request says.
func TestAnswersFollowTheRequest(t *testing.T) {
	for _, c := range []struct{ method, path, body, want string }{
		{"POST", "skills/git/scan", `{"url":"https://github.com/acme/agent-skills"}`, "session-1"},
		{"POST", "skills/git/scan", `{"url":"https://github.com/anthropics/skills"}`, "scan-1"},
		{"POST", "skills/git/install", `{"session_id":"session-1"}`, "release-checklist"},
		{"POST", "skills/git/install", `{"session_id":"scan-1"}`, "docx"},
		{"POST", "skills/apply-updates", `{"source":"https://github.com/acme/agent-skills"}`, "pdf-tools"},
		{"POST", "skills/install", `{"source":"anthropics/skills"}`, `"success": true,`},
		{"POST", "skills/install", `{"source":"github/anthropics/skills"}`, "could not resolve host"},
	} {
		w := httptest.NewRecorder()
		New(Options{}).ServeHTTP(w, httptest.NewRequest(c.method, "/api/v1/"+c.path, strings.NewReader(c.body)))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s %s: %d %.90s, want %s", c.path, c.body, w.Code, w.Body.String(), c.want)
		}
	}
}

// A write names its project in the body.
func TestProjectWrite(t *testing.T) {
	for body, want := range map[string]string{`{"scope":"global"}`: `"global"`, `{"scope":"project","project_root":"/x"}`: `"project"`} {
		w := httptest.NewRecorder()
		New(Options{}).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/skills/repair", strings.NewReader(body)))
		if !strings.Contains(w.Body.String(), `"scope": `+want) {
			t.Errorf("%s: %.80s", body, w.Body.String())
		}
	}
}

func TestProjectSources(t *testing.T) {
	for scope, want := range map[string]string{"global": "anthropics/skills", "project": "acme/project-skills"} {
		w := httptest.NewRecorder()
		New(Options{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills/sources?scope="+scope, nil))
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("scope %s: %s", scope, w.Body.String())
		}
	}
}
