package kit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestToastWithActionStaysUntilUsed(t *testing.T) {
	relaunched := false
	tt := newTester(t, func() {
		c := ui.Current()
		Toasts("Close toast")
		Button(Primary, ButtonMd, "", "Install", func() {
			ShowToast(c, ToastOptions{
				Status: StatusSuccess, Title: "Installed", Description: "Restart to use it",
				Action: "Restart now", ActionVariant: Tertiary, Persist: true,
				OnAction: func() { relaunched = true },
			})
		})
	})
	focus(t, tt, "Install")
	press(tt, ui.KeyEnter)
	tt.Advance(time.Minute)
	for _, want := range []string{"Installed", "Restart to use it", "Restart now"} {
		if !tt.HasText(want) {
			t.Fatalf("after a minute %q is gone", want)
		}
	}
	if err := tt.Click("Restart now"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !relaunched || tt.HasText("Installed") {
		t.Errorf("action ran %v, toast still shown %v", relaunched, tt.HasText("Installed"))
	}
}

// The ones behind the front toast are cut to its height, or a long one would
// stick out above a short one.
func TestToastBehindTakesFrontHeight(t *testing.T) {
	tt := newTester(t, func() {
		c := ui.Current()
		Toasts("Close toast")
		Button(Primary, ButtonMd, "", "Long", func() {
			ShowToast(c, ToastOptions{Title: "Long", Description: "one\ntwo\nthree\nfour", Persist: true})
		})
		Button(Primary, ButtonMd, "", "Short", func() { ShowToast(c, ToastOptions{Title: "Short", Persist: true}) })
	})
	height := func(name string) float32 {
		n, ok := tt.AccessByRole(ui.RoleStatus, name)
		if !ok {
			t.Fatalf("no toast %q", name)
		}
		return n.Bounds.H
	}
	focus(t, tt, "Long")
	press(tt, ui.KeyEnter)
	tt.Advance(time.Second)
	alone := height("Long")
	focus(t, tt, "Short")
	press(tt, ui.KeyEnter)
	tt.Advance(time.Second)
	tt.Advance(time.Second)
	front, back := height("Short"), height("Long")
	if alone <= front {
		t.Fatalf("the long toast is %v high alone and the short one %v: nothing to cut", alone, front)
	}
	// Scaled by what being one back takes off.
	if back > front+1 {
		t.Errorf("the toast behind is %v high, the front one %v", back, front)
	}
}
