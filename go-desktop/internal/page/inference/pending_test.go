package inference_test

import (
	"net/http"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// staysPut presses a button whose request is held back, and wants it to keep
// its place and width, to read disabled and to send nothing more.
func (s screen) staysPut(name string, labelled bool, writes int) {
	s.t.Helper()
	before, _ := s.node(name, ui.RoleButton)
	s.press(name)
	s.wrote(writes)
	after, ok := s.node(name, ui.RoleButton)
	if !ok || after.Bounds != before.Bounds || !after.Disabled {
		s.t.Errorf("%q was %+v and is %+v", name, before, after)
	}
	if labelled && !s.HasText(name) {
		s.t.Errorf("%q lost its label: %q", name, s.Texts())
	}
	if _, busy := s.AccessNamed("Loading"); busy {
		s.t.Errorf("%q shows a spinner", name)
	}
	s.press(name)
	if w := s.net.Writes(); len(w) != writes {
		s.t.Errorf("pressing %q again wrote %q", name, w)
	}
}

func TestPendingKeepsLabel(t *testing.T) {
	hold := func(method, path string) stub.SubagentsRule {
		return stub.SubagentsRule{Method: method, Path: path, Hold: true}
	}
	t.Run("create", func(t *testing.T) {
		s := open(t, stub.Options{}, hold(http.MethodPost, "/inference/providers"))
		s.fillNew("Acme")
		s.staysPut(tr("create"), true, 1)
	})
	t.Run("save and sync", func(t *testing.T) {
		s := open(t, stub.Options{}, hold(http.MethodPut, "/inference/providers/"))
		s.editAndSave()
		s.staysPut(tr("saveAndSyncAgentProviders"), true, 1)
	})
	t.Run("delete", func(t *testing.T) {
		s := open(t, stub.Options{}, hold(http.MethodDelete, "/inference/providers/"))
		s.press(tr("deleteInferenceProvider"))
		s.staysPut(tr("delete"), true, 1)
		// As in React, the dialog can be left while the server works.
		s.press(tr("cancel"))
		s.gone(tr("deleteInferenceProviderConfirm", "name", "OpenAI"))
	})
	t.Run("agent add", func(t *testing.T) {
		s := open(t, stub.Options{}, hold(http.MethodPost, "/codex/providers"))
		s.row("Codex")
		s.press(tr("createCodexProvider"))
		s.staysPut(tr("add"), true, 1)
	})
	t.Run("agent delete", func(t *testing.T) {
		s := open(t, stub.Options{}, hold(http.MethodDelete, "/codex/providers/"))
		s.row("Codex")
		s.press(tr("deleteCodexProvider"))
		s.staysPut(tr("delete"), true, 1)
	})
	t.Run("agent sync", func(t *testing.T) {
		s := open(t, stub.Options{}, hold(http.MethodPost, "/sync"))
		s.row("OpenCode")
		s.shows("OpenCode Zen")
		s.staysPut(tr("syncOpenCodeProvider"), false, 1)
	})
}
