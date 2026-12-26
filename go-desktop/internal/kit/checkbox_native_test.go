package kit

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCheckboxNative(t *testing.T) {
	on := ui.NewSignal(false)
	tt := newTester(t, func() { CheckboxNative(on, "Cursor / OpenCode", "Shared directory") })
	for _, text := range []string{"Cursor / OpenCode", "Shared directory"} {
		want := !on.Peek()
		if err := tt.Click(text); err != nil {
			t.Fatal(err)
		}
		if on.Peek() != want {
			t.Errorf("a click on %q left it %v", text, on.Peek())
		}
	}
	info := tt.AccessAll()
	for _, el := range info {
		if el.Role == ui.RoleCheckBox && el.Name == "Cursor / OpenCode" {
			return
		}
	}
	t.Errorf("no check box of that name: %+v", info)
}
