package deeplink

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// writes forwards to the recordings, keeping what was written and failing the
// writes whose path holds a key of fails.
type writes struct {
	inner http.Handler
	mu    sync.Mutex
	sent  []string
	fails map[string]string
	// refused answers an install that does not accept the warning signs.
	refused string
}

func (b *writes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		b.inner.ServeHTTP(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	line := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/") + " " + string(body)
	b.mu.Lock()
	b.sent = append(b.sent, line)
	failure := ""
	for match, reason := range b.fails {
		if strings.Contains(line, match) {
			failure = reason
		}
	}
	refused := b.refused
	b.mu.Unlock()
	if refused != "" && !strings.Contains(line, `"accept_findings":true`) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, refused)
		return
	}
	if failure != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"error": failure, "code": "IO_ERROR"})
		return
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	b.inner.ServeHTTP(w, r)
}

func (b *writes) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.sent)
}

type harness struct {
	pagetest.Page
	b *writes
}

func open(t *testing.T, links ...string) *harness {
	t.Helper()
	Clear()
	for _, link := range links {
		intent, key := logic.ParseDeepLink(link)
		if intent == nil {
			t.Fatal(key)
		}
		Deliver(*intent)
	}
	h := &harness{b: &writes{inner: stub.New(stub.Options{})}}
	server := httptest.NewServer(h.b)
	t.Cleanup(server.Close)
	view := func(e *page.Env, _ *ui.Route) {
		e.API = api.New(server.URL + "/api/v1")
		Mount(e)
	}
	h.Page = pagetest.Open(t, "/", view, stub.Options{}, func(s *store.Store) error { return nil })
	return h
}

func (h *harness) click(t *testing.T, label string) {
	t.Helper()
	err := h.Click(label)
	if err != nil {
		// Below the fold of a long review.
		h.Scroll(ui.Point{X: 600, Y: 400}, 0, 4000)
		h.Advance(time.Second)
		err = h.Click(label)
	}
	if err != nil {
		t.Fatalf("%v; shown: %q", err, h.Texts())
	}
	h.Settle(t)
}

func (h *harness) see(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if !h.HasText(w) {
			t.Errorf("%q is not shown: %q", w, h.Texts())
		}
	}
}

const (
	skillLink = "aghub://import?type=skill&source=anthropics/skills&name=pdf&title=PDF%20Processing&author=Anthropic"
	// {"name":"github","transport":{"type":"stdio","command":"npx","args":["-y","srv"],"env":{"TOKEN":"<t>"}},"timeout":30}
	stdioLink = "aghub://import?type=mcp&payload=eyJuYW1lIjoiZ2l0aHViIiwidHJhbnNwb3J0Ijp7InR5cGUiOiJzdGRpbyIsImNvbW1hbmQiOiJucHgiLCJhcmdzIjpbIi15Iiwic3J2Il0sImVudiI6eyJUT0tFTiI6Ijx0PiJ9fSwidGltZW91dCI6MzB9"
)

func TestSkillImport(t *testing.T) {
	h := open(t, skillLink)
	h.see(t, "確認匯入", "PDF Processing", "anthropics/skills", "作者: Anthropic")
	for _, a := range h.AccessAll() {
		if a.Name == "PDF Processing" {
			h.MoveTo(a.Bounds.Center())
		}
	}
	h.Advance(2 * time.Second)
	h.see(t, "pdf") // the name installed, which the link's title hides
	h.click(t, "安裝")
	if sent := h.b.lines(); len(sent) != 0 {
		t.Fatalf("installed with no agent chosen: %q", sent)
	}
	h.click(t, "Claude Code")
	h.click(t, "安裝")
	want := `POST skills/install {"source":"anthropics/skills","agents":["claude"],"skills":["pdf"],"scope":"global","project_path":null,"install_all":false}`
	if sent := h.b.lines(); len(sent) != 1 || sent[0] != want {
		t.Errorf("sent %q", sent)
	}
	h.see(t, "安裝成功", "完成")
	h.click(t, "完成")
	if h.HasText("確認匯入") {
		t.Error("still open")
	}
}

