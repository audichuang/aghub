package api

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/update"
)

// Git is blocked: the reply says why per route, and an uploaded ZIP then stands
// in for the network through scan, install and diff.
func TestSkillRoutesWithGitBlockedTakeAZip(t *testing.T) {
	s, _ := testServer(t, nil)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("NO_PROXY", "")

	send := func(method, path, body, archive string) (*httptest.ResponseRecorder, string) {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1/api/v1"+path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if archive != "" {
			r.Header.Set(archiveHeader, archive)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w, w.Body.String()
	}

	const url = `{"url":"https://github.com/aghub-zip-test/pack"}`
	w, body := send("POST", "/skills/git/scan", url, "")
	text, _ := base64.StdEncoding.DecodeString(w.Header().Get(blockedHeader))
	var blocked []git.Blocked
	if err := json.Unmarshal(text, &blocked); err != nil || w.Code != 400 || len(blocked) != 1 {
		t.Fatalf("%d %s, header %q: %v", w.Code, body, text, err)
	}
	b := blocked[0]
	if b.Source != "https://github.com/aghub-zip-test/pack" || !strings.HasSuffix(b.Download, "/aghub-zip-test/pack/archive/HEAD.zip") {
		t.Errorf("%+v", b)
	}
	var routes []string
	for _, r := range b.Routes {
		routes = append(routes, r.Route)
		if r.Reason == "" {
			t.Errorf("no reason for %s", r.Route)
		}
	}
	if got := strings.Join(routes, " "); !strings.HasSuffix(got, "git-https zip-download") {
		t.Errorf("routes %q", got)
	}

	var file bytes.Buffer
	z := zip.NewWriter(&file)
	f, err := z.Create("pack-main/skills/hello/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("---\nname: hello\ndescription: says hello\n---\nHello.\n"))
	// GitHub's ZIPs name their commit in the comment.
	if err := z.SetComment(strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	// Past the 1 MB a JSON body may have.
	upload := append(make([]byte, 2<<20), file.Bytes()...)
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/archives", bytes.NewReader(upload))
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var uploaded struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &uploaded); err != nil || w.Code != 201 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}

	w, body = send("POST", "/skills/git/scan", url, uploaded.ID)
	var scan struct {
		SessionID string `json:"session_id"`
		Skills    []struct{ Name, Path string }
	}
	if err := json.Unmarshal([]byte(body), &scan); err != nil || w.Code != 200 || len(scan.Skills) != 1 {
		t.Fatalf("scan: %d %s", w.Code, body)
	}
	_, body = send("POST", "/skills/git/install",
		`{"session_id":"`+scan.SessionID+`","skill_paths":["`+scan.Skills[0].Path+`"],"agents":["claude"],"scope":"global"}`, "")
	if !strings.Contains(body, `"success":true`) {
		t.Fatalf("install: %s", body)
	}
	w, body = send("GET", "/skills/sources/diff?source=https://github.com/aghub-zip-test/pack&scope=global", "", uploaded.ID)
	if w.Code != 200 || !strings.Contains(body, `"hello"`) {
		t.Errorf("diff: %d %s", w.Code, body)
	}

	// The check judges the named source and ref alone, the others stay as they were.
	for source, rows := range map[string]int{"https://github.com/aghub-zip-test/pack&git_ref=main": 1,
		"https://github.com/aghub-zip-test/pack&git_ref=dev": 0, "https://github.com/aghub-zip-test/pack": 0,
		"https://github.com/other/repo&git_ref=main": 0} {
		w, body = send("GET", "/skills/check-updates?scope=global&source="+source, "", uploaded.ID)
		if w.Code != 200 || strings.Count(body, `"name":"hello"`) != rows {
			t.Errorf("check with a ZIP of %s: %d %s", source, w.Code, body)
		}
	}
	// A blocked install goes on from the ZIP.
	s.sessions.put("", "online", &pinnedSession{repo: &update.Repository{}, created: time.Now(), url: "https://github.com/aghub-zip-test/pack", current: "main"})
	_, body = send("POST", "/skills/git/install",
		`{"session_id":"online","skill_paths":["`+scan.Skills[0].Path+`"],"agents":["codex"],"scope":"global"}`, uploaded.ID)
	if !strings.Contains(body, `"success":true`) {
		t.Errorf("install from the ZIP: %s", body)
	}

	// A file that is no ZIP fails the update inside a 200, and says it is the ZIP.
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "http://127.0.0.1/api/v1/archives", strings.NewReader("<html>blocked</html>")))
	var junk struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &junk); err != nil || w.Code != 201 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	w, body = send("POST", "/skills/apply-update", `{"name":"hello","scope":"global","confirm":true}`, junk.ID)
	if w.Code != 200 || !strings.Contains(body, `"code":"ARCHIVE_UNUSABLE"`) || !strings.Contains(body, "Cannot use this ZIP") {
		t.Errorf("apply from a bad file: %d %s", w.Code, body)
	}

	if w, body = send("POST", "/skills/git/scan", url, "gone"); w.Code != 404 || !strings.Contains(body, "ARCHIVE_NOT_FOUND") {
		t.Errorf("unknown upload: %d %s", w.Code, body)
	}
}
