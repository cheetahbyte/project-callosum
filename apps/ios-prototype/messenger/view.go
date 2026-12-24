// Package messenger shows sample chats with assistants in native iOS UI.
package messenger

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Show mounts the messenger in the current view.
func Show(w *mygo.Window) {
	view, err := mygo.NewPluginView(w, "messenger", sampleData)
	if err != nil {
		ui.Text(err.Error())
		return
	}
	ui.OnCleanup(view.Destroy)
	ui.WebView(view).Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))
}
