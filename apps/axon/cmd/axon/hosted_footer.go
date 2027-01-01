package main

import "context"

type footerReader interface {
	FooterCounts(ctx context.Context) footerCounts
}

type footerCounts struct{ contextTokens, mcpServers int }

func (a *attachUI) localCheckout() bool { return a.localHost || a.target.callosum }

func (a *attachUI) refreshFooter() {
	reader, ok := a.client.(footerReader)
	if !ok {
		return
	}
	a.footerSeq++
	seq := a.footerSeq
	a.doRPC(func(ctx context.Context) (func(), error) {
		counts := reader.FooterCounts(ctx)
		return func() {
			if seq != a.footerSeq {
				return
			}
			a.state.ContextTokens, a.state.MCPEnabled = counts.contextTokens, counts.mcpServers
			a.drawStatus()
		}, nil
	})
}
