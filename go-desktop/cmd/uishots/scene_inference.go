package main

// The inference providers page. A scene that needs a request refused or held
// back sets the rules of net, which stands between every client and the stub.

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/app"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/store"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func init() {
	const at = "/inference-providers"
	const long = "公司內部測試閘道（深圳研發中心）— Ünïcode Gateway shared by the whole platform team"
	tr := i18n.Load("zh-Hant")
	var net *stub.SubagentsNet
	var install sync.Once

	seed := func(rules ...stub.SubagentsRule) func(*store.Store) error {
		return func(*store.Store) error {
			install.Do(func() {
				net = stub.NewSubagentsNet(http.DefaultTransport)
				http.DefaultTransport = net
			})
			net.Set(rules...)
			return nil
		}
	}
	refuse := func(method, path, why string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Status: 400, Body: `{"error":"` + why + `","code":"INTERNAL"}`}
	}
	hold := func(method, path string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Hold: true}
	}

	type step func(tt *ui.Tester) error
	// node is the last one of name with role: a dialog's over the page's.
	node := func(tt *ui.Tester, name string, role ui.AccessRole) (found ui.AccessInfo, err error) {
		err = fmt.Errorf("no %v %q in %q", role, name, tt.Texts())
		for _, n := range tt.AccessAll() {
			if n.Role == role && n.Name == name && n.Bounds.W > 0 {
				found, err = n, nil
			}
		}
		return found, err
	}
	click := func(name string, role ui.AccessRole) step {
		return func(tt *ui.Tester) error {
			n, err := node(tt, name, role)
			// A panel just opened reads what its buttons act on.
			for i := 0; err != nil && i < 500; i++ {
				time.Sleep(10 * time.Millisecond)
				tt.Advance(50 * time.Millisecond)
				n, err = node(tt, name, role)
			}
			if err == nil {
				tt.ClickAt(n.Bounds.Center())
				tt.Advance(500 * time.Millisecond)
			}
			return err
		}
	}
	press := func(key string) step {
		return func(tt *ui.Tester) error { return click(tr.T(key), ui.RoleButton)(tt) } //keys: createInferenceProvider editInferenceProvider deleteInferenceProvider create save saveAndSyncAgentProviders createClaudeProvider createCodexProvider createOpenCodeProvider editOpenCodeProvider deleteClaudeProvider deleteCodexProvider deleteOpenCodeProvider syncOpenCodeProvider enable delete add revealProviderApiKey
	}
	row := func(name string) step { return click(name, ui.RoleListItem) }
	// bottom scrolls the right side to its end.
	bottom := func(tt *ui.Tester) error {
		for range 20 {
			tt.Scroll(ui.Point{X: 760, Y: 400}, 0, 400)
			tt.Advance(100 * time.Millisecond)
		}
		return nil
	}
	fill := func(key, text string) step {
		return func(tt *ui.Tester) error {
			if err := click(tr.T(key), ui.RoleTextField)(tt); err != nil { //keys: providerDisplayName providerLatinName providerApiBaseUrl providerApiKey providerModelName
				return err
			}
			mod := ui.Ctrl
			if runtime.GOOS == "darwin" {
				mod = ui.Super
			}
			tt.Key(mod, ui.KeyA)
			tt.Type(text)
			tt.Advance(200 * time.Millisecond)
			return nil
		}
	}
	// shows waits for an answer to reach the screen.
	shows := func(text string) step {
		return func(tt *ui.Tester) error {
			for range 800 {
				tt.Advance(50 * time.Millisecond)
				if tt.HasText(text) {
					return nil
				}
				time.Sleep(10 * time.Millisecond)
			}
			return fmt.Errorf("no %q in %q", text, tt.Texts())
		}
	}

	add := func(name string, o stub.Options, prefs func(*store.Store) error, loading bool, steps ...step) {
		sc := scene{name: "inference-" + name, at: at, stub: o, prefs: prefs, loading: loading}
		if len(steps) > 0 {
			sc.act = func(_ *app.Model, tt *ui.Tester) error {
				for i, do := range steps {
					if err := do(tt); err != nil {
						return fmt.Errorf("step %d: %w", i, err)
					}
				}
				return nil
			}
		}
		scenes = append(scenes, sc)
	}
	ok := stub.Options{}
	plain := func(name string, steps ...step) { add(name, ok, seed(), false, steps...) }

	plain("data")
	// A Delay would hold the agents too, which this page records itself.
	add("loading", ok, seed(hold("GET", "/inference/")), true)
	add("empty", stub.Options{Empty: true}, seed(), false)
	add("list-error", stub.Options{Broken: "inference/providers"}, seed(), false)
	plain("long", row(long))
	plain("chips", row("OpenRouter"))
	plain("delete", press("deleteInferenceProvider"))

	plain("create", press("createInferenceProvider"))
	plain("create-invalid", press("createInferenceProvider"), bottom, press("create"), bottom)
	plain("create-invalid-top", press("createInferenceProvider"), bottom, press("create"),
		func(tt *ui.Tester) error {
			for range 20 {
				tt.Scroll(ui.Point{X: 760, Y: 400}, 0, -400)
				tt.Advance(100 * time.Millisecond)
			}
			return nil
		})
	plain("presets", press("createInferenceProvider"), click(tr.T("providerPresetsTitle"), ui.RolePopUpButton))
	plain("formats", press("createInferenceProvider"), click(tr.T("providerFormat"), ui.RolePopUpButton))
	filled := []step{
		press("createInferenceProvider"), fill("providerDisplayName", "Acme"),
		fill("providerApiBaseUrl", "https://api.acme.test/v1"), fill("providerApiKey", "sk-typed-0123456789"),
		bottom, fill("providerModelName", "acme-large"), bottom, press("create"),
	}
	add("create-pending", ok, seed(hold("POST", "/inference/providers")), false, filled...)
	add("create-failed", ok, seed(refuse("POST", "/inference/providers", "keyring is locked")), false,
		append(append([]step{}, filled...), shows("keyring is locked"))...)

	plain("edit", press("editInferenceProvider"))
	plain("edit-models", row("OpenRouter"), press("editInferenceProvider"), bottom)
	// Every model starts ticked.
	plain("edit-models-delete", row("OpenRouter"), press("editInferenceProvider"), bottom,
		click(tr.T("deleteSelectedProviderModels", "count", 5), ui.RoleButton))
	prompt := []step{press("editInferenceProvider"), bottom, press("save")}
	plain("sync-prompt", prompt...)
	sync_ := append(append([]step{}, prompt...), press("saveAndSyncAgentProviders"))
	add("sync-pending", ok, seed(hold("PUT", "/inference/providers/")), false, sync_...)
	add("sync-partial", ok, seed(refuse("POST", "/sync", "config.toml is read only")), false,
		append(append([]step{}, sync_...), shows(strings.TrimSpace(tr.T("inferenceProviderAgentSyncPartialError", "count", 1, "total", 1))))...)

	plain("claude", row("Claude Code"))
	plain("codex", row("Codex"))
	plain("opencode", row("OpenCode"))
	add("opencode-empty", stub.Options{Empty: true}, seed(), false, row("OpenCode"))
	add("claude-error", stub.Options{Broken: "inference/agents/claude/state"}, seed(), false, row("Claude Code"),
		shows(tr.T("errorBoundaryTitle")))
	plain("claude-add", row("Claude Code"), press("createClaudeProvider"))
	add("codex-add-failed", ok, seed(refuse("POST", "/codex/providers", "config.toml is read only")), false,
		row("Codex"), press("createCodexProvider"), press("add"), shows("config.toml is read only"))
	plain("opencode-edit", row("OpenCode"), press("editOpenCodeProvider"))
	add("opencode-add-none", stub.Options{Empty: true}, seed(), false, row("OpenCode"), press("createOpenCodeProvider"))
	add("claude-loading", ok, seed(hold("GET", "/agents/claude/state")), false, row("Claude Code"))
	plain("claude-delete", row("Claude Code"), press("deleteClaudeProvider"))
	plain("codex-delete", row("Codex"), press("deleteCodexProvider"))
	plain("opencode-delete", row("OpenCode"), press("deleteOpenCodeProvider"))
	add("delete-pending", ok, seed(hold("DELETE", "/inference/providers/")), false, press("deleteInferenceProvider"), press("delete"))
	add("codex-delete-pending", ok, seed(hold("DELETE", "/codex/providers/")), false,
		row("Codex"), press("deleteCodexProvider"), press("delete"))
	add("key-pending", ok, seed(hold("GET", "/password")), false, press("revealProviderApiKey"))
	add("opencode-sync-pending", ok, seed(hold("POST", "/sync")), false, row("OpenCode"), press("syncOpenCodeProvider"))
	add("claude-enable-pending", ok, seed(hold("PUT", "/claude/providers/")), false, row("Claude Code"), press("enable"))
}
