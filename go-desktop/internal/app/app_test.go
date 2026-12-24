package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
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
			Skills                 []api.Skill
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
		if got := matches(query, text); got != want {
			if wrong++; wrong <= 5 {
				t.Errorf("matches(%q, %q) = %v, Fuse says %v", query, text, got, want)
			}
		}
	}
	if wrong > 0 || len(v.Search) < 3000 {
		t.Errorf("%d of %d searches differ", wrong, len(v.Search))
	}
	for i, c := range v.Cost {
		got := estimate(c.Skills)
		if got.chars != c.Chars || got.tokens != c.Tokens || got.demoted != c.Demoted {
			t.Errorf("cost %d = %d chars %d tokens %d demoted, React %d %d %d",
				i, got.chars, got.tokens, got.demoted, c.Chars, c.Tokens, c.Demoted)
		}
	}
	got := slices.Clone(v.Names)
	slices.SortStableFunc(got, compareNames)
	if !slices.Equal(got, v.Sorted) {
		t.Errorf("order %q, localeCompare %q", got, v.Sorted)
	}
}

// open shows the window over handler and waits for it to settle.
func open(t *testing.T, handler http.Handler) (*Model, *ui.Tester) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	m := New(api.New(server.URL+"/api/v1"), i18n.Load("zh-Hant"), "")
	tt := ui.NewTester(m.View, 1200, 800)
	t.Cleanup(tt.Close)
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
	do(tt.Click("Codex (4)"))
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
		if r.Method == http.MethodPost {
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

func TestEmptyAndFailedList(t *testing.T) {
	for _, o := range []stub.Options{{Empty: true}, {Fail: true}} {
		_, tt := open(t, stub.New(o))
		if !tt.HasText("沒有符合的技能") || !tt.HasText("尚未安裝任何技能。") {
			t.Errorf("%+v: no empty state", o)
		}
	}
}

func TestLoading(t *testing.T) {
	server := httptest.NewServer(stub.New(stub.Options{Delay: time.Hour}))
	defer func() {
		server.CloseClientConnections()
		server.Close()
	}()
	m := New(api.New(server.URL+"/api/v1"), i18n.Load("zh-Hant"), "")
	tt := ui.NewTester(m.View, 1200, 800)
	defer tt.Close()
	if err := m.Settle(tt, m.Ready); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("Loading"); !ok || tt.HasText("anthropics/skills") {
		t.Errorf("no spinner while the list is held back: %q", tt.Texts())
	}
}

func TestConnectionErrorAndRetry(t *testing.T) {
	m := New(api.New("http://127.0.0.1:1/api/v1"), i18n.Load("zh-Hant"), "")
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
	var skills []api.Skill
	for i := range 500 {
		name := fmt.Sprintf("skill-%03d", i)
		skills = append(skills, api.Skill{
			Name: name, Description: strings.Repeat("a description ", 8), Agent: "claude", Source: "global",
			SourcePath: "/Users/demo/.claude/skills/" + name + "/SKILL.md",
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
