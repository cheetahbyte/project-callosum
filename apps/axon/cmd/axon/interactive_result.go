package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// openResult reads the result of callID from the session log, off the
// loop's goroutine, and shows it in a panel when it arrives. Nothing of it is
// kept once the panel closes.
func (a *attachUI) openResult(callID string) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	results, ok := a.client.(resultControls)
	if !ok {
		a.attachHint = "This session does not serve saved results"
		a.drawAll()
		return
	}
	a.resultSeq++
	seq := a.resultSeq
	a.doRPC(func(ctx context.Context) (func(), error) {
		call, res, err := results.ToolResult(ctx, callID)
		return func() {
			if seq != a.resultSeq {
				return
			}
			var re *terminalapi.Error
			switch {
			case errors.As(err, &re) && re.Code == "not_found":
				a.attachHint = "No result saved for this call"
			case err != nil:
				a.attachHint = sentence(err.Error())
			case res == nil:
				a.attachHint = "No result saved for this call"
			default:
				name := res.ToolName
				if call.Name != "" {
					name = call.Name
				}
				text := resultInput(name, call.Args) + resultText(name, res.Text())
				images := 0
				for _, b := range res.Blocks {
					if b.Type == core.BlockImage {
						images++
					}
				}
				if images > 0 {
					text += fmt.Sprintf("\n[%s not shown]", plural(images, "image", "images"))
				}
				a.menu, a.help = nil, nil
				a.result = tui.NewResultView(resultTitle(name, cleanLine(mainArgument(name, call.Args))), text)
			}
			a.drawAll()
		}, nil
	})
}

// resultKey scrolls the open result panel, or closes it on Esc or Ctrl+C. It
// reports whether it used k; any other key closes the panel and is handled
// as usual.
func (a *attachUI) resultKey(k tui.Key) bool {
	v := a.result
	switch k.Name {
	case "up", "ctrl+p":
		v.Scroll(-1)
	case "down", "ctrl+n":
		v.Scroll(1)
	case "wheelup":
		v.Scroll(-3)
	case "wheeldown":
		v.Scroll(3)
	case "pageup":
		v.Page(-1)
	case "pagedown":
		v.Page(1)
	case "home":
		v.Home()
	case "end":
		v.End()
	case "esc", "ctrl+c":
		a.result = nil
	default:
		a.result = nil
		return false
	}
	a.drawAll()
	return true
}
