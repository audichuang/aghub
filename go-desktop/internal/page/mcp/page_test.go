package mcp_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/mcp"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// backend is aghub-api as a test scripts it: reads come from the stub's
// recordings, writes are recorded and answered by write.
type backend struct {
	mu    sync.Mutex
	calls []string
	write func(call string) (status int, body string)
	read  func(r *http.Request) (status int, body string, ok bool)
}

func (b *backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		b.mu.Lock()
		read := b.read
		b.mu.Unlock()
		if read != nil {
			if status, body, ok := read(r); ok {
				answer(w, status, body)
				return
			}
		}
		stub.New(stub.Options{Page: "mcp"}).ServeHTTP(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	query := r.URL.Query()
	call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/")
	if len(query) > 0 {
		call += "?" + query.Encode()
	}
	if len(body) > 0 {
		call += " " + strings.TrimSpace(string(body))
	}
	b.mu.Lock()
	b.calls = append(b.calls, call)
	write := b.write
	b.mu.Unlock()
	status, out := http.StatusOK, "{}"
	if write != nil {
		status, out = write(call)
	}
	answer(w, status, out)
}

func answer(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	io.WriteString(w, body)
}

func (b *backend) sent() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

func (b *backend) script(write func(string) (int, string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.write, b.calls = write, nil
}

type harness struct {
	pagetest.Page
	t   *testing.T
	api *backend
}

func open(t *testing.T, at string, b *backend, o stub.Options, prepare func(*store.Store) error) harness {
	t.Helper()
	if b != nil {
		server := httptest.NewServer(b)
		t.Cleanup(server.Close)
		o.Upstream, _ = url.Parse(server.URL)
	}
	return harness{pagetest.Open(t, at, mcp.View, o, prepare), t, b}
}

func (h harness) tr(key string, args ...any) string { return h.Env.T.T(key, args...) }

func (h harness) click(label string) {
	h.t.Helper()
	if err := h.Click(label); err != nil {
		h.t.Fatalf("%v\n%q", err, h.Texts())
	}
	h.Advance(time.Second)
}

// control presses the element named name that ok accepts: a field or a tag,
// whose name its label or the list's marks also carry.
func (h harness) control(name string, ok func(ui.AccessInfo) bool) {
	h.t.Helper()
	for _, a := range h.AccessAll() {
		if a.Name == name && ok(a) {
			h.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
			h.Advance(time.Second)
			return
		}
	}
	h.t.Fatalf("no control %q: %q", name, h.Texts())
}

func (h harness) tag(name string) {
	h.t.Helper()
	h.control(name, func(a ui.AccessInfo) bool { return a.Selectable || a.Role == ui.RoleCheckBox })
}

// button presses the button named name. A dialog titled like its button takes
// a Click on that name for itself.
func (h harness) button(name string) {
	h.t.Helper()
	h.control(name, func(a ui.AccessInfo) bool { return a.Role == ui.RoleButton && !a.Disabled })
}

// field is what the text field named label holds.
func (h harness) field(label string) string {
	h.t.Helper()
	for _, a := range h.AccessAll() {
		if a.Name == label && a.Role == ui.RoleTextField {
			return a.Value
		}
	}
	h.t.Fatalf("no field %q: %q", label, h.Texts())
	return ""
}

func (h harness) into(label, text string) {
	h.t.Helper()
	h.control(label, func(a ui.AccessInfo) bool { return a.Role == ui.RoleTextField || a.Role == ui.RoleSearch })
	h.Key(ui.Super, ui.KeyA)
	h.Type(text)
	h.Advance(time.Second)
}

// down scrolls the panel to its foot, where the buttons of a long form are.
func (h harness) down() {
	h.Scroll(ui.Point{X: 800, Y: 400}, 0, 4000)
	h.Advance(time.Second)
}

// until advances the window until done, for what a write answers.
func (h harness) until(what string, done func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		h.Advance(50 * time.Millisecond)
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("no %s: sent %q, shown %q", what, h.api.sent(), h.Texts())
}

func (h harness) shows(text string) {
	h.t.Helper()
	h.until(text, func() bool { return h.HasText(text) })
}

func (h harness) has(texts ...string) {
	h.t.Helper()
	for _, text := range texts {
		if !h.HasText(text) {
			h.t.Errorf("missing %q: %q", text, h.Texts())
		}
	}
}

// described checks what the check box named name tells of its state.
func (h harness) described(name string, texts ...string) {
	h.t.Helper()
	for _, a := range h.AccessAll() {
		if a.Name != name || a.Role != ui.RoleCheckBox {
			continue
		}
		for _, text := range texts {
			if !strings.Contains(a.Description, text) {
				h.t.Errorf("%s says %q, not %q", name, a.Description, text)
			}
		}
		return
	}
	h.t.Errorf("no check box %q", name)
}

func (h harness) lacks(texts ...string) {
	h.t.Helper()
	for _, text := range texts {
		if h.HasText(text) {
			h.t.Errorf("shows %q: %q", text, h.Texts())
		}
	}
}

func remote(transport api.TransportDto) string {
	return "/mcp?server=" + url.QueryEscape(logic.McpMergeKey(transport))
}

var context7 = api.TransportDto{Type: "streamable_http", URL: "https://mcp.context7.com/mcp", Headers: &map[string]string{
	"Authorization": "Bearer example-token-not-real", "X-Client": "aghub", "X-Region": "ap-northeast-1",
}}

const gitEnv = `{"GITHUB_HOST":"github.example.com","GITHUB_PERSONAL_ACCESS_TOKEN":"example-token-not-real","LOG_LEVEL":"info"}`

const gitArgs = `["-y","@modelcontextprotocol/server-github"]`

func project(p *store.Store) error {
	_, err := p.AddProject(logic.LocalConnectionID, "demo-app", "/Users/demo/demo-app")
	return err
}

func wantSent(t *testing.T, got []string, want ...string) {
	t.Helper()
	got = slices.Clone(got)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("sent\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestListSearchAndDetail(t *testing.T) {
	h := open(t, "/mcp", &backend{}, stub.Options{}, nil)
	h.has("github", "filesystem", "context7", "公司內部知識庫", "a-very-long-server-name",
		"npx -y @modelcontextprotocol/server-github", "GITHUB_HOST", h.tr("mcpAliasSummary", "nameCount", 2, "agentCount", 2))
	// cursor is not available, and two env variables show before the rest.
	h.lacks("cursor-only", "LOG_LEVEL")
	h.click(h.tr("showMore", "count", 1))
	h.has("LOG_LEVEL")
	h.into(h.tr("searchServers"), "context")
	h.has(h.tr("mcpOutsideSearchResults"))
	h.lacks("filesystem")
	h.click(h.tr("clearSearch"))
	h.has("filesystem")
	h.lacks(h.tr("mcpOutsideSearchResults"))
	h.click("context7")
	h.has("(Streamable HTTP)", "https://mcp.context7.com/mcp", strings.ToUpper(h.tr("headersCount", "count", 3)), h.tr("disabled"))
	if got := h.Env.Router.Query("server"); got != logic.McpMergeKey(context7) {
		t.Errorf("?server= %q", got)
	}
	h.into(h.tr("searchServers"), "zzzz")
	h.has(h.tr("noServersMatch"))
}

func TestStates(t *testing.T) {
	empty := open(t, "/mcp", nil, stub.Options{Empty: true}, nil)
	empty.has(empty.tr("noServersMatch"), empty.tr("selectServer"), empty.tr("addMcpServer"))

	failing := open(t, "/mcp", nil, stub.Options{Fail: true}, nil)
	failing.has(failing.tr("errorBoundaryTitle"))
	failing.lacks(failing.tr("noServersMatch"))
	// The details start where a 448 column centered in the card does.
	var center, details float32
	for _, a := range failing.AccessAll() {
		if a.Name == failing.tr("retry") {
			center = a.Bounds.X + a.Bounds.W/2
		}
		if a.Name == failing.tr("errorBoundaryDetailsToggle") {
			details = a.Bounds.X
		}
	}
	if off := center - details - 224; off < -1 || off > 1 {
		t.Errorf("details at %v, the button's middle at %v", details, center)
	}
	failing.click(failing.tr("errorBoundaryDetailsToggle"))
	failing.has("status code 500")
	failing.Stub.Set(stub.Options{Page: "mcp"})
	failing.click(failing.tr("retry"))
	failing.Settle(t)
	failing.has("filesystem")

	loading := open(t, "/mcp", nil, stub.Options{Delay: time.Hour}, nil)
	loading.lacks(loading.tr("noServersMatch"), loading.tr("searchServers"), loading.tr("errorBoundaryTitle"))

	// A refresh that fails keeps the list and says so.
	stale := open(t, "/mcp", nil, stub.Options{}, nil)
	stale.Stub.Set(stub.Options{Page: "mcp", Fail: true})
	stale.click(stale.tr("refreshServers"))
	stale.Settle(t)
	stale.has("filesystem", "status code 500", stale.tr("retry"))
}

func TestStarAndCopy(t *testing.T) {
	var prefs *store.Store
	h := open(t, "/mcp", &backend{}, stub.Options{}, func(p *store.Store) error { prefs = p; return nil })
	h.click("filesystem")
	h.click(h.tr("starServer"))
	h.has("filesystem")
	stars, err := prefs.StarredMCPs()
	if err != nil || len(stars) != 1 || !strings.Contains(stars[0], "server-filesystem") {
		t.Fatalf("starred %q, %v", stars, err)
	}
	// Starred servers come first.
	if texts := h.Texts(); slices.Index(texts, "filesystem") > slices.Index(texts, "github") {
		t.Errorf("order %q", texts)
	}
	h.click(h.tr("unstarServer"))
	h.click(h.tr("copyConfig"))
	h.has(h.tr("copied"), h.tr("copyConfigSuccess"))
	if got := h.Clipboard(); !strings.Contains(got, `"mcpServers"`) || !strings.Contains(got, `"filesystem"`) {
		t.Errorf("clipboard %s", got)
	}
	h.Advance(3 * time.Second)
	h.until("the copy button", func() bool { return !h.HasText(h.tr("copied")) })
	h.FailClipboard(errors.New("denied"))
	h.click(h.tr("copyConfig"))
	h.has(h.tr("copyConfigError"))
}

func TestCreate(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("addMcpServer"))
	h.click(h.tr("manualCreation"))
	h.click(h.tr("create"))
	h.has(h.tr("validationNameRequired"), h.tr("validationCommandRequired"))
	wantSent(t, b.sent())

	h.into(h.tr("name"), "  fs-two ")
	h.into(h.tr("command"), "npx")
	h.into(h.tr("args"), `-y "my server"`)
	h.lacks(h.tr("validationNameRequired"))
	// A timeout hidden under "advanced" opens it to say what is wrong.
	h.click(h.tr("advanced"))
	h.into(h.tr("timeout"), "-3")
	h.click(h.tr("advanced"))
	h.click(h.tr("create"))
	h.has(h.tr("validationTimeoutPositiveInteger"))
	h.into(h.tr("timeout"), "45")
	h.tag("Codex")

	b.script(func(string) (int, string) {
		return 200, `{"success_count":1,"failed_count":1,"results":[{"agent":"claude","ok":true},{"agent":"codex","ok":false,"error":"already exists"}]}`
	})
	h.click(h.tr("create"))
	h.shows(h.tr("batchCreateSucceededOn", "agents", "claude"))
	h.has(h.tr("batchCreateFailedOn", "failures", "codex: already exists"))
	body := func(agents string) string {
		return `POST mcps/batch?scope=global {"agents":` + agents + `,"mcp":{"name":"fs-two","transport":{"type":"stdio","command":"npx","args":["-y","my server"],"env":null,"timeout":45},"timeout":45}}`
	}
	wantSent(t, b.sent(), body(`["claude","codex"]`))

	b.script(func(string) (int, string) { return 500, `{"error":"disk full","code":"INTERNAL"}` })
	h.click(h.tr("create"))
	h.shows(h.tr("createError", "error", "disk full"))
	// Only the refused agent is tried again, and nothing typed is lost.
	wantSent(t, b.sent(), body(`["codex"]`))
	if got := h.field(h.tr("name")); got != "  fs-two " {
		t.Errorf("the name is %q", got)
	}

	b.script(func(string) (int, string) {
		return 200, `{"success_count":1,"failed_count":0,"results":[{"agent":"codex","ok":true}]}`
	})
	h.click(h.tr("create"))
	h.until("the panel to close", func() bool { return !h.HasText(h.tr("createMcpServer")) })
	want := logic.McpMergeKey(api.TransportDto{Type: "stdio", Command: "npx", Args: []string{"-y", "my server"}})
	if got := h.Env.Router.Query("server"); got != want {
		t.Errorf("selected %q, want %q", got, want)
	}
}

func TestCreatePendingAndRemote(t *testing.T) {
	release := make(chan struct{})
	b := &backend{write: func(string) (int, string) {
		<-release
		return 200, `{"success_count":1,"failed_count":0,"results":[{"agent":"claude","ok":true}]}`
	}}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("addMcpServer"))
	h.click(h.tr("manualCreation"))
	h.into(h.tr("name"), "docs")
	h.control(h.tr("transportType"), func(a ui.AccessInfo) bool { return a.Role == ui.RolePopUpButton || a.Role == ui.RoleComboBox })
	h.click("sse")
	h.into("URL", "ftp://example")
	h.click(h.tr("create"))
	h.has(h.tr("validationUrlProtocol"))
	h.into("URL", "https://example.test/sse")
	h.into(h.tr("httpHeaderEditor.keyPlaceholder"), "X-Key")
	h.click(h.tr("create"))
	h.has(h.tr("validationValueRequired"))
	h.into(h.tr("httpHeaderEditor.valuePlaceholder"), "1")
	h.click(h.tr("create"))
	h.shows(h.tr("creating"))
	h.click(h.tr("creating"))
	close(release)
	h.until("the panel to close", func() bool { return !h.HasText(h.tr("createMcpServer")) })
	wantSent(t, b.sent(), `POST mcps/batch?scope=global {"agents":["claude"],"mcp":{"name":"docs","transport":{"type":"sse","url":"https://example.test/sse","headers":{"X-Key":"1"},"timeout":null},"timeout":null}}`)
}

// React also refuses to send for a pair of the transport that is not shown,
// with nothing on screen to say why.
func TestHiddenPairsDoNotBlock(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("addMcpServer"))
	h.click(h.tr("manualCreation"))
	h.into(h.tr("name"), "docs")
	h.into(h.tr("envEditor.keyPlaceholder"), "HALF")
	h.control(h.tr("transportType"), func(a ui.AccessInfo) bool { return a.Role == ui.RolePopUpButton || a.Role == ui.RoleComboBox })
	h.click("sse")
	h.into("URL", "https://example.test/sse")
	h.click(h.tr("create"))
	h.until("a request", func() bool { return len(b.sent()) == 1 })
}

