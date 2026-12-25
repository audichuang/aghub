package main

import (
	"regexp"
	"strings"
	"time"
)

var panelSheet = regexp.MustCompile(`(?m)^ *Sheet\b`)

// panel reads the window and the panel, not what the panel lists.
func (t *T) panel() string {
	out, _ := t.ax("panel")
	return positions.ReplaceAllString(out, "")
}

// nativeChoose types a path into the system's open or save panel and accepts.
// The panel is a service of the system's that takes keys when it is ready, not
// after a fixed time, so every step is checked in the tree and a key that
// changed nothing is sent again.
func nativeChoose(t *T, path string) {
	// The panel opens on the developer's own folders (its service ignores the
	// throwaway home): go to the path before anything else, and take no picture.
	step := func(what string, send func(), done func(dump string) bool) {
		for range 3 {
			send()
			if eventually(5*time.Second, func() bool { return done(t.panel()) }) {
				return
			}
		}
		t.failf("never: %s\n%s", what, t.panel())
	}
	key := func(command, what string) func() {
		return func() {
			t.front()
			t.mustAX(command, what)
		}
	}
	// The panel is a window of its own, or a sheet when the page gave it a
	// parent: the path's sheet is then the second.
	sheets := func(d string) int { return len(panelSheet.FindAllString(d, -1)) }
	open := func(d string) bool { return strings.Contains(d, "Window/Dialog") || sheets(d) > 0 }
	if !eventually(15*time.Second, func() bool { return open(t.panel()) }) {
		t.failf("the system's panel did not open")
	}
	time.Sleep(time.Second)
	own := sheets(t.panel())
	step("Cmd+Shift+G opens the path sheet", key("panelkey", "cmd+shift+g"), func(d string) bool { return sheets(d) > own })
	step("the sheet's field holds the path", func() {
		key("panelkey", "cmd+a")()
		key("paneltype", path)()
	}, func(d string) bool { return strings.Contains(d, `value="`+path+`"`) })
	step("Return leaves the sheet", key("panelkey", "return"), func(d string) bool { return sheets(d) <= own })
	step("Return accepts the panel", key("panelkey", "return"), func(d string) bool { return !open(d) })
}
