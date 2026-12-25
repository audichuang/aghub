// A minimal program for a MyGo report: on Windows 11 ARM64, UI Automation
// clients read 0,0,0,0 as the rectangle of every element of a window of an
// arm64 build (the window's own is right, and the x64 build under emulation
// gives rectangles). ci/env/a11y.ps1 reads this button on the ARM runner.
package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "arm64rect", Width: 400, Height: 200, Content: ui.View(func() {
			ui.Button("where am I")
		})})
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
}
