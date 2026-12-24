package inference_test

import (
	"errors"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/page"
	"github.com/audichuang/aghub/go-desktop/internal/page/inference"
	"github.com/audichuang/aghub/go-desktop/internal/page/pagetest"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

var t9n = i18n.Load("zh-Hant")

func tr(key string, args ...any) string { return t9n.T(key, args...) }

// password is what the stub answers for a provider's key.
const password = "stub-key-not-a-secret"

type screen struct {
	pagetest.Page
	t     *testing.T
	net   *stub.SubagentsNet
	reads *reads
}

// reads keeps the GETs that went through.
type reads struct {
	mu   sync.Mutex
	uris []string
}

func (r *reads) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet {
		r.mu.Lock()
		r.uris = append(r.uris, strings.TrimPrefix(req.URL.Path, "/api/v1"))
		r.mu.Unlock()
	}
	return http.DefaultTransport.RoundTrip(req)
}

func (r *reads) count(uri string) (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.uris {
		if u == uri {
			n++
		}
	}
	return n
}

// reread waits for uri to have been read more than before times.
func (s screen) reread(uri string, before int) {
	s.t.Helper()
	s.wait("another read of "+uri, func() bool { return s.reads.count(uri) > before })
}

// open shows the page over a transport that answers as rules say.
func open(t *testing.T, o stub.Options, rules ...stub.SubagentsRule) screen {
	t.Helper()
	p := pagetest.Open(t, "/inference-providers", inference.View, o, nil)
	seen := &reads{}
	net := stub.NewSubagentsNet(seen, rules...)
	p.Env.API.HTTP = &http.Client{Transport: net}
	// Lets the held ones go, so that the server can close.
	t.Cleanup(net.Release)
	return screen{p, t, net, seen}
}

// wait advances the window until ok.
func (s screen) wait(what string, ok func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		s.Advance(50 * time.Millisecond)
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.t.Fatalf("waited for %s: %q", what, s.Texts())
}

func (s screen) shows(text string) {
	s.t.Helper()
	s.wait(text, func() bool { return s.HasText(text) })
}

func (s screen) gone(text string) {
	s.t.Helper()
	s.wait("no "+text, func() bool { return !s.HasText(text) })
}

// node is the last of the things named name with one of the roles, the one of
// the dialog over the page's.
func (s screen) node(name string, roles ...ui.AccessRole) (found ui.AccessInfo, ok bool) {
	for _, n := range s.AccessAll() {
		if slices.Contains(roles, n.Role) && n.Name == name && n.Bounds.W > 0 {
			found, ok = n, true
		}
	}
	return found, ok
}

func (s screen) press(name string, roles ...ui.AccessRole) {
	s.t.Helper()
	if len(roles) == 0 {
		roles = []ui.AccessRole{ui.RoleButton}
	}
	// What it is on may still be loading.
	s.wait(name, func() bool { _, ok := s.node(name, roles...); return ok })
	n, _ := s.node(name, roles...)
	s.ClickAt(n.Bounds.Center())
	s.Advance(500 * time.Millisecond)
}

func (s screen) row(name string) {
	s.t.Helper()
	s.press(name, ui.RoleListItem)
}

// scrollUpTo brings what is named name into the window from below it.
func (s screen) scrollUpTo(name string) {
	s.t.Helper()
	for range 40 {
		if n, ok := s.node(name, ui.RoleButton); ok && n.Bounds.Y >= 0 && n.Bounds.Y+n.Bounds.H <= 700 {
			return
		}
		s.Scroll(ui.Point{X: 760, Y: 400}, 0, -100)
		s.Advance(50 * time.Millisecond)
	}
	s.t.Fatalf("no %q in reach: %+v", name, s.AccessAll())
}

// scrollTo brings what is named name into the window.
func (s screen) scrollTo(name string) {
	s.t.Helper()
	for range 40 {
		if n, ok := s.node(name, ui.RoleButton, ui.RoleTextField); ok && n.Bounds.Y >= 0 && n.Bounds.Y+n.Bounds.H <= 800 {
			return
		}
		s.Scroll(ui.Point{X: 760, Y: 400}, 0, 200)
		s.Advance(50 * time.Millisecond)
	}
	s.t.Fatalf("no %q in reach: %+v", name, s.AccessAll())
}

