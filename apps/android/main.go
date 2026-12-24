// Command android is the Callosum Android app.
package main

import (
	"log"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/apps/android/native"
)

func main() {
	mygo.App.WhenReady(func() {
		screen, err := native.NewScreen()
		if err != nil {
			log.Printf("could not create android screen: %v", err)
			mygo.NewWindow(mygo.WindowOptions{
				Title:   "Callosum",
				Content: ui.View(func() { ui.Text(err.Error()) }),
			})
			return
		}
		runBridge(screen)
		mygo.NewWindow(mygo.WindowOptions{
			Title: "Callosum",
			Content: ui.View(func() {
				ui.NativeView(screen).Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Bottom(0),
					s.Left(0),
				)
			}),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
