package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/settings"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// The React app's own code answered testdata/vectors.golden (gen/vectors.mjs).
func TestAgainstReact(t *testing.T) {
	b, err := os.ReadFile("testdata/vectors.golden")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Search [][]any
		Cost   []struct {
			Skills                 []logic.CostInput
			Chars, Tokens, Demoted int
		}
		Names, Sorted []string
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	wrong := 0
	for _, c := range v.Search {
		query, text, want := c[0].(string), c[1].(string), c[2].(bool)
		if got := logic.Matches(query, text); got != want {
			if wrong++; wrong <= 5 {
				t.Errorf("matches(%q, %q) = %v, Fuse says %v", query, text, got, want)
			}
		}
	}
	if wrong > 0 || len(v.Search) < 3000 {
		t.Errorf("%d of %d searches differ", wrong, len(v.Search))
	}
	for i, c := range v.Cost {
		got := logic.EstimateSkillContextCost(c.Skills, 0)
		if got.TotalChars != c.Chars || got.TotalTokens != c.Tokens || got.MinDemotedSkills != c.Demoted {
			t.Errorf("cost %d = %d chars %d tokens %d demoted, React %d %d %d",
				i, got.TotalChars, got.TotalTokens, got.MinDemotedSkills, c.Chars, c.Tokens, c.Demoted)
		}
	}
	got := slices.Clone(v.Names)
	slices.SortStableFunc(got, compareNames)
	if !slices.Equal(got, v.Sorted) {
		t.Errorf("order %q, localeCompare %q", got, v.Sorted)
	}
}

// noLoginItems: on Windows the switch asks the running app, and none runs here.
type noLoginItems struct{ settings.Host }

func (noLoginItems) Autostart() (bool, bool) { return false, false }

// Every model of a test has a preferences file of its own, and the home
// directory is a temporary one for a model that is given none.
func TestMain(m *testing.M) {
	settings.Default = noLoginItems{settings.Default}
	home, err := os.MkdirTemp("", "aghub-app-test-")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE"} {
		os.Setenv(name, home)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func tempStore(t *testing.T) *store.Store {
	return store.Open(filepath.Join(t.TempDir(), "store.json"))
}

// newModel is a window's state on the skills page, over base.
func newModel(t *testing.T, base string) *Model {
	m := New(api.New(base), i18n.Load("zh-Hant"), "", tempStore(t))
	m.Navigate("/skills")
	return m
}

// open shows the window over handler and waits for it to settle.
func open(t *testing.T, handler http.Handler) (*Model, *ui.Tester) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	m := newModel(t, server.URL+"/api/v1")
	tt := ui.NewTester(m.View, 1200, 800)
	t.Cleanup(tt.Close)
	// MyGo's warnings, which these three places once gave by the thousand.
	t.Cleanup(func() {
		for _, at := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(tt.OwnedWrites(), tt.Untracked())))) {
			for _, file := range []string{"/internal/page/env.go:", "/internal/app/derive.go:", "/internal/page/skills/detail.go:"} {
				if strings.Contains(at, file) {
					t.Errorf("MyGo reports %s", at)
				}
			}
		}
	})
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	return m, tt
}

