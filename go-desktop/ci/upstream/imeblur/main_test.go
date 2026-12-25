package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Pins what the finding says, so that an update of MyGo that changes it is seen.
func TestLeavingCommitsThePreedit(t *testing.T) {
	first := ui.NewSignal("")
	tt := ui.NewTester(view(first, ui.NewSignal("")), 400, 200)
	defer tt.Close()
	if err := tt.Focus("first"); err != nil {
		t.Fatal(err)
	}
	tt.Compose("ni'hao", 6)
	if err := tt.Focus("second"); err != nil {
		t.Fatal(err)
	}
	if got := first.Peek(); got != "ni'hao" {
		t.Errorf("first holds %q: MyGo changed what leaving a composition does", got)
	}
}
