// Run with go run ./scripts/welcome-preview to preview the static welcome
// signal and a simulated update notice without opening an Axon session.
package main

import (
	"fmt"
	"os"

	"github.com/cheetahbyte/axon/internal/tui"
)

func main() {
	term, err := tui.Open(false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer term.Close()
	screen := tui.NewScreen(term)
	editor := tui.NewEditor(nil)
	keys := term.Keys()
	for {
		screen.SetStart(tui.StartHeaderWithUpdate(term.Width(), "@ 487760d", false, true))
		screen.SetPrompt(editor.RenderBox(tui.BoxWidth(term.Width(), true), 1))
		screen.SetHint("", "Ctrl+C: exit")
		screen.Paint()
		select {
		case <-term.Resized():
		case k, ok := <-keys:
			if !ok || k.Name == "ctrl+c" || k.Name == "escape" {
				return
			}
		}
	}
}
