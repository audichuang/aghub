package kit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A column narrower than the bar neither squeezes it nor moves it off center.
func TestFloatingBarKeepsItsWidth(t *testing.T) {
	bar := func(column float32) ui.Rect {
		tt := newTester(t, func() {
			ui.Row().Style(s.Width(800), s.Height(400), s.Justify(s.Center), s.Align(s.Stretch)).Children(func() {
				ui.Column().Style(s.Width(column)).Children(func() {
					FloatingBar(func() string { return "2/14" }, func() {
						Button(Secondary, ButtonSm, "", "Manage the agents", func() {})
						Button(Destructive, ButtonSm, "", "Delete what is selected", func() {})
					})
				})
			})
		})
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleToolbar {
				return a.Bounds
			}
		}
		t.Fatal("no bar")
		return ui.Rect{}
	}
	wide, narrow := bar(700), bar(200)
	if narrow.W != wide.W || narrow.X+narrow.W/2 != wide.X+wide.W/2 || narrow.H != wide.H {
		t.Errorf("in a narrow column %+v, in a wide one %+v", narrow, wide)
	}
}

// The folded details stand in a column of 448 in the middle of the card.
func TestErrorStateCentersDetails(t *testing.T) {
	tt := newTester(t, func() {
		ui.Column().Style(s.Width(800), s.Align(s.Stretch)).Children(func() {
			ErrorState(ErrorLabels{Title: "Broken", Retry: "Retry", Details: "Details"}, "boom", func() {})
		})
	})
	retry, ok1 := tt.AccessNamed("Retry")
	details, ok2 := tt.AccessNamed("Details")
	if !ok1 || !ok2 {
		t.Fatalf("buttons: %v %v", ok1, ok2)
	}
	if off := retry.Bounds.Center().X - details.Bounds.X - 224; off < -1 || off > 1 {
		t.Errorf("details at %v, the button's middle at %v", details.Bounds.X, retry.Bounds.Center().X)
	}
}
