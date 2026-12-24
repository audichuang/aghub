package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/stub"
)

func TestSearchKeepsTheDetail(t *testing.T) {
	m, tt := open(t, stub.New(stub.Options{}))
	if err := tt.Focus("搜尋技能..."); err != nil {
		t.Fatal(err)
	}
	const banner = "此技能不在目前的搜尋結果中。"
	before := len(tt.Remakes())
	for _, step := range []struct {
		typed  string
		hidden bool
	}{{"p", false}, {"d", false}, {"zzz", true}} {
		tt.Type(step.typed)
		tt.Advance(time.Second)
		if tt.HasText(banner) != step.hidden {
			t.Errorf("%q: banner shown %v, want %v", m.Query(), !step.hidden, step.hidden)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if tt.HasText(banner) {
		t.Error("the banner outlived the search")
	}
	// The panel's own Dynamic reads no keystroke: only the banner is made anew.
	for _, r := range tt.Remakes()[before:] {
		if r.Cause == ui.RemakeRead && strings.Contains(r.At, "panel.go") {
			t.Errorf("%s made %d nodes anew while typing", r.At, r.Made)
		}
	}
}