func TestEnvFromClipboard(t *testing.T) {
	h := open(t, "/mcp", &backend{}, stub.Options{}, nil)
	h.click(h.tr("addMcpServer"))
	h.click(h.tr("manualCreation"))
	h.SetClipboard("nothing here")
	h.click(h.tr("envEditor.importFromClipboard"))
	h.has(h.tr("unknownError"))
	h.SetClipboard("# keys\nexport TOKEN=\"a b\"\n  export HOST=example.test # prod\n")
	h.click(h.tr("envEditor.importFromClipboard"))
	var got []string
	for _, a := range h.AccessAll() {
		if a.Role == ui.RoleTextField && (a.Name == h.tr("envEditor.keyPlaceholder") || a.Name == h.tr("envEditor.valuePlaceholder")) {
			got = append(got, a.Value)
		}
	}
	if want := []string{"TOKEN", "a b", "HOST", "example.test"}; !slices.Equal(got, want) {
		t.Errorf("pairs %q, want %q", got, want)
	}
}

// React names the first refusal alone.
func TestEveryRefusalIsNamed(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	b.script(func(call string) (int, string) {
		if strings.Contains(call, " agents/codex/") {
			return 403, `{"error":"read only","code":"INTERNAL"}`
		}
		return 500, `{"error":"disk full","code":"INTERNAL"}`
	})
	h.click(h.tr("deleteTooltip"))
	h.button(h.tr("deleteMcpServer"))
	h.shows("claude: disk full\ncodex: read only")

	// A page of its own: the toast stands over the form's button.
	h = open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("editTooltip"))
	h.down()
	h.click(h.tr("save"))
	h.shows(h.tr("saveError", "error", "claude: disk full; codex: read only"))
}

