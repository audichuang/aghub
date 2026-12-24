package main

// The states of the two skills.sh pages and their install dialog.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// skillsshAnswering stands behind the stub and answers where answer says so: a
// write held for ever (status 0), or what the recordings do not have.
func skillsshAnswering(answer func(*http.Request) (status int, body string, ok bool)) stub.Options {
	recorded := stub.New(stub.Options{Page: "skillssh"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, body, ok := answer(r)
		switch {
		case !ok || r.Method == http.MethodOptions:
			recorded.ServeHTTP(w, r)
		case status == 0:
			// The server sees the client leave only once the body is read.
			io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		default:
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, body)
		}
	}))
	u, err := url.Parse(server.URL)
	if err != nil {
		panic(err)
	}
	return stub.Options{Upstream: u}
}

func skillsshInstall(status int, body string) stub.Options {
	return skillsshAnswering(func(r *http.Request) (int, string, bool) {
		return status, body, strings.HasSuffix(r.URL.Path, "/skills/install")
	})
}

const (
	skillsshSucceeded = `{"success":true,"agents":[{"name":"pptx","agent":"claude","success":true,"error":null},{"name":"pptx","agent":"codex","success":true,"error":null}]}`
	skillsshRefused   = `{"error":"source github/anthropics/skills has no skill named pptx","code":"INVALID_INPUT"}`
)

// skillsshNext answers a first page of a hundred, and status and body in place
// of a second one.
func skillsshNext(status int, body string) stub.Options {
	return skillsshAnswering(func(r *http.Request) (int, string, bool) {
		if !strings.HasSuffix(r.URL.Path, "/skills-market/search") {
			return 0, "", false
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit > 100 {
			return status, body, true
		}
		rows := make([]map[string]any, limit)
		for i := range rows {
			rows[i] = map[string]any{"name": fmt.Sprintf("pdf-helper-%03d", i), "slug": "x", "source": "github/example/skills", "installs": 1000 - i, "author": nil}
		}
		b, _ := json.Marshal(rows)
		return http.StatusOK, string(b), true
	})
}

// skillsshAct clicks the labels one after another, then lets the answers come.
func skillsshAct(labels ...string) func(*app.Model, *ui.Tester) error {
	return func(_ *app.Model, tt *ui.Tester) error {
		for _, label := range labels {
			if err := tt.Click(label); err != nil {
				return fmt.Errorf("%w: %s", err, label)
			}
			for range 20 {
				tt.Advance(50 * time.Millisecond)
				time.Sleep(10 * time.Millisecond)
			}
		}
		return nil
	}
}

func skillsshBottom(_ *app.Model, tt *ui.Tester) error {
	// Long enough for the next page to fail with its retries, which run on the
	// real clock.
	for start := time.Now(); time.Since(start) < 6*time.Second; {
		tt.Wheel(ui.Point{X: 700, Y: 500}, 0, 600, true, 0)
		tt.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func init() {
	const market, search = "/skills-sh", "/skills-sh/search?q=pdf"
	project := func(p *store.Store) error {
		_, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
		return err
	}
	install := []string{"pptx", "Claude Code", "Codex", "安裝"}
	scenes = append(scenes,
		scene{name: "skillssh-market", at: market},
		scene{name: "skillssh-market-lockerror", at: market, stub: stub.Options{Broken: "skills/lock/global"}},
		scene{name: "skillssh-search", at: search},
		scene{name: "skillssh-search-empty", at: search, stub: stub.Options{Empty: true}},
		scene{name: "skillssh-search-loading", at: search, stub: stub.Options{Delay: time.Hour}, loading: true},
		scene{name: "skillssh-search-error", at: search, stub: stub.Options{Broken: "skills-market/search"}},
		scene{name: "skillssh-search-nextloading", at: search, stub: skillsshNext(0, ""), act: skillsshBottom},
		scene{name: "skillssh-search-nexterror", at: search, stub: skillsshNext(http.StatusInternalServerError, `{"error":"skills.sh answered 429 Too Many Requests","code":"INTERNAL"}`), act: skillsshBottom},
		scene{name: "skillssh-dialog", at: market, act: skillsshAct("pptx")},
		scene{name: "skillssh-dialog-selected", at: market, act: skillsshAct("pptx", "Claude Code", "安裝所有技能")},
		scene{name: "skillssh-dialog-project", at: market, prefs: project, act: skillsshAct("pptx", "Claude Code", "安裝到專案")},
		scene{name: "skillssh-dialog-results", at: market, act: skillsshAct(install...)},
		scene{name: "skillssh-dialog-pending", at: market, stub: skillsshInstall(0, ""), act: skillsshAct(install...)},
		scene{name: "skillssh-dialog-success", at: market, stub: skillsshInstall(http.StatusOK, skillsshSucceeded), act: skillsshAct(install...)},
		scene{name: "skillssh-dialog-refused", at: market, stub: skillsshInstall(http.StatusBadRequest, skillsshRefused), act: skillsshAct(install...)},
	)
}
