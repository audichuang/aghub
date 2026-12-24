package inference_test

import (
	"net/http"
	"testing"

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
		s.Advance(200 * 1e6)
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
