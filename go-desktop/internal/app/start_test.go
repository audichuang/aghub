package app

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// A server that cannot start says why, and is not empty lists.
func TestStartFailureIsShownAndRetried(t *testing.T) {
	server := httptest.NewServer(stub.New(stub.Options{}))
	t.Cleanup(server.Close)
	table := i18n.Load("zh-Hant")
	errs := []error{errors.New("binding failed: address in use"), errors.New("binding failed again")}
	var model *Model
	view := Start(table, func() (string, error) {
		if len(errs) > 0 {
			err := errs[0]
			errs = errs[1:]
			return "", err
		}
		return server.URL + "/api/v1", nil
	}, func(base string) *Model {
		model = newModel(t, base)
		return model
	})
	tt := ui.NewTester(view, 1200, 800)
	t.Cleanup(tt.Close)
	for _, want := range []string{"binding failed: address in use", "binding failed again"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q: %q", want, tt.Texts())
		}
		if err := tt.Click(table.T("connRetry")); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	tt.Frame()
	if model == nil {
		t.Fatalf("the app did not open: %q", tt.Texts())
	}
	if err := model.Settle(tt, nil); err != nil || !tt.HasText("anthropics/skills") {
		t.Fatal(err, tt.Texts())
	}
}
