// A minimal program for a MyGo report: leaving a text field while an input
// method composes commits the raw preedit ("ni'hao" with Microsoft Pinyin),
// where a Windows text box keeps the converted text (ui/textedit_input.go,
// blur). Run it on Windows, type nihao with Pinyin in the first field and click
// the second; main_test.go shows the same without an input method.
package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func view(first, second *ui.Signal[string]) func() {
	return func() {
		ui.Column().Children(func() {
			ui.TextInput(first).Label("first")
			ui.TextInput(second).Label("second")
			ui.Text(func() string { return "first holds: " + first.Get() })
		})
	}
}

func main() {
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "imeblur", Width: 400, Height: 200, Content: ui.View(view(ui.NewSignal(""), ui.NewSignal("")))})
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
}