func (s screen) fill(label, text string) {
	s.t.Helper()
	n, ok := s.node(label, ui.RoleTextField)
	if !ok {
		s.t.Fatalf("no field %q: %+v", label, s.AccessAll())
	}
	s.ClickAt(n.Bounds.Center())
	s.Advance(100 * time.Millisecond)
	mod := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mod = ui.Super
	}
	s.Key(mod, ui.KeyA)
	if text == "" {
		s.Key(0, ui.KeyBackspace)
	} else {
		s.Type(text)
	}
	s.Advance(200 * time.Millisecond)
}

func (s screen) value(label string) string {
	s.t.Helper()
	n, ok := s.node(label, ui.RoleTextField)
	if !ok {
		s.t.Fatalf("no field %q: %+v", label, s.AccessAll())
	}
	return n.Value
}

// wrote waits for n writes and returns them.
func (s screen) wrote(n int) []string {
	s.t.Helper()
	s.wait("writes", func() bool { return len(s.net.Writes()) >= n })
	return s.net.Writes()
}

func (s screen) same(got []string, want ...string) {
	s.t.Helper()
	if !slices.Equal(got, want) {
		s.t.Errorf("wrote\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// secretFree fails when the key shows anywhere in the window.
func (s screen) secretFree(key string) {
	s.t.Helper()
	for _, text := range s.Texts() {
		if strings.Contains(text, key) {
			s.t.Errorf("the key shows in %q", text)
		}
	}
	for _, n := range s.AccessAll() {
		if strings.Contains(n.Name, key) || strings.Contains(n.Value, key) {
			s.t.Errorf("the key shows in %+v", n)
		}
	}
}

func TestDataAndKey(t *testing.T) {
	s := open(t, stub.Options{})
	s.shows("sk-pro**************************Qx9f")
	s.shows("gpt-5.2-codex")
	s.secretFree(password)

	s.press(tr("copyProviderApiKey"))
	s.shows(tr("providerApiKeyCopied"))
	if got := s.Clipboard(); got != password {
		t.Errorf("copied %q", got)
	}
	s.secretFree(password)

	s.press(tr("revealProviderApiKey"))
	s.shows(password)
	// The field shows it; its tooltip does not.
	if r, ok := s.Find(password); ok {
		s.MoveTo(r.Center())
		s.Advance(2 * time.Second)
		shown := 0
		for _, text := range s.Texts() {
			shown += strings.Count(text, password)
		}
		if shown != 1 {
			t.Errorf("the key shows %d times: %q", shown, s.Texts())
		}
		s.MoveTo(ui.Point{})
	} else {
		t.Errorf("no key text: %q", s.Texts())
	}
	s.press(tr("hideProviderApiKey"))
	s.gone(password)

	// Another provider does not take the revealed key with it.
	s.press(tr("revealProviderApiKey"))
	s.shows(password)
	s.row("DeepSeek")
	s.shows("deepseek-reasoner")
	s.secretFree(password)

	s.press(tr("copyProviderModelName", "name", "deepseek-reasoner"))
	s.shows(tr("providerModelNameCopied"))
	if got := s.Clipboard(); got != "deepseek-reasoner" {
		t.Errorf("copied %q", got)
	}
}

func TestSearch(t *testing.T) {
	s := open(t, stub.Options{})
	s.fill(tr("searchInferenceProviderResources"), "reasoner")
	s.wait("a filtered list", func() bool {
		_, deepseek := s.node("DeepSeek", ui.RoleListItem)
		_, openrouter := s.node("OpenRouter", ui.RoleListItem)
		return deepseek && !openrouter
	})
	s.shows(tr("noCodingAgentsMatch"))
	s.fill(tr("searchInferenceProviderResources"), "zzzzzzzz")
	s.shows(tr("noInferenceProvidersMatch"))
}

func TestLoading(t *testing.T) {
	// The stub holds the agents back too, so the page is put up once they are in.
	shown := ui.NewSignal(false)
	p := pagetest.Open(t, "/inference-providers", func(e *page.Env, r *ui.Route) {
		ui.Show(shown.Get, func() { inference.View(e, r) })
	}, stub.Options{Delay: 2 * time.Second, Page: "inference"}, nil)
	s := screen{Page: p, t: t}
	s.wait("agents", func() bool { return p.Env.Agents().Loaded })
	shown.Set(true)
	s.Advance(200 * time.Millisecond)
	for _, key := range []string{"noInferenceProviders", "createInferenceProvider", "errorBoundaryTitle"} {
		if s.HasText(tr(key)) {
			t.Errorf("%s while loading: %q", key, s.Texts())
		}
	}
	s.shows("sk-pro**************************Qx9f")
}

func TestEmpty(t *testing.T) {
	s := open(t, stub.Options{Empty: true})
	s.shows(tr("noInferenceProviders"))
	s.press(tr("createInferenceProvider"))
	s.shows(tr("providerPresetsTitle"))
}

func TestListFailure(t *testing.T) {
	s := open(t, stub.Options{Broken: "inference/providers"})
	s.shows(tr("errorBoundaryTitle"))
	if s.HasText(tr("noInferenceProviders")) {
		t.Errorf("a failure shows as empty: %q", s.Texts())
	}
	s.Stub.Set(stub.Options{Page: "inference"})
	s.press(tr("retry"))
	s.shows("sk-pro**************************Qx9f")
	s.gone(tr("errorBoundaryTitle"))
}

// fillNew fills the form of a new provider with what it needs.
func (s screen) fillNew(name string) {
	s.t.Helper()
	s.press(tr("createInferenceProvider"))
	s.fill(tr("providerDisplayName"), name)
	s.fill(tr("providerApiBaseUrl"), "https://api.acme.test/v1")
	s.fill(tr("providerApiKey"), "sk-typed-0123456789")
	s.scrollTo(tr("providerModelName"))
	s.fill(tr("providerModelName"), "acme-large")
	s.scrollTo(tr("create"))
}

func TestCreate(t *testing.T) {
	created := strings.Replace(stub.InferenceFixture("provider"), `"openai"`, `"acmeshendu"`, 1)
	s := open(t, stub.Options{}, stub.SubagentsRule{Method: http.MethodPost, Path: "/inference/providers", Status: 201, Body: created})
	s.press(tr("createInferenceProvider"))
	s.scrollTo(tr("create"))
	s.press(tr("create"))
	s.shows(tr("validationProviderModelsRequired"))
	for _, key := range []string{
		"validationProviderNameRequired", "validationProviderLatinNameRequired",
		"validationProviderApiBaseUrlRequired", "validationProviderApiKeyRequired",
	} {
		if !s.HasText(tr(key)) {
			t.Errorf("no %s: %q", key, s.Texts())
		}
	}
	if w := s.net.Writes(); len(w) != 0 {
		t.Fatalf("wrote %q", w)
	}
	s.press(tr("cancel"))

	s.fillNew("Acme 深度")
	s.secretFree("sk-typed-0123456789")
	s.press(tr("create"))
	s.same(s.wrote(1), `POST /inference/providers {"latin_name":"acmeshendu","display_name":"Acme 深度","format":"openai_responses",`+
		`"api_base_url":"https://api.acme.test/v1","preset":null,"api_key":"sk-typed-0123456789","models":["acme-large"]}`)
	s.shows(tr("inferenceProviderCreated"))
}

func TestCreateRejected(t *testing.T) {
	s := open(t, stub.Options{}, stub.SubagentsRule{
		Method: http.MethodPost, Path: "/inference/providers", Status: 409,
		Body: `{"error":"provider already exists: acme","code":"X"}`,
	})
	s.press(tr("createInferenceProvider"))
	s.fill(tr("providerDisplayName"), "OpenAI")
	// Already in the list: said before anything is sent.
	s.shows(tr("validationProviderLatinNameDuplicate", "providerId", "openai", "exampleId", "openaicustom"))
	s.press(tr("cancel"))

	s.fillNew("Acme")
	s.press(tr("create"))
	duplicate := tr("validationProviderLatinNameDuplicate", "providerId", "acme", "exampleId", "acmecustom")
	s.shows(duplicate)

	// A message that quotes the key is shown without it, and nothing typed is lost.
	s.net.Set(stub.SubagentsRule{
		Method: http.MethodPost, Path: "/inference/providers", Status: 400,
		Body: `{"error":"bad key sk-typed-0123456789","code":"X"}`,
	})
	s.fill(tr("providerLatinName"), "acmetwo")
	s.scrollTo(tr("create"))
	s.press(tr("create"))
	s.shows("bad key ••••")
	s.secretFree("sk-typed-0123456789")
	if got := s.value(tr("providerDisplayName")); got != "Acme" {
		t.Errorf("name %q", got)
	}
}

func TestPreset(t *testing.T) {
	s := open(t, stub.Options{})
	s.press(tr("createInferenceProvider"))
	s.press(tr("providerPresetsTitle"), ui.RolePopUpButton)
	s.press("DeepSeek", ui.RoleListItem)
	s.wait("the preset", func() bool { return s.value(tr("providerDisplayName")) == "DeepSeek" })
	if got := s.value(tr("providerLatinName")); got != "deepseek" {
		t.Errorf("latin name %q", got)
	}
	if got := s.value(tr("providerApiBaseUrl")); got != "https://api.deepseek.com/anthropic" {
		t.Errorf("base %q", got)
	}
	s.press(tr("providerGetApiKey"), ui.RoleLink)
	s.wait("the website", func() bool {
		return slices.Equal(s.OpenedURLs(), []string{"https://platform.deepseek.com/api_keys"})
	})
}

func TestFetchModels(t *testing.T) {
	s := open(t, stub.Options{})
	s.press(tr("editInferenceProvider"))
	s.scrollTo(tr("fetchProviderModels"))
	s.press(tr("fetchProviderModels"))
	// The preset has gpt-5-nano besides the three there are.
	s.shows(tr("fetchProviderModelsSuccess", "added", 1, "total", 4))
	s.shows(tr("selectedProviderModelsCount", "selected", 3, "total", 4))
}

// editAndSave opens the first provider's form and sends it.
func (s screen) editAndSave() {
	s.t.Helper()
	s.press(tr("editInferenceProvider"))
	s.fill(tr("providerDisplayName"), "OpenAI EU")
	s.scrollTo(tr("save"))
	s.press(tr("save"))
	s.shows(tr("confirmInferenceProviderAgentSyncTitle"))
}

const updated = `PUT /inference/providers/openai {"latin_name":null,"display_name":"OpenAI EU","format":"openai_responses",` +
	`"api_base_url":"https://api.openai.com/v1","api_key":null,"models":["gpt-5.2","gpt-5.2-codex","gpt-5-mini"]}`

func TestEditWithoutSync(t *testing.T) {
	s := open(t, stub.Options{})
	s.editAndSave()
	s.press(tr("saveWithoutAgentSync"))
	s.same(s.wrote(1), updated)
	s.shows(tr("inferenceProviderUpdated"))
	s.gone(tr("confirmInferenceProviderAgentSyncTitle"))
}

func TestEditAndSyncPartly(t *testing.T) {
	s := open(t, stub.Options{}, stub.SubagentsRule{
		Method: http.MethodPost, Path: "/codex/providers/openai-gateway/sync", Status: 500, Body: `{"error":"no","code":"X"}`,
	})
	s.editAndSave()
	s.press(tr("saveAndSyncAgentProviders"))
	// Only codex reads from this provider.
	s.same(s.wrote(2), "POST /inference/agents/codex/providers/openai-gateway/sync", updated)
	s.shows(tr("inferenceProviderAgentSyncPartialError", "count", 1, "total", 1))
}

func TestEditSyncTargetsFail(t *testing.T) {
	s := open(t, stub.Options{}, stub.SubagentsRule{
		Method: http.MethodGet, Path: "/agents/codex/state", Status: 400, Body: `{"error":"config.toml is not readable","code":"X"}`,
	})
	s.editAndSave()
	s.press(tr("saveAndSyncAgentProviders"))
	s.shows("config.toml is not readable")
	if w := s.net.Writes(); len(w) != 0 {
		t.Errorf("wrote %q", w)
	}
	if got := s.value(tr("providerDisplayName")); got != "OpenAI EU" {
		t.Errorf("name %q", got)
	}
}

func TestDelete(t *testing.T) {
	s := open(t, stub.Options{})
	s.press(tr("deleteInferenceProvider"))
	s.shows(tr("deleteInferenceProviderConfirm", "name", "OpenAI"))
	s.press(tr("cancel"))
	if w := s.net.Writes(); len(w) != 0 {
		t.Fatalf("wrote %q", w)
	}
	s.press(tr("deleteInferenceProvider"))
	s.press(tr("delete"))
	s.same(s.wrote(1), "DELETE /inference/providers/openai")
	s.shows(tr("inferenceProviderDeleted"))
}

func TestClaude(t *testing.T) {
	s := open(t, stub.Options{}, stub.SubagentsRule{Method: http.MethodPost, Path: "/sync", Hold: true})
	s.row("Claude Code")
	s.shows(tr("claudeOfficialDescription"))
	s.press(tr("syncClaudeProvider"))
	s.wrote(1)
	// A second press while the first runs sends nothing.
	s.press(tr("syncClaudeProvider"))
	s.net.Release()
	s.shows(tr("claudeProviderSynced"))
	s.press(tr("enable")) // the last of them: the long gateway's
	s.shows(tr("claudeProviderUpdated"))
	s.press(tr("deleteClaudeProvider"))
	s.press(tr("delete"))
	s.shows(tr("claudeProviderDeleted"))
	s.same(s.wrote(3),
		"DELETE /inference/agents/claude/providers/long-gateway",
		"POST /inference/agents/claude/providers/long-gateway/sync",
		`PUT /inference/agents/claude/providers/long-gateway {"name":null,"api_key":null}`)
}

func TestClaudeOfficialAndAdd(t *testing.T) {
	s := open(t, stub.Options{})
	s.row("Claude Code")
	s.shows(tr("claudeOfficialDescription"))
	// The official row's button comes first; the last "enable" is another's.
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == tr("enable") {
			s.ClickAt(n.Bounds.Center())
			break
		}
	}
	s.shows(tr("claudeProviderCleared"))
	s.press(tr("createClaudeProvider"))
	s.shows(tr("selectInferenceProvider"))
	s.press(tr("add"))
	s.shows(tr("claudeProviderUpdated"))
	s.same(s.wrote(2),
		"DELETE /inference/agents/claude/state",
		`POST /inference/agents/claude/providers {"inference_provider_id":"p-deepseek"}`)
}

func TestCodex(t *testing.T) {
	s := open(t, stub.Options{})
	s.row("Codex")
	s.shows(tr("codexLoginProviderInfo"))
	if n, ok := s.node(tr("codexProviderExternalTooltip"), ui.RoleButton); !ok || !n.Disabled {
		t.Errorf("an external provider can be deleted: %+v", n)
	}
	s.press(tr("syncCodexProvider"))
	s.shows(tr("codexProviderSynced"))
	s.press(tr("enable")) // the external one's
	s.shows(tr("codexProviderUpdated"))
	s.same(s.wrote(2),
		"POST /inference/agents/codex/providers/openai-gateway/sync",
		`PUT /inference/agents/codex/profiles/default/provider {"provider_id":"azure-manual"}`)
}

func TestCodexAddFails(t *testing.T) {
	s := open(t, stub.Options{}, stub.SubagentsRule{
		Method: http.MethodPost, Path: "/codex/providers", Status: 400, Body: `{"error":"config.toml is read only","code":"X"}`,
	})
	s.row("Codex")
	s.press(tr("createCodexProvider"))
	s.press(tr("add"))
	s.shows("config.toml is read only")
	s.press(tr("cancel"))
	s.press(tr("createCodexProvider"))
	if s.HasText("config.toml is read only") {
		t.Errorf("the error of the last dialog is back: %q", s.Texts())
	}
}

func TestOpenCode(t *testing.T) {
	s := open(t, stub.Options{})
	s.row("OpenCode")
	s.shows("OpenCode Zen")
	s.press(tr("editOpenCodeProvider")) // the last: the local one
	s.fill(tr("providerName"), "")
	s.press(tr("save"))
	s.shows(tr("validationProviderNameRequired"))
	s.fill(tr("providerName"), "Ollama")
	s.fill(tr("providerApiKey"), "sk-typed-0123456789")
	s.secretFree("sk-typed-0123456789")
	s.press(tr("save"))
	s.shows(tr("openCodeProviderUpdated"))
	s.same(s.wrote(1), `PUT /inference/agents/opencode/providers/local-ollama {"name":"Ollama","api_key":"sk-typed-0123456789"}`)

	// One that reads from an inference provider is edited there.
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == tr("editInferenceProvider") {
			s.ClickAt(n.Bounds.Center())
			break
		}
	}
	s.wait("the form", func() bool { return s.value(tr("providerDisplayName")) == "OpenRouter" })
}

func TestAgentPanelFailure(t *testing.T) {
	for agent, broken := range map[string]string{
		"Claude Code": "inference/agents/claude/state",
		"Codex":       "inference/agents/codex/state",
		"OpenCode":    "inference/agents/opencode/providers",
	} {
		s := open(t, stub.Options{Broken: broken})
		s.row(agent)
		s.shows(tr("errorBoundaryTitle"))
		for _, key := range []string{"claudeOfficial", "codexLoginProviderInfo", "noOpenCodeProviders"} {
			if s.HasText(tr(key)) {
				t.Errorf("%s: a failure shows as %s: %q", agent, key, s.Texts())
			}
		}
		s.Stub.Set(stub.Options{Page: "inference"})
		s.press(tr("retry"))
		s.gone(tr("errorBoundaryTitle"))
	}
}

func TestShowConfigFolder(t *testing.T) {
	var mu sync.Mutex
	var shown string
	defer inference.SetReveal(func(path string) error {
		mu.Lock()
		defer mu.Unlock()
		shown = path
		return errors.New("no such file")
	})()
	s := open(t, stub.Options{})
	s.row("Codex")
	s.press(tr("showConfigFolder"))
	s.shows("no such file")
	mu.Lock()
	defer mu.Unlock()
	if !strings.HasSuffix(shown, "/.codex/config.toml") && !strings.HasSuffix(shown, `\.codex\config.toml`) {
		t.Errorf("revealed %q", shown)
	}
}

func TestAgentDelete(t *testing.T) {
	for _, c := range []struct{ agent, label, confirm, name, id, path, done, read string }{
		{"Codex", "deleteCodexProvider", "deleteCodexProviderConfirm", "openai-gateway", "codex", "openai-gateway", "codexProviderDeleted", "/inference/agents/codex/state"},
		{"OpenCode", "deleteOpenCodeProvider", "deleteOpenCodeProviderConfirm", "本機 Ollama（實驗機）", "opencode", "local-ollama", "openCodeProviderDeleted", "/inference/agents/opencode/providers"},
	} {
		s := open(t, stub.Options{})
		s.row(c.agent)
		s.press(tr(c.label)) // the last row's
		s.shows(tr(c.confirm, "name", c.name))
		s.press(tr("cancel"))
		if w := s.net.Writes(); len(w) != 0 {
			t.Fatalf("wrote %q", w)
		}
		s.press(tr(c.label))
		before := s.reads.count(c.read)
		s.press(tr("delete"))
		s.same(s.wrote(1), "DELETE /inference/agents/"+c.id+"/providers/"+c.path)
		s.shows(tr(c.done))
		s.reread(c.read, before)
		s.gone(tr(c.confirm, "name", c.name))
	}
}

func TestAgentAdd(t *testing.T) {
	for _, c := range []struct{ agent, label, id, done, read string }{
		{"Codex", "createCodexProvider", "codex", "codexProviderUpdated", "/inference/agents/codex/state"},
		{"OpenCode", "createOpenCodeProvider", "opencode", "openCodeProviderCreated", "/inference/agents/opencode/providers"},
	} {
		s := open(t, stub.Options{})
		s.row(c.agent)
		s.press(tr(c.label))
		open := func() bool { _, ok := s.node(tr(c.label), ui.RoleDialog); return ok }
		s.wait("the dialog", open)
		before := s.reads.count(c.read)
		s.press(tr("add"))
		s.same(s.wrote(1), "POST /inference/agents/"+c.id+`/providers {"inference_provider_id":"p-openai"}`)
		s.shows(tr(c.done))
		s.reread(c.read, before)
		s.wait("no dialog", func() bool { return !open() })
	}
}

func TestOpenCodeSync(t *testing.T) {
	s := open(t, stub.Options{})
	s.row("OpenCode")
	s.shows("OpenCode Zen")
	before := s.reads.count("/inference/agents/opencode/providers")
	s.press(tr("syncOpenCodeProvider"))
	s.same(s.wrote(1), "POST /inference/agents/opencode/providers/openrouter/sync")
	s.shows(tr("openCodeProviderSynced"))
	s.reread("/inference/agents/opencode/providers", before)
}

func TestCodexOfficial(t *testing.T) {
	s := open(t, stub.Options{})
	s.row("Codex")
	s.shows(tr("codexLoginProviderInfo"))
	// The official row's button comes first.
	for _, n := range s.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == tr("enable") {
			s.ClickAt(n.Bounds.Center())
			break
		}
	}
	s.same(s.wrote(1), "DELETE /inference/agents/codex/state")
	s.shows(tr("codexProviderCleared"))
}

