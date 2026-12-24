package inference_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func TestFormKeyReveal(t *testing.T) {
	const key = "sk-typed-0123456789"
	for _, form := range []string{"createInferenceProvider", "editInferenceProvider"} {
		s := open(t, stub.Options{})
		s.press(tr(form)) //keys: createInferenceProvider editInferenceProvider
		s.fill(tr("providerApiKey"), key)
		s.secretFree(key)
		s.press(tr("revealProviderApiKey"))
		if !s.HasText(key) {
			t.Errorf("%s: the revealed key does not show: %q", form, s.Texts())
		}
		s.press(tr("hideProviderApiKey"))
		s.secretFree(key)
		if _, ok := s.node(tr("revealProviderApiKey"), ui.RoleButton); !ok {
			t.Errorf("%s: the button does not offer to reveal again", form)
		}
	}
}

func TestSyncPromptLeft(t *testing.T) {
	for _, way := range []string{"cancel", "menu.close"} {
		s := open(t, stub.Options{})
		s.editAndSave()
		s.press(tr(way)) //keys: cancel menu.close
		s.gone(tr("confirmInferenceProviderAgentSyncTitle"))
		if w := s.net.Writes(); len(w) != 0 {
			t.Errorf("%s wrote %q", way, w)
		}
		// The form is still there with what was typed, and can be sent again.
		if got := s.value(tr("providerDisplayName")); got != "OpenAI EU" {
			t.Errorf("%s: name %q", way, got)
		}
		s.press(tr("save"))
		s.shows(tr("confirmInferenceProviderAgentSyncTitle"))
	}
}

func TestSyncPromptStaysWhileSaving(t *testing.T) {
	s := open(t, stub.Options{}, stub.SubagentsRule{Method: http.MethodPut, Path: "/inference/providers/", Hold: true})
	s.editAndSave()
	s.press(tr("saveWithoutAgentSync"))
	s.wrote(1)
	s.press(tr("menu.close"))
	s.shows(tr("confirmInferenceProviderAgentSyncTitle"))
	s.net.Release()
	s.shows(tr("inferenceProviderUpdated"))
	s.gone(tr("confirmInferenceProviderAgentSyncTitle"))
}

func TestOpenCodeEmptyAdd(t *testing.T) {
	s := open(t, stub.Options{Empty: true})
	s.row("OpenCode")
	s.shows(tr("noOpenCodeProviders"))
	s.press(tr("createOpenCodeProvider")) // the last: the empty list's, not the header's
	s.shows(tr("noInferenceProvidersForOpenCode"))
	if n, ok := s.node(tr("add"), ui.RoleButton); !ok || !n.Disabled {
		t.Errorf("there is nothing to add, and the button is %+v", n)
	}
	s.press(tr("cancel"))
	s.gone(tr("noInferenceProvidersForOpenCode"))
}

func TestFormatChangeWarns(t *testing.T) {
	s := open(t, stub.Options{})
	s.press(tr("createInferenceProvider"))
	format := func(key string) {
		t.Helper()
		s.press(tr("providerFormat"), ui.RolePopUpButton)
		s.press(tr(key), ui.RoleListItem) //keys: inferenceFormatAnthropic inferenceFormatOpenAiCompletions
		s.Advance(200 * time.Millisecond)
	}
	quiet := func(when string) {
		t.Helper()
		if s.HasText(tr("providerPresetFormatChanged")) {
			t.Errorf("a warning %s: %q", when, s.Texts())
		}
	}
	format("inferenceFormatOpenAiCompletions")
	quiet("without a preset")
	s.press(tr("providerPresetsTitle"), ui.RolePopUpButton)
	s.press("DeepSeek", ui.RoleListItem)
	s.shows(tr("inferenceFormatAnthropic"))
	quiet("for the preset's own format")
	format("inferenceFormatOpenAiCompletions")
	s.shows(tr("providerPresetFormatChanged"))
}

func TestFormCancel(t *testing.T) {
	s := open(t, stub.Options{})
	s.press(tr("editInferenceProvider"))
	s.fill(tr("providerDisplayName"), "OpenAI EU")
	s.press(tr("cancel"))
	s.shows("sk-pro**************************Qx9f")
	if w := s.net.Writes(); len(w) != 0 {
		t.Errorf("wrote %q", w)
	}
}

func TestEnterSubmits(t *testing.T) {
	s := open(t, stub.Options{})
	s.press(tr("editInferenceProvider"))
	// In the models' search field it searches.
	s.scrollTo(tr("searchProviderModels"))
	s.fill(tr("searchProviderModels"), "codex")
	s.Key(0, ui.KeyEnter)
	s.Advance(500 * time.Millisecond)
	if s.HasText(tr("confirmInferenceProviderAgentSyncTitle")) {
		t.Fatalf("a search sent the form: %q", s.Texts())
	}
	s.scrollUpTo(tr("revealProviderApiKey"))
	s.fill(tr("providerApiKey"), "sk-typed-0123456789")
	s.Key(0, ui.KeyEnter)
	s.shows(tr("confirmInferenceProviderAgentSyncTitle"))

	s = open(t, stub.Options{})
	s.row("OpenCode")
	s.shows("OpenCode Zen")
	s.press(tr("editOpenCodeProvider"))
	s.fill(tr("providerName"), "Ollama")
	s.Key(0, ui.KeyEnter)
	s.same(s.wrote(1), `PUT /inference/agents/opencode/providers/local-ollama {"name":"Ollama","api_key":null}`)
}

func TestModelSearchAndUnique(t *testing.T) {
	s := editModels(t)
	names := func() (out []string) {
		for _, n := range s.AccessAll() {
			if n.Role == ui.RoleTextField && n.Name == tr("providerModelName") {
				out = append(out, n.Value)
			}
		}
		return out
	}
	s.fill(tr("searchProviderModels"), "CODEX")
	if got := names(); !slices.Equal(got, []string{"gpt-5.2-codex"}) {
		t.Errorf("found %q", got)
	}
	s.fill(tr("searchProviderModels"), "zzzz")
	s.shows(tr("noProviderModelsMatch"))
	s.fill(tr("searchProviderModels"), "")
	s.scrollTo(tr("save"))
	s.fill(tr("providerModelName"), "GPT-5.2") // the last one, now as the first
	s.scrollTo(tr("save"))
	s.press(tr("save"))
	s.shows(tr("validationProviderModelNameUnique"))
	if s.HasText(tr("confirmInferenceProviderAgentSyncTitle")) {
		t.Error("the form was sent")
	}
}

func TestBlankModelUnticked(t *testing.T) {
	s := open(t, stub.Options{})
	s.press(tr("createInferenceProvider"))
	s.scrollTo(tr("providerModelName"))
	s.shows(tr("selectedProviderModelsCount", "selected", 0, "total", 0))
	s.press(tr("selectProviderModel", "name", tr("providerModelName")), ui.RoleCheckBox)
	s.shows(tr("selectedProviderModelsCount", "selected", 0, "total", 1))
}
