package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

// Coming back to the page, the cached list shows the detail at once; its
// dialogs must be the page's own.
func TestDeleteAfterComingBack(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	for _, at := range []string{"/mcp", "/skills"} {
		m.Navigate(at)
		if err := m.Settle(tt, nil); err != nil {
			t.Fatal(err)
		}
	}
	name := m.t.T("deleteSkill")
	for _, a := range tt.AccessAll() {
		if a.Name == name && a.Role == ui.RoleButton {
			tt.ClickAt(a.Bounds.Center())
		}
	}
	if err := m.Settle(tt, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.AccessNamed(m.t.T("cancel")); !ok {
		t.Fatalf("no dialog: %q", tt.Texts())
	}
}
