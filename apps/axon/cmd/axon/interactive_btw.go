package main

import (
	"strings"

	"github.com/cheetahbyte/axon/internal/tui"
)

type asideResult struct {
	answer string
	err    error
}

// asideView is the side question's panel: the question, then the answer as
// Markdown, a wait message while r is nil, or the failure.
func asideView(question string, r *asideResult, highlight, mermaid, links bool) *tui.ResultView {
	question = cleanLine(question)
	return tui.NewTextPanel("Aside", func(width int) []string {
		styled := func(text, style string) []string {
			rows := tui.WrapRows(text, width, "", "")
			for i, row := range rows {
				rows[i] = style + row + tui.StyleReset
			}
			return rows
		}
		rows := styled(question, tui.StyleDim)
		if r == nil {
			return append(rows, styled("Waiting for an answer…", tui.StyleDim)...)
		}
		rows = append(rows, "")
		if r.err != nil {
			return append(rows, styled("Side question failed: "+cleanLine(r.err.Error())+". Ask again with /btw.", tui.StyleError)...)
		}
		md := tui.NewMarkdown(width)
		md.SetHighlight(highlight)
		md.SetMermaid(mermaid)
		md.SetMarks(true)
		md.SetLinks(links)
		body := append(md.Write(r.answer), md.Flush()...)
		for len(body) > 0 && strings.TrimSpace(body[len(body)-1]) == "" {
			body = body[:len(body)-1]
		}
		return append(rows, body...)
	})
}
