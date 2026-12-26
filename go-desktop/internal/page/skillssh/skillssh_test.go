package skillssh_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/api/query"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/page/skillssh"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

const (
	searchField = "在 skills.sh 搜尋技能..."
	longSkill   = "pdf-to-markdown-with-tables-figures-footnotes-and-a-very-long-descriptive-name"
)

// spy records what the page sends, and answers or holds back a request as told.
type spy struct {
	mu   sync.Mutex
	sent []string // "METHOD path?query body"
	// answer, when it says so, stands in for the stub.
	answer func(r *http.Request) (status int, body string, ok bool)
	hold   chan struct{} // POSTs wait for it
}

func (s *spy) RoundTrip(r *http.Request) (*http.Response, error) {
	line := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/")
	if r.URL.RawQuery != "" {
		line += "?" + r.URL.RawQuery
	}
	if r.Body != nil {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		line += " " + string(b)
	}
	s.mu.Lock()
	s.sent = append(s.sent, line)
	answer, hold := s.answer, s.hold
	s.mu.Unlock()
	if r.Method == http.MethodPost && hold != nil {
		<-hold
	}
	if answer != nil {
		if status, body, ok := answer(r); ok {
			return &http.Response{
				StatusCode: status, Request: r, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(body)),
			}, nil
		}
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (s *spy) set(fn func(s *spy)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

func (s *spy) lines(prefix string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.sent), func(l string) bool { return !strings.HasPrefix(l, prefix) })
}

func withProject(s *store.Store) error {
	_, err := s.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
	return err
}

func open(t *testing.T, at string, o stub.Options, prepare func(*store.Store) error) (pagetest.Page, *spy) {
	t.Helper()
	p := pagetest.Open(t, at, skillssh.View, o, prepare)
	s := &spy{}
	p.Env.API.HTTP = &http.Client{Transport: s}
	return p, s
}

func click(t *testing.T, p pagetest.Page, label string) {
	t.Helper()
	if err := p.Click(label); err != nil {
		t.Fatalf("%v: %q", err, p.Texts())
	}
	p.Advance(400 * time.Millisecond)
}

func shows(t *testing.T, p pagetest.Page, want ...string) {
	t.Helper()
	for _, w := range want {
		if !p.HasText(w) {
			t.Errorf("missing %q: %q", w, p.Texts())
		}
	}
}

func hides(t *testing.T, p pagetest.Page, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if p.HasText(w) {
			t.Errorf("unwanted %q: %q", w, p.Texts())
		}
	}
}

// until waits for a request's answer to reach the screen. By the clock: a
// failed read is tried again a second later, which a count of turns may not last
// on a busy machine (TestEmptyAndFailedSearch, 3 of 300 with 60 at once).
func until(t *testing.T, p pagetest.Page, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		p.Advance(50 * time.Millisecond)
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never happened: %q", p.Texts())
}

func has(p pagetest.Page, text string) func() bool { return func() bool { return p.HasText(text) } }

func count(p pagetest.Page, text string) int {
	n := 0
	for _, x := range p.Texts() {
		if x == text {
			n++
		}
	}
	return n
}

func search(t *testing.T, p pagetest.Page, q string) {
	t.Helper()
	click(t, p, searchField)
	p.Type(q)
	p.KeyPress(0, ui.KeyEnter)
}