func TestEdit(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("editTooltip"))
	h.has(h.tr("editMcpServer"), h.tr("changeWillApplyToAgents", "count", 2, "agents", "Claude, Codex"))
	if got := h.field(h.tr("args")); got != "-y @modelcontextprotocol/server-github" {
		t.Errorf("args %q", got)
	}
	h.into(h.tr("name"), "gh")
	b.script(func(call string) (int, string) {
		if strings.HasPrefix(call, "PUT agents/codex/") {
			return 409, `{"error":"name taken","code":"RESOURCE_EXISTS"}`
		}
		return 200, `{}`
	})
	h.down()
	h.click(h.tr("save"))
	h.shows(h.tr("saveError", "error", "codex: name taken"))
	body := `{"name":"gh","transport":{"type":"stdio","command":"npx","args":` + gitArgs + `,"env":` + gitEnv + `,"timeout":null},"enabled":null,"timeout":null}`
	wantSent(t, b.sent(),
		"PUT agents/claude/mcps/github?scope=global "+body,
		"PUT agents/codex/mcps/github-mcp?scope=global "+body)

	// The saved one is not renamed again.
	b.script(nil)
	h.down()
	h.click(h.tr("save"))
	h.until("the panel to close", func() bool { return !h.HasText(h.tr("editMcpServer")) })
	wantSent(t, b.sent(), "PUT agents/codex/mcps/github-mcp?scope=global "+body)
}

