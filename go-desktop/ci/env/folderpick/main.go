// Command folderpick opens the system's folder dialog, or with -file its open
// file dialog, as the skill import panel does (internal/page/skillimport) and
// prints the choice, for ci/env/locale.ps1: that panel is not reachable in the
// built app yet.
package main

import (
	"flag"
	"fmt"
	"log"

	mygo "github.com/egoist/mygo"
)

func main() {
	file := flag.Bool("file", false, "open a skill file instead of a folder")
	flag.Parse()
	o := mygo.OpenDialogOptions{Directory: !*file}
	if *file {
		o.Filters = []mygo.FileFilter{ // as skillimport's
			{Name: "Skill Files", Extensions: []string{"zip", "skill", "json", "toml", "yaml", "yml"}},
			{Name: "All Files", Extensions: []string{"*"}},
		}
	}
	mygo.App.SetLanguages("en", "zh-Hant", "zh-Hans") // as main.go
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "folderpick", Width: 400, Height: 300})
		go func() {
			paths, err := mygo.Dialog.Open(o)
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