func TestMarket(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	shows(t, p, "skills.sh", "精選", "精選技能，不必先搜尋即可安裝。", "github/anthropics/skills")
	// pdf, docx and skill-creator are in the built-in global lock, which names
	// the source without "github/".
	until(t, p, func() bool { return count(p, "已安裝") == 3 })

	// One character is too short for skills.sh.
	search(t, p, "p")
	click(t, p, "搜尋")
	if got := p.Env.Router.Location(); got != "/skills-sh" {
		t.Fatalf("searched with one character: %s", got)
	}
	click(t, p, searchField)
	p.KeyPress(ui.Cmd, ui.KeyA)
	p.Type("pdf 表")
	click(t, p, "搜尋")
	p.Settle(t)
	if got, want := p.Env.Router.Location(), "/skills-sh/search?q=pdf%20%E8%A1%A8"; got != want {
		t.Fatalf("at %s, want %s", got, want)
	}
	until(t, p, has(p, longSkill))
	got := s.lines("GET skills-market/search")
	if want := []string{"GET skills-market/search?limit=100&q=pdf+%E8%A1%A8"}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

// A skill only a project's lock file names is installed too.
func TestProjectLockMarksInstalled(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, withProject)
	until(t, p, func() bool { return count(p, "已安裝") == 3 })
	s.set(func(s *spy) {
		s.answer = func(r *http.Request) (int, string, bool) {
			return 200, `{"version":1,"skills":[{"name":"pptx","source":"anthropics/skills","sourceType":"github","computedHash":"ab"}]}`,
				r.URL.Path == "/api/v1/skills/lock/project"
		}
	})
	p.Env.Queries.Invalidate(query.Key{"skills", "lock", "project"}, true)
	until(t, p, func() bool { return count(p, "已安裝") == 4 })
	want := []string{"GET skills/lock/project?project_path=%2FUsers%2Fdemo%2Fdemo-app"}
	if got := s.lines("GET skills/lock/project"); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

func TestResults(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	search(t, p, "pdf")
	until(t, p, has(p, "123萬"))
	shows(t, p, "10萬", "1.2萬", "1萬", "9999", longSkill, "PDF 表單自動填寫與簽核流程助手", "已安裝")
	// The React table draws no header row.
	hides(t, p, "名稱", "安裝量", "來源")

	// The next search replaces the entry, and asks again.
	click(t, p, searchField)
	p.KeyPress(ui.Cmd, ui.KeyA)
	p.Type("docx")
	p.KeyPress(0, ui.KeyEnter)
	until(t, p, func() bool { return len(s.lines("GET skills-market/search?limit=100&q=docx")) == 1 })
}

func TestEmptyAndFailedSearch(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	s.set(func(s *spy) {
		s.answer = func(r *http.Request) (int, string, bool) {
			return 500, `{"error":"skills.sh is unreachable","code":"INTERNAL"}`, strings.HasSuffix(r.URL.Path, "/search")
		}
	})
	search(t, p, "pdf")
	// The query retries once, a second later.
	until(t, p, has(p, "skills.sh is unreachable"))
	hides(t, p, "無結果")
	s.set(func(s *spy) {
		s.answer = func(r *http.Request) (int, string, bool) {
			return 200, "[]", strings.HasSuffix(r.URL.Path, "/search")
		}
	})
	click(t, p, "重試")
	until(t, p, has(p, "無結果"))
	hides(t, p, "skills.sh is unreachable")
}

func TestSearching(t *testing.T) {
	p, _ := open(t, "/skills-sh/search?q=pdf", stub.Options{Delay: time.Hour}, nil)
	hides(t, p, "無結果", "名稱")
	if _, ok := p.AccessNamed("Loading"); !ok {
		t.Error("no spinner while searching")
	}
}

// hundreds answers a search with as many rows as it asked for, up to total.
func hundreds(total int) func(r *http.Request) (int, string, bool) {
	return func(r *http.Request) (int, string, bool) {
		if !strings.HasSuffix(r.URL.Path, "/search") {
			return 0, "", false
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		rows := make([]map[string]any, min(limit, total))
		for i := range rows {
			rows[i] = map[string]any{"name": fmt.Sprintf("row-%03d", i), "slug": "x", "source": "github/a/b", "installs": 1, "author": nil}
		}
		b, _ := json.Marshal(rows)
		return 200, string(b), true
	}
}

func scrollTo(t *testing.T, p pagetest.Page, row string) {
	t.Helper()
	until(t, p, func() bool {
		p.Wheel(ui.Point{X: 600, Y: 500}, 0, 400, true, 0)
		return p.HasText(row)
	})
}

func TestScrollingReadsMore(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	s.set(func(s *spy) { s.answer = hundreds(130) })
	search(t, p, "row")
	until(t, p, has(p, "row-000"))
	scrollTo(t, p, "row-129")
	got := s.lines("GET skills-market/search")
	want := []string{"GET skills-market/search?limit=100&q=row", "GET skills-market/search?limit=200&q=row"}
	if !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

func TestNextPageFailure(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	all := hundreds(130)
	s.set(func(s *spy) {
		s.answer = func(r *http.Request) (int, string, bool) {
			if r.URL.Query().Get("limit") == "200" {
				return 500, `{"error":"rate limited","code":"INTERNAL"}`, true
			}
			return all(r)
		}
	})
	search(t, p, "row")
	until(t, p, has(p, "row-000"))
	scrollTo(t, p, "row-099")
	until(t, p, func() bool {
		p.Wheel(ui.Point{X: 600, Y: 300}, 0, 400, true, 0)
		return p.HasText("rate limited")
	})
	s.set(func(s *spy) { s.answer = all })
	// The row is made before it is scrolled into view.
	until(t, p, func() bool {
		p.Wheel(ui.Point{X: 600, Y: 300}, 0, 400, true, 0)
		return p.Click("重試") == nil
	})
	until(t, p, func() bool { return !p.HasText("rate limited") })
	scrollTo(t, p, "row-129")
}

func installs(s *spy) []string { return s.lines("POST skills/install ") }

// show opens the dialog of a featured skill.
func show(t *testing.T, p pagetest.Page, name string) {
	t.Helper()
	click(t, p, name)
	until(t, p, has(p, "選擇要安裝此技能的代理："))
}

func TestInstall(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	show(t, p, "pptx")
	shows(t, p, "安裝技能", "安裝所有技能", "安裝到專案", "請先新增專案，才能安裝到專案範圍。", "Claude Code", "Codex")
	hides(t, p, "Cursor")
	click(t, p, "安裝")
	if got := installs(s); len(got) != 0 {
		t.Fatalf("installed with no agent: %q", got)
	}
	click(t, p, "Codex")
	click(t, p, "Claude Code")
	locks := len(s.lines("GET skills/lock/global"))
	click(t, p, "安裝")
	until(t, p, has(p, "安裝成功"))
	want := []string{`POST skills/install {"source":"github/anthropics/skills","agents":["codex","claude"],"skills":["pptx"],"scope":"global","project_path":null,"install_all":false}`}
	if got := installs(s); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	// Partial: one agent succeeded, the other says why not.
	shows(t, p, "安裝成功", "could not resolve host", "完成")
	until(t, p, func() bool { return len(s.lines("GET skills/lock/global")) > locks })
	click(t, p, "完成")
	until(t, p, func() bool { return !p.HasText("安裝技能") })
}

// installBeside presses the install button of the table row naming skill.
func installBeside(t *testing.T, p pagetest.Page, skill string) {
	t.Helper()
	name, ok := p.Find(skill)
	if !ok {
		t.Fatalf("no row %q: %q", skill, p.Texts())
	}
	for _, x := range p.AccessAll() {
		if x.Role == ui.RoleButton && x.Name == "安裝" && math.Abs(float64(x.Bounds.Center().Y-name.Center().Y)) < 10 {
			p.ClickAt(x.Bounds.Center())
			p.Advance(400 * time.Millisecond)
			return
		}
	}
	t.Fatalf("no install button beside %q", skill)
}

func TestInstallFromResults(t *testing.T) {
	const skill = "PDF 表單自動填寫與簽核流程助手"
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	search(t, p, "pdf")
	until(t, p, has(p, skill))
	installBeside(t, p, skill)
	until(t, p, has(p, "選擇要安裝此技能的代理："))
	click(t, p, "Claude Code")
	click(t, p, "安裝")
	until(t, p, func() bool { return len(installs(s)) == 1 })
	want := `POST skills/install {"source":"github/文件團隊/辦公室技能集","agents":["claude"],"skills":["PDF 表單自動填寫與簽核流程助手"],"scope":"global","project_path":null,"install_all":false}`
	if got := installs(s)[0]; got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
}

func TestCancelInstall(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	show(t, p, "pptx")
	click(t, p, "Claude Code")
	click(t, p, "取消")
	until(t, p, func() bool { return !p.HasText("安裝技能") })
	if got := installs(s); len(got) != 0 {
		t.Errorf("cancelled, yet sent %q", got)
	}
}

func TestDismissInstall(t *testing.T) {
	for name, dismiss := range map[string]func(p pagetest.Page){
		"close button": func(p pagetest.Page) { click(t, p, p.Env.T.T("menu.close")) },
		"Escape":       func(p pagetest.Page) { p.KeyPress(0, ui.KeyEscape) },
		"backdrop":     func(p pagetest.Page) { p.ClickAt(ui.Point{X: 20, Y: 780}) },
	} {
		p, s := open(t, "/skills-sh", stub.Options{}, nil)
		show(t, p, "pptx")
		dismiss(p)
		t.Log(name)
		until(t, p, func() bool { return !p.HasText("安裝技能") })
		if got := installs(s); len(got) != 0 {
			t.Errorf("%s sent %q", name, got)
		}
	}
}

func TestInstallAllIntoProject(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, withProject)
	show(t, p, "pptx")
	click(t, p, "Claude Code")
	click(t, p, "安裝所有技能")
	click(t, p, "安裝到專案")
	shows(t, p, "安裝到指定專案，而不是全域範圍。")
	// A project has to be chosen.
	click(t, p, "安裝")
	if got := installs(s); len(got) != 0 {
		t.Fatalf("installed with no project: %q", got)
	}
	click(t, p, "選擇專案")
	click(t, p, "demo-app")
	click(t, p, "安裝")
	until(t, p, func() bool { return len(installs(s)) == 1 })
	want := `POST skills/install {"source":"github/anthropics/skills","agents":["claude"],"skills":[],"scope":"project","project_path":"/Users/demo/demo-app","install_all":true}`
	if got := installs(s)[0]; got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
}

func TestInstallRequestFails(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	s.set(func(s *spy) {
		s.answer = func(r *http.Request) (int, string, bool) {
			return 422, `{"error":"source has no SKILL.md","code":"INVALID"}`, r.Method == http.MethodPost
		}
	})
	show(t, p, "pptx")
	click(t, p, "Claude Code")
	read := len(s.lines("GET skills/lock/global"))
	click(t, p, "安裝")
	until(t, p, has(p, "source has no SKILL.md"))
	hides(t, p, "安裝成功")
	// It may still have written something; React reads again only on success.
	until(t, p, func() bool { return len(s.lines("GET skills/lock/global")) > read })
}

// An agent picked before the project scope hid it is not installed to, which
// React does.
func TestHiddenPickIsNotInstalledTo(t *testing.T) {
	recorded := stub.New(stub.Options{})
	globalOnly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agents" {
			recorded.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		recorded.ServeHTTP(rec, r)
		var agents []api.AgentInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &agents); err != nil {
			t.Error(err)
		}
		for i := range agents {
			if agents[i].ID == "codex" {
				agents[i].Capabilities.Skills.MutableProject = false
			}
		}
		maps.Copy(w.Header(), rec.Header())
		w.Header().Del("Content-Length")
		json.NewEncoder(w).Encode(agents)
	}))
	t.Cleanup(globalOnly.Close)
	upstream, err := url.Parse(globalOnly.URL)
	if err != nil {
		t.Fatal(err)
	}
	p, s := open(t, "/skills-sh", stub.Options{Upstream: upstream}, withProject)
	show(t, p, "pptx")
	click(t, p, "Claude Code")
	click(t, p, "Codex")
	click(t, p, "安裝到專案")
	click(t, p, "選擇專案")
	click(t, p, "demo-app")
	click(t, p, "安裝")
	until(t, p, func() bool { return len(installs(s)) == 1 })
	if got := installs(s)[0]; !strings.Contains(got, `"agents":["claude"]`) {
		t.Errorf("sent %s", got)
	}
}