func TestImport(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("addMcpServer"))
	h.click(h.tr("importFromJson"))
	h.click(h.tr("parseAndImport"))
	h.has(h.tr("validationJsonRequired"))
	h.into(h.tr("jsonConfig"), "{oops")
	h.click(h.tr("parseAndImport"))
	h.has(h.tr("invalidJson"))
	h.into(h.tr("jsonConfig"), `{"mcpServers":{}}`)
	h.lacks(h.tr("invalidJson"))
	h.click(h.tr("parseAndImport"))
	h.has(h.tr("parseError"))
	// React sends it on, for the server to refuse.
	h.into(h.tr("jsonConfig"), `{"mcpServers":{"a":{"command":"a","timeout":1.5}}}`)
	h.click(h.tr("parseAndImport"))
	h.has(h.tr("parseError"))
	// The first server of the text, not of the alphabet.
	h.into(h.tr("jsonConfig"), `{"mcpServers":{"zeta":{"url":"https://z.test/mcp","type":"http","timeout":5},"alpha":{"command":"a"}}}`)
	h.click(h.tr("parseAndImport"))
	h.has(h.tr("confirmImport"), "zeta", "streamable_http", "https://z.test/mcp")
	h.tag("Codex")
	b.script(func(call string) (int, string) {
		if strings.HasPrefix(call, "POST agents/codex/") {
			return 409, `{"error":"already exists","code":"RESOURCE_EXISTS"}`
		}
		return 200, `{}`
	})
	h.click(h.tr("confirm"))
	h.shows(h.tr("batchCreateFailedOn", "failures", "codex: already exists"))
	h.has(h.tr("batchCreateSucceededOn", "agents", "claude"))
	body := `{"name":"zeta","transport":{"type":"streamable_http","url":"https://z.test/mcp","headers":null,"timeout":5},"timeout":5}`
	wantSent(t, b.sent(),
		"POST agents/claude/mcps?scope=global "+body,
		"POST agents/codex/mcps?scope=global "+body)
	b.script(nil)
	h.click(h.tr("confirm"))
	h.until("the panel to close", func() bool { return !h.HasText(h.tr("parseAndImport")) })
	wantSent(t, b.sent(), "POST agents/codex/mcps?scope=global "+body)
}