// saveModels sends the form without the sync and tells the models it sent.
func (s screen) saveModels(models string) {
	s.t.Helper()
	s.scrollTo(tr("save"))
	s.press(tr("save"))
	s.press(tr("saveWithoutAgentSync"))
	s.same(s.wrote(1), `PUT /inference/providers/openai {"latin_name":null,"display_name":"OpenAI","format":"openai_responses",`+
		`"api_base_url":"https://api.openai.com/v1","api_key":null,"models":[`+models+`]}`)
}

// editModels opens the first provider's form at its three models.
func editModels(t *testing.T) screen {
	t.Helper()
	s := open(t, stub.Options{})
	s.press(tr("editInferenceProvider"))
	s.scrollTo(tr("save"))
	return s
}

func TestModelAdd(t *testing.T) {
	s := editModels(t)
	s.scrollUpTo(tr("addProviderModel"))
	s.press(tr("addProviderModel"))
	s.scrollTo(tr("save"))
	s.fill(tr("providerModelName"), "gpt-new") // the last field: the new row's
	s.saveModels(`"gpt-5.2","gpt-5.2-codex","gpt-5-mini","gpt-new"`)
}

func TestModelRemove(t *testing.T) {
	s := editModels(t)
	s.press(tr("remove")) // the last row's
	s.saveModels(`"gpt-5.2","gpt-5.2-codex"`)
}