func TestExecutableMcpNeedsConsent(t *testing.T) {
	h := open(t, stdioLink)
	h.see(t, "github", "STDIO", "npx", "30秒", `"TOKEN": "<t>"`)
	h.click(t, "Claude Code")
	h.click(t, "安裝")
	if sent := h.b.lines(); len(sent) != 0 {
		t.Fatalf("stored a command without consent: %q", sent)
	}
	h.click(t, "我了解此匯入會持久保存一個可執行命令，供代理稍後執行。")
	h.click(t, "安裝")
	sent := h.b.lines()
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "POST agents/claude/mcps ") {
		t.Fatalf("sent %q", sent)
	}
	// Everything reviewed is what is stored, nothing more.
	var body, want map[string]any
	json.Unmarshal([]byte(strings.SplitN(sent[0], " ", 3)[2]), &body)
	json.Unmarshal([]byte(`{"name":"github","transport":{"type":"stdio","command":"npx","args":["-y","srv"],"env":{"TOKEN":"<t>"}},"timeout":30}`), &want)
	if !reflect.DeepEqual(body, want) {
		t.Errorf("sent %v, want %v", body, want)
	}
	h.see(t, "安裝成功")
}

func TestPartialFailureAndTheNextLink(t *testing.T) {
	h := open(t, stdioLink, skillLink)
	h.b.fails = map[string]string{"agents/codex/mcps": "disk full"}
	h.click(t, "Claude Code")
	h.click(t, "Codex")
	h.click(t, "我了解此匯入會持久保存一個可執行命令，供代理稍後執行。")
	h.click(t, "安裝")
	h.see(t, "安裝成功", "disk full")
	if h.HasText("安裝中...") {
		t.Error("still installing")
	}
	// The next link shows once this one is closed.
	h.click(t, "完成")
	h.see(t, "PDF Processing")
	h.click(t, "取消")
	if h.HasText("確認匯入") || len(h.b.lines()) != 2 {
		t.Errorf("open or wrote: %q %q", h.Texts(), h.b.lines())
	}
}

func TestFailedSkillImportSaysWhy(t *testing.T) {
	h := open(t, skillLink)
	h.b.fails = map[string]string{"skills/install": "clone failed"}
	h.click(t, "Claude Code")
	h.click(t, "安裝")
	h.see(t, "clone failed", "完成")
}

func TestLinkArrivingWhileRunning(t *testing.T) {
	h := open(t)
	if h.HasText("確認匯入") {
		t.Fatal("open with nothing to review")
	}
	intent, _ := logic.ParseDeepLink(skillLink)
	Deliver(*intent)
	h.Settle(t)
	h.see(t, "PDF Processing")
}

func TestSkillImportWithWarningSigns(t *testing.T) {
	h := open(t, skillLink)
	h.b.refused = `{"success":false,"agents":[{"name":"pdf","agent":"claude","success":false,"error":"run --accept-findings","code":"SKILL_AUDIT_BLOCKED","skill":"pdf","judged":{"pdf":"h1"},"findings":[{"rule":"download-exec","severity":"block","file":"install.sh","line":2,"excerpt":"x"}]}]}`
	h.click(t, "Claude Code")
	h.click(t, "安裝")
	h.see(t, "install.sh:2", "沒有安裝：發現可疑跡象")
	if h.HasText("run --accept-findings") {
		t.Error("the server's text shows")
	}
	h.click(t, "仍要安裝")
	for range 20 {
		h.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	if sent := h.b.lines(); len(sent) != 2 || !strings.Contains(sent[1], `"accept_findings":true`) || !strings.Contains(sent[1], `"judged":{"pdf":"h1"}`) || h.HasText("沒有安裝：發現可疑跡象") {
		t.Errorf("sent %q, shown %q", sent, h.Texts())
	}
}
