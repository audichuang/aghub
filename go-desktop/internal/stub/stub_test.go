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

// A page may record a route its own way, a built-in one too, which Fail and
// Delay then reach; every other page gets the owner's. The fixtures stand for
// pages "disabled" and "usage".
func TestPagesShareARoute(t *testing.T) {
	serve("GET test/shared", "disabled")
	override("GET test/shared", "usage")
	override("GET agents", "usage")
	for name, twice := range map[string]func(){
		"a second owner":      func() { serve("GET test/shared", "usage") },
		"a built-in's second": func() { serve("GET agents", "usage") },
		"a second override":   func() { override("GET agents", "usage") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was recorded without a word", name)
				}
			}()
			twice()
		}()
	}
	s := New(Options{})
	get := func(o Options, path string) (int, string) {
		s.Set(o)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil))
		return w.Code, w.Body.String()
	}
	fixture := func(name string) string {
		b, err := fixtures.ReadFile("fixtures/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, c := range []struct{ page, path, want string }{
		{"disabled", "test/shared", "disabled"},
		{"usage", "test/shared", "usage"},
		{"", "test/shared", "disabled"},
		{"usage", "agents", "usage"},
		{"disabled", "agents", "agents"},
	} {
		if _, body := get(Options{Page: c.page}, c.path); body != fixture(c.want) {
			t.Errorf("page %q, %s: not %s.json: %.60s", c.page, c.path, c.want, body)
		}
	}
	if code, _ := get(Options{Page: "usage", Fail: true}, "test/shared"); code != http.StatusInternalServerError {
		t.Errorf("Fail on a page's route = %d", code)
	}
	start := time.Now()
	get(Options{Page: "usage", Delay: 50 * time.Millisecond}, "test/shared")
	if time.Since(start) < 50*time.Millisecond {
		t.Error("Delay did not hold a page's route back")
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
