package onboarding

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The places driver.js gives the arrow.
func TestArrowPointsAtTheTarget(t *testing.T) {
	popover := ui.Rect{X: 100, Y: 100, W: 350, H: 150}
	for name, c := range map[string]struct {
		target ui.Rect
		side   ui.Side
		align  int
		want   ui.Rect
	}{
		"beside a small target":      {ui.Rect{X: 20, Y: 220, W: 60, H: 20}, ui.SideRight, center, ui.Rect{X: 90, Y: 225, W: 10, H: 10}},
		"over the popover's end":     {ui.Rect{X: 20, Y: 240, W: 60, H: 40}, ui.SideRight, center, ui.Rect{X: 90, Y: 225, W: 10, H: 10}},
		"target longer than popover": {ui.Rect{X: 460, Y: 0, W: 60, H: 800}, ui.SideLeft, start, ui.Rect{X: 450, Y: 115, W: 10, H: 10}},
		"under a target":             {ui.Rect{X: 300, Y: 60, W: 40, H: 30}, ui.SideBottom, end, ui.Rect{X: 315, Y: 90, W: 10, H: 10}},
	} {
		if got := arrow(popover, c.target, c.side, c.align); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