func TestSkillsPage(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	for _, want := range []string{"anthropics/skills", "未記錄來源", "release-checklist", "1 個技能可更新", "工具 (3)", "位置 (2)"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
	if m.Selected() != "pdf" {
		t.Errorf("opens on %q, the React app on the first skill of the response", m.Selected())
	}
	if err := tt.Click("aghub-cli"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if m.Selected() != "aghub-cli" || !tt.HasText("/Users/demo/.codex/skills/aghub-cli") {
		t.Errorf("click selected %q", m.Selected())
	}
	if err := tt.Focus("aghub-cli"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(time.Second)
	if m.Selected() != "dataviz" {
		t.Errorf("Down selected %q, want dataviz", m.Selected())
	}
}

func TestFilterCollapseAndAccordion(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	do(tt.Click(m.t.T("filterByAgent")))
	do(tt.Click("Codex (6)"))
	if tt.HasText("dataviz") || !tt.HasText("release-checklist") {
		t.Error("the list is not Codex's")
	}
	if !tt.HasText("tokens") && !tt.HasText("token") {
		t.Errorf("no cost line: %q", tt.Texts())
	}
	do(tt.Click(m.t.T("skillContent")))
	if !tt.HasText("name: pdf") {
		t.Error("SKILL.md does not show")
	}
	do(tt.Click(m.t.T("collapseSourceGroup")))
	if tt.HasExactText("skill-creator") {
		t.Error("the first source did not collapse")
	}
}

// The one action that reaches the API sends what src/lib/api.ts sends.
func TestOpenFolder(t *testing.T) {
	sent := make(chan string, 1)
	base := stub.New(stub.Options{})
	m, tt := open(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The layout preview is a POST too.
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/skills/open") {
			body, _ := io.ReadAll(r.Body)
			sent <- r.URL.Path + " " + string(body)
			return
		}
		base.ServeHTTP(w, r)
	}))
	if err := tt.Click(m.t.T("openFolder")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-sent:
		want := `/api/v1/skills/open {"skill_path":"/Users/demo/.claude/skills/pdf/SKILL.md"}`
		if got != want {
			t.Errorf("sent %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Error("nothing was sent")
	}
}

// Zhuyin and pinyin keys show as preedit text: the list must not filter by
// them, only by what the input method commits.
func TestSearchThroughInputMethod(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	if err := tt.Focus("搜尋技能..."); err != nil {
		t.Fatal(err)
	}
	tt.Compose("ㄨㄣˊ", 3)
	tt.Advance(time.Second)
	if active, off := tt.TextInputActive(); !active || off {
		t.Errorf("input method not active on the search field: %v %v", active, off)
	}
	if m.Query() != "" || !tt.HasText("release-checklist") {
		t.Errorf("preedit reached the search: %q", m.Query())
	}
	tt.Compose("", 0)
	tt.Type("文件")
	tt.Advance(time.Second)
	if m.Query() != "文件" || !tt.HasText("docx") || tt.HasText("release-checklist") {
		t.Errorf("after commit the query is %q", m.Query())
	}
	if !tt.HasText("此技能不在目前的搜尋結果中。") {
		t.Error("no banner for the open skill the search hides")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if m.Query() != "" {
		t.Errorf("Escape left %q", m.Query())
	}
}

const noneInstalled, noMatch = "尚未安裝任何技能。", "沒有符合的技能"

func TestEmptyList(t *testing.T) {
	_, tt := open(t, stub.New(stub.Options{Empty: true}))
	for _, want := range []string{noMatch, noneInstalled, "探索技能"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
}

// click presses label and waits for what it fetches.
func click(t *testing.T, m *Model, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
}

// A read the page cannot do without shows why, not an empty list.
func TestFailedListAndRetry(t *testing.T) {
	for _, route := range []string{"agents", "agents/availability", "agents/disabled", "agents/all/skills", "skills/lock/global"} {
		t.Run(route, func(t *testing.T) {
			server := stub.New(stub.Options{Broken: route})
			m, tt := open(t, server)
			for _, want := range []string{"發生錯誤", "500 Internal Server Error", "重試"} {
				if !tt.HasText(want) {
					t.Errorf("missing %q: %q", want, tt.Texts())
				}
			}
			for _, unwanted := range []string{noneInstalled, noMatch, "個技能可更新", "未記錄來源"} {
				if tt.HasText(unwanted) {
					t.Errorf("shows %q beside the error", unwanted)
				}
			}
			server.Set(stub.Options{})
			click(t, m, tt, "重試")
			if !tt.HasText("anthropics/skills") || tt.HasText("發生錯誤") {
				t.Errorf("retry did not load the list: %q", tt.Texts())
			}
		})
	}
}

// What is already on screen stays when reading it again fails, and says so.
func TestFailedRefreshAndUpdateCheck(t *testing.T) {
	for route, title := range map[string]string{"agents/all/skills": "發生錯誤", "skills/check-updates": "無法檢查技能更新。"} {
		t.Run(route, func(t *testing.T) {
			// HasText reads the whole string even when the screen cuts it off.
			shown := func(tt *ui.Tester) {
				t.Helper()
				var detail string
				for _, s := range tt.Texts() {
					if strings.Contains(s, "500 Internal Server Error") {
						detail = s
					}
				}
				r, ok := tt.Find(detail)
				title, _ := tt.Find(title)
				// The button stays inside the notice, which ends 260px past the title.
				retry, _ := tt.Find("重試")
				if !ok || r.H < 2*title.H || retry.X+retry.W > title.X+260 {
					t.Errorf("the reason %q does not wrap inside the notice: %+v, retry %+v, title %+v", detail, r, retry, title)
				}
			}
			server := stub.New(stub.Options{})
			m, tt := open(t, server)
			server.Set(stub.Options{Broken: route})
			click(t, m, tt, "重新整理技能")
			// The toast of the failed check has the notice's title.
			tt.Advance(time.Minute)
			if !tt.HasText(title) || !tt.HasText("500") || !tt.HasText("anthropics/skills") {
				t.Errorf("after a failed refresh: %q", tt.Texts())
			}
			shown(tt)
			server.Set(stub.Options{})
			click(t, m, tt, "重試")
			if tt.HasText(title) {
				t.Error("the notice outlived a good refresh")
			}
		})
	}
}

func TestFailedDetail(t *testing.T) {
	for _, route := range []string{"skills/content", "skills/tree"} {
		t.Run(route, func(t *testing.T) {
			server := stub.New(stub.Options{Broken: route})
			m, tt := open(t, server)
			if !tt.HasText("500 Internal Server Error") {
				t.Fatalf("a failed read shows nothing: %q", tt.Texts())
			}
			server.Set(stub.Options{})
			// It stands below the card, where the content would.
			tt.Scroll(ui.Point{X: 800, Y: 400}, 0, 2000)
			tt.Frame()
			click(t, m, tt, "重試")
			if tt.HasText("500 Internal Server Error") {
				t.Error("retry did not read it")
			}
		})
	}
}

// skills/open answers 200 when it fails, with the reason as the body.
func TestOpenFolderFailure(t *testing.T) {
	server := stub.New(stub.Options{OpenError: "Failed to open folder: no launcher"})
	m, tt := open(t, server)
	if err := tt.Click(m.t.T("openFolder")); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(tt, func() bool { return tt.HasText("no launcher") }); err != nil {
		t.Fatalf("the failure does not show: %q", tt.Texts())
	}
	server.Set(stub.Options{})
	click(t, m, tt, "重試")
	if tt.HasText("no launcher") {
		t.Error("the failure outlived a good retry")
	}
}

func TestOpenURLFailure(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	tt.FailOpenURL(errors.New("no browser"))
	click(t, m, tt, m.t.T("openInBrowser"))
	if !tt.HasText("no browser") {
		t.Errorf("the failure does not show: %q", tt.Texts())
	}
	click(t, m, tt, "關閉")
	if tt.HasText("no browser") {
		t.Error("close left it")
	}
}

// Neither pane may claim anything about what is installed before the list is in.
func TestLoading(t *testing.T) {
	for _, held := range []string{"/api/v1/agents/all/skills", "/api/v1/skills/lock/global"} {
		base := stub.New(stub.Options{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == held {
				<-r.Context().Done()
				return
			}
			base.ServeHTTP(w, r)
		}))
		m := newModel(t, server.URL+"/api/v1")
		tt := ui.NewTester(m.View, 1200, 800)
		if err := m.Settle(tt, m.Ready); err != nil {
			t.Fatal(err)
		}
		if _, ok := tt.Find("Loading"); !ok || tt.HasText("anthropics/skills") || tt.HasText(noneInstalled) || tt.HasText(noMatch) {
			t.Errorf("%s held back: %q", held, tt.Texts())
		}
		tt.Close()
		server.CloseClientConnections()
		server.Close()
	}
}

func TestConnectionErrorAndRetry(t *testing.T) {
	m := newModel(t, "http://127.0.0.1:1/api/v1")
	tt := ui.NewTester(m.View, 1200, 800)
	defer tt.Close()
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("無法連線到 本機") {
		t.Fatal("no connection error screen")
	}
	server := httptest.NewServer(stub.New(stub.Options{}))
	defer server.Close()
	m.api.Base = server.URL + "/api/v1"
	if err := tt.Click("重試"); err != nil {
		t.Fatal(err)
	}
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("anthropics/skills") {
		t.Error("retry did not load the list")
	}
}

// Only the rows in view are made, however many skills there are.
func TestFiveHundredSkills(t *testing.T) {
	var skills []api.SkillResponse
	agent, scope, description := "claude", api.ConfigSourceGlobal, strings.Repeat("a description ", 8)
	for i := range 500 {
		name := fmt.Sprintf("skill-%03d", i)
		path := "/Users/demo/.claude/skills/" + name + "/SKILL.md"
		skills = append(skills, api.SkillResponse{
			Name: name, Description: &description, Agent: &agent, Source: &scope, SourcePath: &path,
		})
	}
	body, _ := json.Marshal(skills)
	base := stub.New(stub.Options{})
	m, tt := open(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/agents/all/skills" {
			w.Write(body)
			return
		}
		base.ServeHTTP(w, r)
	}))
	made := 0
	for _, s := range skills {
		if tt.HasExactText(s.Name) {
			made++
		}
	}
	t.Logf("%d of 500 names on screen", made)
	if made == 0 || made > 40 {
		t.Errorf("%d of 500 rows are made", made)
	}
	m.selected.Set("skill-000")
	if err := tt.Focus("skill-001"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		tt.Key(0, ui.KeyDown)
	}
	area, ok := tt.Find("skill-005")
	if !ok {
		t.Fatal("skill-005 is not in view")
	}
	at := ui.Point{X: area.X + area.W/2, Y: area.Y}
	start := time.Now()
	for range 200 {
		tt.Scroll(at, 0, 120)
		tt.Frame()
	}
	t.Logf("200 scrolled frames in %v", time.Since(start))
	if !tt.HasExactText("skill-499") || tt.HasExactText("skill-010") {
		t.Error("the list did not scroll to its end")
	}
}
