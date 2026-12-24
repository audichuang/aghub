package stub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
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
