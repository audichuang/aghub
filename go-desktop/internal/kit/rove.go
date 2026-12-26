package kit

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// roveHooks hear of the focus in a group of rove, either nil: focused each time
// an item takes it, moved only as the group's keys took it there. An element
// has one OnFocus, which rove uses.
type roveHooks struct{ focused, moved func(i int) }

// rove makes items one stop of Tab, as React Aria's composites are: Tab enters
// at items[entry] or at the one that had the focus last, the arrows move the
// focus without wrapping (ui.Element.FocusGroup wraps), and Home and End go to
// the ends. prev and next are the arrows that move.
func rove(items []ui.Element, entry int, prev, next []ui.Key, on roveHooks) {
	for i, el := range items {
		el.TabStop(i == entry)
		el.OnFocus(func(in bool) {
			if in {
				for j, other := range items {
					other.TabStop(j == i)
				}
				if on.focused != nil {
					on.focused(i)
				}
			}
		})
		el.OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			to := i
			switch {
			case slices.Contains(prev, k.Key):
				to--
			case slices.Contains(next, k.Key):
				to++
			case k.Key == ui.KeyHome:
				to = 0
			case k.Key == ui.KeyEnd:
				to = len(items) - 1
			default:
				return false
			}
			to = max(0, min(to, len(items)-1))
			items[to].Focus()
			if on.moved != nil {
				on.moved(to)
			}
			return true
		})
	}
}

// typeSelect moves the focus to the item whose label starts with what was
// typed within a second of the last letter, looking from the focused one and
// round, as React Aria's list box does (its grid of tags does not).
func typeSelect(items []ui.Element, labels []string) {
	c := ui.Current()
	typed, last := "", time.Time{}
	for i, el := range items {
		el.OnKey(func(k ui.KeyEvent) bool {
			var r rune
			switch {
			case k.Mods&^ui.Shift != 0:
				return false
			case k.Key >= ui.KeyA && k.Key <= ui.KeyZ:
				r = 'a' + rune(k.Key-ui.KeyA)
			case k.Key >= ui.Key0 && k.Key <= ui.Key9:
				r = '0' + rune(k.Key-ui.Key0)
			case k.Key == ui.KeySpace:
				r = ' '
			default:
				return false
			}
			if c.Now().Sub(last) > time.Second {
				typed = ""
			}
			// A space goes on what was typed; on its own it selects.
			if r == ' ' && typed == "" {
				return false
			}
			typed, last = typed+string(r), c.Now()
			for d := range items {
				j := (i + d) % len(items)
				if strings.HasPrefix(strings.ToLower(labels[j]), typed) {
					items[j].Focus()
					break
				}
			}
			return true
		})
	}
}

// ringAtStart draws el's focus ring round the w by h mark it starts with rather
// than round its label too. It paints on el, which alone repaints as its focus
// changes.
func ringAtStart(el ui.Element, w, h, radius float32) {
	el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if el.FocusVisible() {
			p.FocusRing(ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: w, H: h}, radius)
		}
	})
}

// enterDoesNothing keeps Enter from a check box or a switch, which HeroUI
// toggles with Space alone; MyGo toggles with both. In a Form it submits, as in
// a browser.
func enterDoesNothing(el ui.Element) {
	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeyEnter || k.Mods != 0 {
			return false
		}
		submitForm()
		return true
	})
}