func TestDelete(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("deleteTooltip"))
	h.has(h.tr("deleteMcpMultipleConfirm", "name", "github", "count", 2, "agents", "Claude, Codex"))
	b.script(func(call string) (int, string) {
		if strings.HasPrefix(call, "DELETE agents/codex/") {
			return 403, `{"error":"read only","code":"INTERNAL"}`
		}
		return 200, `{}`
	})
	h.button(h.tr("deleteMcpServer"))
	h.shows("codex: read only")
	h.has(h.tr("deleteMcpError"), h.tr("cancel"))
	wantSent(t, b.sent(),
		"DELETE agents/claude/mcps/github?agents=claude%2Ccodex&confirm=true&scope=global",
		"DELETE agents/codex/mcps/github-mcp?agents=codex%2Cclaude&confirm=true&scope=global")
	b.script(nil)
	h.button(h.tr("deleteMcpServer"))
	h.shows(h.tr("deleteMcpSuccess"))
}

// As in React, a write to a group reaches the copies of agents that are not
// usable too (cursor here), though no chip shows them.
func TestHiddenAgentsAreWrittenToo(t *testing.T) {
	server := func(agent string) string {
		return `{"name":"s","enabled":true,"transport":{"type":"stdio","command":"npx","timeout":null},"timeout":null,"source":"global","agent":"` + agent + `"}`
	}
	b := &backend{read: func(r *http.Request) (int, string, bool) {
		if !strings.HasSuffix(r.URL.Path, "/mcps") {
			return 0, "", false
		}
		return 200, "[" + server("claude") + "," + server("cursor") + "]", true
	}}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.lacks("Cursor")
	deletes := []string{
		"DELETE agents/claude/mcps/s?agents=claude%2Ccursor&confirm=true&scope=global",
		"DELETE agents/cursor/mcps/s?agents=cursor%2Cclaude&confirm=true&scope=global",
	}

	h.click(h.tr("deleteTooltip"))
	h.has(h.tr("deleteMcpMultipleConfirm", "name", "s", "count", 2, "agents", "Claude, Cursor"))
	h.button(h.tr("deleteMcpServer"))
	h.shows(h.tr("deleteMcpSuccess"))
	wantSent(t, b.sent(), deletes...)

	h.click(h.tr("editTooltip"))
	h.has(h.tr("changeWillApplyToAgents", "count", 2, "agents", "Claude, Cursor"))
	b.script(nil)
	h.down()
	h.click(h.tr("save"))
	h.until("the panel to close", func() bool { return !h.HasText(h.tr("editMcpServer")) })
	body := `{"name":null,"transport":{"type":"stdio","command":"npx","args":[],"env":null,"timeout":null},"enabled":null,"timeout":null}`
	wantSent(t, b.sent(),
		"PUT agents/claude/mcps/s?scope=global "+body,
		"PUT agents/cursor/mcps/s?scope=global "+body)

	b.script(nil)
	h.click(h.tr("multiSelect"))
	h.click("s")
	h.has("1/1")
	h.click(h.tr("deleteSelected"))
	h.button(h.tr("deleteSelected"))
	h.until("the bar to close", func() bool { return !h.HasText("1/1") })
	wantSent(t, b.sent(), deletes...)
}

