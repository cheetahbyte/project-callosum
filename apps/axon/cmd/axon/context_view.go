package main

import (
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/tui"
)

const (
	contextBarMax  = 60
	contextNameCol = 20
)

type contextPart struct {
	name, style, note string
	bytes             int
}

func barCells(sizes []int, total, n int) []int {
	cells := make([]int, len(sizes))
	if total <= 0 {
		return cells
	}
	used := 0
	for i, size := range sizes {
		if size > 0 {
			cells[i] = max(1, int((int64(size)*int64(n)+int64(total)/2)/int64(total)))
			used += cells[i]
		}
	}
	for ; used > n; used-- {
		widest := 0
		for i := range cells {
			if cells[i] > cells[widest] {
				widest = i
			}
		}
		cells[widest]--
	}
	return cells
}

func percent(part, total int) string {
	if total <= 0 {
		return ""
	}
	p := float64(part) * 100 / float64(total)
	if p > 0 && p < 10 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

func byteSize(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1f kB", float64(n)/1000)
	}
	return fmt.Sprintf("%d B", n)
}

func contextLines(u client.ContextUsage, width int) []string {
	dim := func(s string) string { return tui.StyleDim + s + tui.StyleReset }
	row := func(mark, name, amount, tail string) string {
		w := max(1, min(contextNameCol, width-11)-tui.TextWidth(mark))
		line := "  " + mark + pad(tui.Truncate(name, w), w) + fmt.Sprintf("%9s", amount)
		if tail != "" && tui.TextWidth(line)+2+tui.TextWidth(tail) <= width {
			line += "  " + dim(tail)
		}
		return tui.Truncate(line, width)
	}

	parts := []contextPart{
		{name: "User messages", style: "\x1b[32m", bytes: u.User},
		{name: "Assistant messages", style: "\x1b[34m", bytes: u.Assistant},
		{name: "Tool calls", style: "\x1b[36m", bytes: u.Calls},
		{name: "Tool results", style: "\x1b[35m", bytes: u.Results},
		{name: "Images", style: "\x1b[33m", bytes: u.Images, note: "fixed allowance per image"},
	}
	head := tui.StyleBold + "Context" + tui.StyleReset + "  " + byteSize(u.Bytes)
	if u.Limit > 0 {
		head += dim(" of " + byteSize(u.Limit) + " · " + percent(u.Bytes, u.Limit))
	}
	out := []string{tui.Truncate(head, width)}

	total := max(u.Limit, u.Bytes)
	sizes := make([]int, len(parts))
	for i, p := range parts {
		sizes[i] = p.bytes
	}
	n := max(1, min(contextBarMax, width-2))
	var bar strings.Builder
	for i, cells := range barCells(sizes, total, n) {
		bar.WriteString(parts[i].style + strings.Repeat("━", cells) + tui.StyleReset)
		n -= cells
	}
	if u.Limit > u.Bytes {
		bar.WriteString(dim(strings.Repeat("─", n)))
	}
	out = append(out, "  "+bar.String(), "")

	for _, p := range parts {
		if p.bytes == 0 {
			continue
		}
		tail := percent(p.bytes, total)
		if p.note != "" {
			tail += " · " + p.note
		}
		out = append(out, row(p.style+"●"+tui.StyleReset+" ", p.name, byteSize(p.bytes), tail))
	}
	if u.Limit > 0 {
		free := max(0, u.Limit-u.Bytes)
		out = append(out, row(dim("○")+" ", "Free space", byteSize(free), percent(free, total)))
	}
	if u.Masked > 0 {
		noun := "results"
		if u.Masked == 1 {
			noun = "result"
		}
		out = append(out, tui.Truncate(dim(fmt.Sprintf("  %d tool %s left out, originally %s", u.Masked, noun, byteSize(u.MaskedBytes))), width))
	}
	out = append(out, tui.Truncate(dim("  Instructions and the next prompt also use this space."), width))

	out = append(out, "", tui.StyleBold+"Last request"+tui.StyleReset)
	last := u.LastRequest
	if last == nil {
		return append(out, tui.Truncate(dim("  The provider reported no token usage."), width))
	}
	input := int(last.Input + last.CacheRead + last.CacheWrite)
	tail := ""
	if u.WindowTokens > 0 {
		tail = percent(input, u.WindowTokens) + " of " + tokens(u.WindowTokens) + " window"
	}
	return append(out,
		row("", "Input tokens", tokens(input), tail),
		row("", "Uncached", tokens(int(last.Input)), ""),
		row("", "Cache read", tokens(int(last.CacheRead)), ""),
		row("", "Cache write", tokens(int(last.CacheWrite)), ""))
}

func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-tui.TextWidth(s)))
}