func TestClosedWhilePending(t *testing.T) {
	p, s := open(t, "/skills-sh", stub.Options{}, nil)
	hold := make(chan struct{})
	s.set(func(s *spy) { s.hold = hold })
	show(t, p, "pptx")
	click(t, p, "Codex")
	click(t, p, "安裝")
	until(t, p, has(p, "安裝中..."))
	click(t, p, "完成")
	show(t, p, "xlsx")
	close(hold)
	// Nobody sees the results, so the failure is told; the next dialog is new.
	until(t, p, has(p, "Codex: failed to clone"))
	hides(t, p, "安裝成功")
	shows(t, p, "選擇要安裝此技能的代理：")
}

func TestLockFailure(t *testing.T) {
	p, _ := open(t, "/skills-sh", stub.Options{Broken: "skills/lock/global"}, nil)
	until(t, p, has(p, "status code 500"))
	hides(t, p, "已安裝")
	p.Stub.Set(stub.Options{})
	click(t, p, "重試")
	until(t, p, func() bool { return count(p, "已安裝") == 3 })
	hides(t, p, "status code 500")
}

func TestInstalledKeys(t *testing.T) {
	if logic.InstalledKey("github/a/b", "c") != logic.InstalledKey("a/b", "c") {
		t.Error("a featured source no longer matches its lock entry")
	}
}

