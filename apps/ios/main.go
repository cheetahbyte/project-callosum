// Command ios is the Callosum phone app.
package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/apps/ios/native"
)

func main() {
	mygo.App.WhenReady(func() {
		native.Run()
		var window *mygo.Window
		window = mygo.NewWindow(mygo.WindowOptions{Title: "Callosum", Content: ui.View(func() { native.Show(window) })})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
