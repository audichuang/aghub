package kit

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The ring of a title the keyboard is on shows: a card clips one drawn outside
// the title.
func TestTitlesShowTheFocusRing(t *testing.T) {
	for name, view := range map[string]func(){
		"Accordion": func() { Accordion("title", "", ui.NewSignal(false), nil) },
		"QuietAccordion": func() {
			QuietAccordion([]FoldItem{{Title: "title", Open: ui.NewSignal(false), Body: func() {}}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			tt := newTester(t, on(view))
			before := tt.Image()
			tt.Key(0, ui.KeyTab)
			if !tt.Focused("title") {
				t.Fatal("the keyboard is not on the title")
			}
			if slices.Equal(before.Pix, tt.Image().Pix) {
				t.Error("nothing shows where the keyboard is")
			}
		})
	}
}