func TestManageAgents(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp?server="+url.QueryEscape(logic.McpMergeKey(context7)), b, stub.Options{}, nil)
	h.click(h.tr("addToAgent"))
	h.has(h.tr("manageAgents"), h.tr("alreadyAdded"), h.tr("unconfigured"))
	h.click(h.tr("applyChanges"))
	wantSent(t, b.sent())
	h.tag("Claude Code")
	h.has("+ " + h.tr("adding"))
	b.script(func(string) (int, string) {
		return 200, `{"success_count":0,"failed_count":1,"results":[{"agent":"claude","scope":"global","project_root":null,"action":"copy","success":false,"ok":false,"already_present":false,"error":"permission denied"}]}`
	})
	h.click(h.tr("applyChanges"))
	h.shows("permission denied")
	h.has(h.tr("agentChangesFailed", "success", 0, "failed", 1))
	h.described("Claude Code", h.tr("unknownError"), "permission denied")
	h.described("Codex", h.tr("alreadyAdded"))
	request := `POST mcps/reconcile {"source":{"agent":"codex","scope":"global","project_root":null,"name":"context7"},"added":["claude"],"removed":null,"confirm":true}`
	wantSent(t, b.sent(), request)
	b.script(func(string) (int, string) { return 200, `{"success_count":1,"failed_count":0,"results":[]}` })
	h.click(h.tr("applyChanges"))
	h.shows(h.tr("agentChangesApplied", "count", 1))
	h.until("the dialog to close", func() bool { return !h.HasText(h.tr("manageAgents")) })
	wantSent(t, b.sent(), request)
}

