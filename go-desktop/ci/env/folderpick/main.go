// Command folderpick opens the system's folder dialog as the skill import panel
// does (internal/page/skillimport) and prints the choice, for ci/env/locale.ps1:
// that panel is not reachable in the built app yet.
package main

import (
	"fmt"
	"log"

	mygo "github.com/egoist/mygo"
)

func main() {
	mygo.App.SetLanguages("en", "zh-Hant", "zh-Hans") // as main.go
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "folderpick", Width: 400, Height: 300})
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Directory: true})
			if err != nil {
				log.Print(err)
			}
			if len(paths) > 0 {
				fmt.Println(paths[0])
			}
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