func TestModelsDeleteSelected(t *testing.T) {
	s := editModels(t)
	box := func(name string) {
		t.Helper()
		s.press(name, ui.RoleCheckBox)
	}
	s.scrollUpTo(tr("addProviderModel"))
	box(tr("deselectAllProviderModels"))
	s.shows(tr("selectedProviderModelsCount", "selected", 0, "total", 3))
	box(tr("selectAllProviderModels"))
	s.shows(tr("selectedProviderModelsCount", "selected", 3, "total", 3))
	box(tr("selectProviderModel", "name", "gpt-5.2"))
	s.press(tr("deleteSelectedProviderModels", "count", 2))
	s.shows(tr("confirmDeleteProviderModelsBody", "count", 2))
	s.press(tr("delete"))
	s.shows(tr("selectedProviderModelsCount", "selected", 0, "total", 1))
	box(tr("selectProviderModel", "name", "gpt-5.2"))
	s.saveModels(`"gpt-5.2"`)
}

func TestRefresh(t *testing.T) {
	s := open(t, stub.Options{})
	for _, c := range []struct{ row, label, read string }{
		{"", "refreshInferenceProviders", "/inference/providers"},
		{"Claude Code", "refreshClaudeProviders", "/inference/agents/claude/state"},
		{"Codex", "refreshCodexProviders", "/inference/agents/codex/state"},
		{"OpenCode", "refreshOpenCodeProviders", "/inference/agents/opencode/providers"},
	} {
		if c.row != "" {
			s.row(c.row)
		}
		s.Settle(t)
		before := s.reads.count(c.read)
		s.press(tr(c.label))
		s.reread(c.read, before)
	}
}

