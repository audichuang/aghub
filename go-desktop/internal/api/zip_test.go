package api

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlockedRequestsRunAgainFromTheChosenZIP(t *testing.T) {
	const source = "https://github.com/o/r"
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		archive := r.Header.Get(archiveHeader)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+archive+" "+r.URL.Query().Get("source"))
		w.Header().Set("Content-Type", "application/json")
		blocked := func() {
			w.Header().Set(blockedHeader, base64.StdEncoding.EncodeToString([]byte(`[{"source":"`+source+`","routes":[{"route":"git-https","reason":"no"}]}]`)))
		}
		switch {
		case r.URL.Path == "/archives":
			if string(body) != "zip bytes" {
				t.Errorf("uploaded %q", body)
			}
			w.WriteHeader(201)
			io.WriteString(w, `{"id":"z1"}`)
		case r.URL.Path == "/skills/check-updates" && archive == "":
			blocked()
			io.WriteString(w, `{"results":[{"name":"a","scope":"global","status":"uncheckable"},{"name":"b","scope":"global","status":"upToDate"}]}`)
		case r.URL.Path == "/skills/check-updates":
			io.WriteString(w, `{"results":[{"name":"a","scope":"global","status":"updateAvailable"}]}`)
		case archive == "":
			blocked()
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"Failed to access repository","code":"CLONE_FAILED"}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "r.zip")
	if err := os.WriteFile(file, []byte("zip bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// A check asks, then puts the ZIP's rows over the unjudged ones.
	c := New(server.URL)
	asked := 0
	c.AskZIP = func(_ context.Context, b Blocked) string {
		asked++
		if b.Source != source || b.Routes[0].Reason != "no" {
			t.Errorf("%+v", b)
		}
		return file
	}
	rows, err := c.CheckSkillUpdates(ctx, "global", "", false, "")
	if err != nil || len(rows) != 2 || rows[0].Status != "updateAvailable" || rows[1].Status != "upToDate" {
		t.Errorf("check: %+v %v", rows, err)
	}
	// The next step takes the same ZIP unasked, and says so.
	var used ZIPNote
	if _, err := c.GitScan(used.Context(ctx), GitScanRequest{URL: source}, ""); err != nil {
		t.Errorf("scan: %v", err)
	}
	if asked != 1 || !used.Used() {
		t.Errorf("asked %d, noted %v", asked, used.Used())
	}
	want := "GET /skills/check-updates  |POST /archives  |GET /skills/check-updates z1 " + source + "|POST /skills/git/scan  |POST /skills/git/scan z1 "
	if got := strings.Join(seen, "|"); got != want {
		t.Errorf("requests\n got %q\nwant %q", got, want)
	}

	// A "no" leaves the failure, with what a page needs to offer it again.
	c = New(server.URL)
	c.AskZIP = func(context.Context, Blocked) string { return "" }
	_, err = c.GitScan(ctx, GitScanRequest{URL: source}, "")
	var failed *HTTPError
	if !errors.As(err, &failed) || len(failed.Blocked) != 1 {
		t.Errorf("declined: %v", err)
	}
}

// A ZIP that will not do is forgotten, so the next step asks for another. Both
// failures arrive as a 200.
func TestAnUnusableZIPIsAskedForAgain(t *testing.T) {
	const source = "https://github.com/o/r"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		archive := r.Header.Get(archiveHeader)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/archives" && archive == "" {
			w.Header().Set(blockedHeader, base64.StdEncoding.EncodeToString([]byte(`[{"source":"`+source+`","routes":[]}]`)))
		}
		switch r.URL.Path {
		case "/archives":
			w.WriteHeader(201)
			io.WriteString(w, `{"id":"z1"}`)
		case "/skills/check-updates":
			io.WriteString(w, `{"results":[{"name":"a","scope":"global","status":"uncheckable","reason":"network"}]}`)
		default:
			io.WriteString(w, `{"success":false,"name":"a","scope":"global","paths":[],"code":"ARCHIVE_UNUSABLE"}`)
		}
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "r.zip")
	if err := os.WriteFile(file, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c, asked := New(server.URL), 0
	c.AskZIP = func(context.Context, Blocked) string { asked++; return file }
	for range 2 {
		if _, err := c.ApplySkillUpdate(ctx, ApplySkillUpdateRequest{Name: "a", Scope: "global"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		rows, err := c.CheckSkillUpdates(ctx, "global", "", false, "")
		if err != nil || len(rows) != 1 || rows[0].Reason != "zip" {
			t.Fatalf("check: %+v %v", rows, err)
		}
	}
	if asked != 4 {
		t.Errorf("asked %d times, want 4", asked)
	}
}
