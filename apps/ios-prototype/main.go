// Command ios-prototype is a throwaway design mock of Callosum on a phone.
package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/apps/ios-prototype/messenger"
)

func main() {
	mygo.App.WhenReady(func() {
		var window *mygo.Window
		window = mygo.NewWindow(mygo.WindowOptions{Title: "Callosum", Content: ui.View(func() { messenger.Show(window) })})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
