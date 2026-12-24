package inference_test

import (
	"net/http"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// refuse answers a request with a reason, one the client does not try again.
func refuse(method, path string) stub.SubagentsRule {
	return stub.SubagentsRule{Method: method, Path: path, Status: 400, Body: `{"error":"keyring is locked","code":"X"}`}
}

// retried presses the last retry once the server is well again.
func (s screen) retried() {
	s.t.Helper()
	s.net.Set()
	s.Stub.Set(stub.Options{Page: "inference"})
	s.press(tr("retry"))
}

func TestFailuresAreTold(t *testing.T) {
	t.Run("delete", func(t *testing.T) {
		s := open(t, stub.Options{}, refuse(http.MethodDelete, "/inference/providers/"))
		s.press(tr("deleteInferenceProvider"))
		s.press(tr("delete"))
		s.shows("keyring is locked")
		s.shows(tr("deleteInferenceProviderConfirm", "name", "OpenAI"))
	})
	for _, key := range []string{"revealProviderApiKey", "copyProviderApiKey"} {
		t.Run(key, func(t *testing.T) {
			s := open(t, stub.Options{}, refuse(http.MethodGet, "/password"))
			s.press(tr(key)) //keys: revealProviderApiKey copyProviderApiKey
			s.shows("keyring is locked")
		})
	}
	t.Run("claude add", func(t *testing.T) {
		s := open(t, stub.Options{}, refuse(http.MethodPost, "/claude/providers"))
		s.row("Claude Code")
		s.press(tr("createClaudeProvider"))
		s.press(tr("add"))
		s.shows("keyring is locked")
		if _, ok := s.node(tr("createClaudeProvider"), ui.RoleDialog); !ok {
			t.Error("the dialog is gone")
		}
	})
	for _, c := range []struct{ name, row, button, method, path string }{
		{"claude delete", "Claude Code", "deleteClaudeProvider", http.MethodDelete, "/claude/providers/"},
		{"claude sync", "Claude Code", "syncClaudeProvider", http.MethodPost, "/sync"},
		{"claude enable", "Claude Code", "enable", http.MethodPut, "/claude/providers/"},
		{"codex enable", "Codex", "enable", http.MethodPut, "/codex/profiles/"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := open(t, stub.Options{}, refuse(c.method, c.path))
			s.row(c.row)
			s.press(tr(c.button)) //keys: deleteClaudeProvider syncClaudeProvider enable
			if c.method == http.MethodDelete {
				s.press(tr("delete"))
			}
			s.shows("keyring is locked")
		})
	}
	t.Run("official", func(t *testing.T) {
		s := open(t, stub.Options{}, refuse(http.MethodDelete, "/codex/state"))
		s.row("Codex")
		s.shows(tr("codexLoginProviderInfo"))
		for _, n := range s.AccessAll() {
			if n.Role == ui.RoleButton && n.Name == tr("enable") {
				s.ClickAt(n.Bounds.Center())
				break
			}
		}
		s.shows("keyring is locked")
	})
}

func TestRetries(t *testing.T) {
	t.Run("list read again", func(t *testing.T) {
		s := open(t, stub.Options{})
		s.net.Set(refuse(http.MethodGet, "/inference/providers"))
		s.press(tr("refreshInferenceProviders"))
		s.shows("keyring is locked")
		s.shows("DeepSeek") // the last answer stays
		s.retried()
		s.gone("keyring is locked")
	})
	t.Run("panel read again", func(t *testing.T) {
		s := open(t, stub.Options{})
		s.row("Codex")
		s.shows(tr("codexLoginProviderInfo"))
		s.net.Set(refuse(http.MethodGet, "/codex/state"))
		s.press(tr("refreshCodexProviders"))
		s.shows("keyring is locked")
		s.shows(tr("codexLoginProviderInfo"))
		s.retried()
		s.gone("keyring is locked")
	})
	t.Run("presets", func(t *testing.T) {
		s := open(t, stub.Options{Broken: "inference/presets"})
		s.press(tr("createInferenceProvider"))
		s.shows(tr("errorBoundaryTitle"))
		s.retried()
		s.gone(tr("errorBoundaryTitle"))
	})
	t.Run("providers in the add dialog", func(t *testing.T) {
		s := open(t, stub.Options{Broken: "inference/providers"})
		s.row("OpenCode")
		s.press(tr("createOpenCodeProvider"))
		s.shows(tr("errorBoundaryTitle"))
		if s.HasText(tr("noInferenceProvidersForOpenCode")) {
			t.Errorf("a failure shows as none: %q", s.Texts())
		}
		s.retried()
		s.shows(tr("selectInferenceProvider"))
	})
	t.Run("agents", func(t *testing.T) {
		s := open(t, stub.Options{Broken: "agents"})
		s.shows(tr("errorBoundaryTitle"))
		if s.HasText(tr("noAgentsAvailable")) {
			t.Errorf("a failure shows as none: %q", s.Texts())
		}
		s.retried()
		s.shows("Codex")
		s.gone(tr("errorBoundaryTitle"))
	})
}

func TestAgentAddChosen(t *testing.T) {
	s := open(t, stub.Options{})
	s.row("OpenCode")
	s.press(tr("createOpenCodeProvider"))
	s.press(tr("selectInferenceProvider"), ui.RolePopUpButton)
	s.press("DeepSeek", ui.RoleListItem)
	s.press(tr("add"))
	s.same(s.wrote(1), `POST /inference/agents/opencode/providers {"inference_provider_id":"p-deepseek"}`)
}
