package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An upload goes when the client is done with it, when its time is up, and,
// left by a killed program, when the next one starts.
func TestUploadedZIPsDoNotPileUp(t *testing.T) {
	temp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	left := func() (names []string) {
		t.Helper()
		entries, err := os.ReadDir(temp)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}
	// Old files under our names, and under ones close to them.
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"aghub-upload-123.zip", "aghub-upload-mine.zip", "aghub-upload-.zip", "other.zip", "aghub-upload-456.zip"} {
		path := filepath.Join(temp, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// 456 is young: another running server may serve it.
		if name != "aghub-upload-456.zip" {
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	s, _ := testServer(t, nil)
	if got := strings.Join(left(), " "); got != "aghub-upload-.zip aghub-upload-456.zip aghub-upload-mine.zip other.zip" {
		t.Fatalf("after the start: %s", got)
	}

	send := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, "http://127.0.0.1/api/v1"+path, strings.NewReader(body)))
		return w
	}
	upload := func() (id, path string) {
		t.Helper()
		w := send("POST", "/archives", "zip")
		var out struct{ ID string }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusCreated {
			t.Fatalf("upload: %d %s", w.Code, w.Body)
		}
		s.archives.mu.Lock()
		defer s.archives.mu.Unlock()
		return out.ID, s.archives.m[out.ID].path
	}
	gone := func(path string) bool {
		_, err := os.Stat(path)
		return os.IsNotExist(err)
	}

	id, path := upload()
	if w := send("DELETE", "/archives/"+id, ""); w.Code != http.StatusNoContent || !gone(path) {
		t.Errorf("delete: %d, gone %v", w.Code, gone(path))
	}
	if _, ok := s.archives.path(id); ok {
		t.Error("a deleted upload is still served")
	}

	// Its time runs out with no request to notice it.
	defer func(ttl time.Duration) { archiveTTL = ttl }(archiveTTL)
	archiveTTL = 50 * time.Millisecond
	id, path = upload()
	for deadline := time.Now().Add(10 * time.Second); !gone(path); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the upload outlived its time")
		}
	}
	if _, ok := s.archives.path(id); ok {
		t.Error("an expired upload is still served")
	}
}

// A source that refuses or does not know a request without a token may be gone
// or private, which the reply says for the hint the window gives.
func TestScanSaysWhenNoTokenWentWithARefusal(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/o/private"):
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
		case strings.HasPrefix(r.URL.Path, "/o/gone"):
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer host.Close()
	s, _ := testServer(t, nil)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "GIT_ASKPASS", "SSH_ASKPASS"} {
		t.Setenv(name, "")
	}
	t.Setenv("NO_PROXY", "127.0.0.1")
	for repo, want := range map[string]string{"private": "1", "gone": "1", "broken": ""} {
		r := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/skills/git/scan", strings.NewReader(`{"url":"`+host.URL+"/o/"+repo+`.git"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if got := w.Header().Get(noTokenHeader); got != want || w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, header %q, want %q", repo, w.Code, w.Body, got, want)
		}
	}
}