func TestSearchRanksAsFuse(t *testing.T) {
	s := open(t, stub.Options{})
	names := func() (out []string) {
		for _, n := range s.AccessAll() {
			if n.Role == ui.RoleListItem && n.Bounds.W > 0 {
				out = append(out, n.Name)
			}
		}
		return out
	}
	long := "公司內部測試閘道（深圳研發中心）— Ünïcode Gateway shared by the whole platform team"
	// The orders Fuse 7.5 gives these recordings.
	for query, want := range map[string][]string{
		"api":       {"OpenRouter", "OpenAI", "DeepSeek", long},
		"open":      {"OpenRouter", "OpenAI"},
		"anthropic": {"DeepSeek", long, "OpenRouter"},
	} {
		s.fill(tr("searchInferenceProviderResources"), query)
		s.wait(query, func() bool {
			got := slices.DeleteFunc(names(), func(n string) bool { return n == "OpenCode" })
			return slices.Equal(got, want)
		})
	}
}

func TestLatinSuggestion(t *testing.T) {
	for in, want := range map[string]string{
		// pinyin-pro reads these by the word, not character by character.
		"银行": "yinhang", "重庆": "chongqing", "音乐网关": "yinyuewangguan", "好了": "haole", "了不起": "liaobuqi", "々了": "tongliao",
		"深度求索": "shenduqiusuo", "智谱": "zhipu", "月之暗面": "yuezhianmian", "Acme 2 Cloud!": "acmecloud",
		"Ünïcode Gateway": "ncodegateway", "302ai": "ai",
	} {
		if got := inference.LatinSuggestion(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
