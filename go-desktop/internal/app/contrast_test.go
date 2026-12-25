package app

import (
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// A contrast theme switched on in Windows' settings must not rebuild the views:
// what is half typed in a form is kept only in them.
func TestContrastChangeKeepsInput(t *testing.T) {
	server := httptest.NewServer(stub.New(stub.Options{}))
	t.Cleanup(server.Close)
	m := newModel(t, server.URL+"/api/v1")
	tt := ui.NewTester(m.View, 1200, 800)
	t.Cleanup(tt.Close)
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	a := actions{Model: m, Tester: tt, t: t}
	add, ok := tt.AccessByRole(ui.RoleButton, "新增專案")
	if !ok {
		t.Fatalf("no add button: %q", tt.Texts())
	}
	tt.ClickAt(add.Bounds.Center())
	a.settle()
	a.fill("專案名稱", "half typed")
	for _, on := range []bool{true, false} {
		tt.SetPreferences(ui.Preferences{HighContrast: on})
		a.settle()
		if field, ok := tt.AccessByRole(ui.RoleTextField, "專案名稱"); !ok || field.Value != "half typed" {
			t.Fatalf("high contrast %v: the field holds %q (shown %v)", on, field.Value, ok)
		}
	}
}
