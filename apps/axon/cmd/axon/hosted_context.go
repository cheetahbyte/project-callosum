package main

import (
	"context"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func (a *attachUI) hostedContext() {
	c, ok := capability[contextControls](a, "/context")
	if !ok {
		return
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		res, err := c.Context(ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			defer a.drawAll()
			if len(res.Categories) == 0 {
				a.notice(tui.StyleDim, "Nothing to show yet.")
				return
			}
			a.screen.EndStart()
			a.screen.ScrollBottom()
			a.gap()
			a.commit(hostedContextLines(res, tui.NoticeWidth(a.width))...)
		}, nil
	})
}

func hostedContextLines(res terminalapi.ContextResult, width int) []string {
	var last *core.Usage
	if u := res.LastUsage; u != nil {
		last = &core.Usage{Input: u.Input, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
	}
	return contextLines(res.Categories, res.Tokens, res.Window, last, width)
}