// A refused skill is asked about; only a yes sends it again, with the field.
func TestInstallWithWarningSigns(t *testing.T) {
	refused := `{"success":false,"agents":[{"name":"pptx","agent":"claude","success":false,"error":"run --accept-findings","code":"SKILL_AUDIT_BLOCKED","skill":"pptx","judged":{"pptx":"h1"},"findings":[{"rule":"download-exec","severity":"block","file":"install.sh","line":2,"excerpt":"x"}]}]}`
	for _, accept := range []bool{false, true} {
		p, s := open(t, "/skills-sh", stub.Options{}, nil)
		s.set(func(s *spy) {
			s.answer = func(r *http.Request) (int, string, bool) {
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "skills/install") {
					return 0, "", false
				}
				if b, _ := io.ReadAll(r.Body); strings.Contains(string(b), `"accept_findings":true`) {
					return 200, `{"success":true,"agents":[{"name":"pptx","agent":"claude","success":true,"error":null}]}`, true
				}
				return 200, refused, true
			}
		})
		show(t, p, "pptx")
		click(t, p, "Claude Code")
		click(t, p, "安裝")
		until(t, p, has(p, "仍要安裝"))
		shows(t, p, "install.sh:2", "沒有安裝：發現可疑跡象")
		hides(t, p, "run --accept-findings")
		if accept {
			click(t, p, "仍要安裝")
			until(t, p, has(p, "安裝成功"))
		} else {
			click(t, p, "不要安裝")
		}
		sent := installs(s)
		if !accept {
			if len(sent) != 1 {
				t.Errorf("sent %q", sent)
			}
			continue
		}
		if len(sent) != 2 || !strings.Contains(sent[1], `"skills":["pptx"]`) || !strings.Contains(sent[1], `"judged":{"pptx":"h1"}`) || !strings.Contains(sent[1], `"accept_findings":true`) {
			t.Errorf("sent %q", sent)
		}
	}
}
