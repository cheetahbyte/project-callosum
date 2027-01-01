package main

import (
	"context"

	"github.com/cheetahbyte/axon/internal/tui"
)

func (a *attachUI) hostedContext() {
	c, ok := capability[contextControls](a, "/context")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		usage, err := c.Context(ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			defer a.drawAll()
			if usage == nil {
				a.notice(tui.StyleDim, "Nothing to show yet.")
				return
			}
			a.screen.EndStart()
			a.screen.ScrollBottom()
			a.gap()
			a.commit(contextLines(*usage, tui.NoticeWidth(a.width))...)
		}, nil
	})
}