func TestTransfer(t *testing.T) {
	b := &backend{}
	broken := true
	b.read = func(r *http.Request) (int, string, bool) {
		if r.URL.Query().Get("scope") != "project" {
			return 0, "", false
		}
		if broken {
			return 500, `{"error":"cannot read the project","code":"INTERNAL"}`, true
		}
		return 200, `[{"name":"github","enabled":true,"transport":{"type":"stdio","command":"npx","timeout":null},"timeout":null,"source":"project","agent":"claude"}]`, true
	}
	h := open(t, "/mcp", b, stub.Options{}, project)
	h.click(h.tr("transfer"))
	h.click(h.tr("selectScopePlaceholder"))
	h.click("demo-app")
	// Not being able to read the destination is not "nothing is there".
	h.shows("cannot read the project")
	h.lacks(h.tr("unconfigured"))
	b.mu.Lock()
	broken = false
	b.mu.Unlock()
	h.click(h.tr("retry"))
	h.shows(h.tr("alreadyAdded"))
	h.tag("Codex")
	h.has("+ " + h.tr("adding"))
	// A request that fails as a whole is said on the rows too; React leaves them
	// spinning.
	b.script(func(string) (int, string) { return 500, `{"error":"disk full","code":"INTERNAL"}` })
	h.button(h.tr("transfer"))
	h.shows("disk full")
	// The toast and Codex's row.
	var told int
	for _, text := range h.Texts() {
		if text == "disk full" {
			told++
		}
	}
	if told != 2 {
		t.Errorf("said %d times: %q", told, h.Texts())
	}
	b.sent()
	b.script(func(string) (int, string) {
		return 200, `{"success_count":1,"failed_count":0,"results":[]}`
	})
	h.button(h.tr("transfer"))
	h.shows(h.tr("transferApplied", "count", 1))
	wantSent(t, b.sent(), `POST mcps/transfer {"source":{"agent":"claude","scope":"global","project_root":null,"name":"github"},"destinations":[{"agent":"codex","scope":"project","project_root":"/Users/demo/demo-app"}]}`)
}

func TestBulk(t *testing.T) {
	b := &backend{}
	h := open(t, "/mcp", b, stub.Options{}, nil)
	h.click(h.tr("multiSelect"))
	h.click("github")
	h.click("filesystem")
	h.has("2/6")

	h.click(h.tr("manageAgents"))
	h.has(h.tr("bulkManageMcpAgentsHint", "count", 2), "2/2", "1/2")
	// codex has one of the two: checking it adds the other.
	h.tag("Codex")
	b.script(func(string) (int, string) { return 200, `{"success_count":1,"failed_count":0,"results":[]}` })
	h.click(h.tr("bulkAgentsApply"))
	h.shows(h.tr("bulkMcpAgentsDone", "count", 1))
	wantSent(t, b.sent(), `POST mcps/reconcile {"source":{"agent":"claude","scope":"global","project_root":null,"name":"filesystem"},"added":["codex"],"removed":null,"confirm":true}`)

	// Removing asks first, and a refusal says why.
	h.click(h.tr("manageAgents"))
	h.tag("Claude Code")
	b.script(func(string) (int, string) { return 409, `{"error":"read from the shared master","code":"INVALID"}` })
	h.click(h.tr("bulkAgentsApply"))
	h.has(h.tr("bulkMcpAgentsConfirmRemoveBody", "count", 2))
	wantSent(t, b.sent())
	h.button(h.tr("bulkAgentsApply"))
	h.shows(h.tr("bulkAgentsSomeFailed", "success", 0, "failed", 2))
	h.has("read from the shared master")
	if got := b.sent(); len(got) != 2 {
		t.Errorf("sent %q", got)
	}

	// So does an agent refused within an answer of 200.
	h.click(h.tr("manageAgents"))
	h.tag("Codex")
	b.script(func(string) (int, string) {
		return 200, `{"success_count":0,"failed_count":1,"results":[{"agent":"codex","success":false,"error":"config is read-only"}]}`
	})
	h.click(h.tr("bulkAgentsApply"))
	h.shows("codex: config is read-only")
	h.has(h.tr("bulkAgentsSomeFailed", "success", 0, "failed", 1))

	b.script(func(call string) (int, string) {
		if strings.Contains(call, "filesystem") {
			return 423, `{"error":"busy","code":"INTERNAL"}`
		}
		return 200, `{}`
	})
	h.click(h.tr("deleteSelected"))
	h.has(h.tr("bulkDeleteMcpConfirm", "count", 2))
	h.button(h.tr("deleteSelected"))
	h.shows(h.tr("bulkDeleteFailedItems", "count", 1, "items", "filesystem (claude): busy"))
	wantSent(t, b.sent(),
		"DELETE agents/claude/mcps/filesystem?confirm=true&scope=global",
		"DELETE agents/claude/mcps/github?agents=claude%2Ccodex&confirm=true&scope=global",
		"DELETE agents/codex/mcps/github-mcp?agents=codex%2Cclaude&confirm=true&scope=global")
	b.script(nil)
	h.button(h.tr("deleteSelected"))
	h.until("the bar to close", func() bool { return !h.HasText("2/6") })
	if len(b.sent()) != 3 {
		t.Errorf("sent %q", b.sent())
	}
}
