package main

import (
	"fmt"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
	"github.com/rivo/uniseg"
)

const (
	windowBarMax = 60 // cells of the bar that shows the whole window
	partBarMax   = 20 // cells of the longest part bar
	partRows     = 8  // parts listed per category before "+N more"
	freeSpace    = "Free space"
)

// categoryColors are SGR foreground parameters of the terminal's palette;
// System prompt uses the accent, Free space is dim.
var categoryColors = map[string]string{
	"Tools":              "36",
	"Summary":            "33",
	"User messages":      "32",
	"Assistant messages": "34",
	"Tool results":       "35",
	"Injected messages":  "93",
}

func categoryStyle(name string) string {
	switch name {
	case "System prompt":
		return tui.StyleAccent
	case freeSpace:
		return tui.StyleDim
	}
	if c, ok := categoryColors[name]; ok {
		return "\x1b[" + c + "m"
	}
	return ""
}

// barCells divides n cells among cats in proportion to their tokens out of
// total. Every category with tokens gets at least one cell; Free space
// gets what is left.
func barCells(cats []terminalapi.ContextCategory, total, n int) []int {
	cells := make([]int, len(cats))
	if total <= 0 {
		return cells
	}
	used, free := 0, -1
	for i, c := range cats {
		if c.Name == freeSpace {
			free = i
			continue
		}
		if c.Tokens > 0 {
			cells[i] = max(1, (c.Tokens*n+total/2)/total)
			used += cells[i]
		}
	}
	if free >= 0 {
		cells[free] = max(0, n-used)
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

// contextLines renders /context: one bar for the whole window, a legend,
// the parts of the system prompt and the tools, and the provider's numbers
// for the last request. used and window are the status line's figures;
// window is zero when unknown.
func contextLines(cats []terminalapi.ContextCategory, used, window int, last *core.Usage, width int) []string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var shown []terminalapi.ContextCategory
	for _, c := range cats {
		if c.Tokens > 0 || c.Name == freeSpace {
			shown = append(shown, c)
		}
	}
	total := window
	if total <= 0 {
		for _, c := range shown {
			total += c.Tokens
		}
	}

	// One name column for every section, cut to leave room for the rest.
	nameW := 0
	for _, c := range cats {
		nameW = max(nameW, uniseg.StringWidth(c.Name)+2)
		for _, p := range c.Parts {
			nameW = max(nameW, uniseg.StringWidth(tildePath(p.Name)))
		}
	}
	nameW = min(nameW, max(12, width-2-8-2-partBarMax))
	// mark is "" or a styled glyph and a space, two cells taken from the name.
	row := func(mark, name, amount, tail string) string {
		w := nameW
		if mark != "" {
			w -= 2
		}
		line := "  " + mark + pad(cutWidth(cleanLine(name), w), w) + fmt.Sprintf("%8s", amount)
		if tail != "" {
			line += "  " + tail
		}
		return line
	}
	dim := func(s string) string { return tui.StyleDim + s + tui.StyleReset }

	head := tui.StyleBold + "Context" + tui.StyleReset + "  ~" + tokens(used)
	if window > 0 {
		head += dim(" of " + tokens(window) + " tokens · " + percent(used, window))
	}
	out := []string{head}

	n := max(10, min(windowBarMax, width-2))
	var bar strings.Builder
	for i, cells := range barCells(shown, total, n) {
		glyph := "━"
		if shown[i].Name == freeSpace {
			glyph = "─"
		}
		bar.WriteString(categoryStyle(shown[i].Name) + strings.Repeat(glyph, cells) + tui.StyleReset)
	}
	out = append(out, "  "+bar.String(), "")

	for _, c := range shown {
		dot := "●"
		if c.Name == freeSpace {
			dot = "○"
		}
		tail := dim(percent(c.Tokens, total))
		if c.Note != "" {
			tail += dim(" · " + cleanLine(c.Note))
		}
		out = append(out, row(categoryStyle(c.Name)+dot+tui.StyleReset+" ", c.Name, "~"+tokens(c.Tokens), tail))
	}

	for _, c := range cats {
		if len(c.Parts) == 0 {
			continue
		}
		out = append(out, "", tui.StyleBold+c.Name+tui.StyleReset)
		top := max(1, c.Parts[0].Tokens)
		for i, p := range c.Parts {
			if i == partRows && len(c.Parts) > partRows+1 {
				rest := 0
				for _, q := range c.Parts[i:] {
					rest += q.Tokens
				}
				out = append(out, dim(row("", fmt.Sprintf("+%d more", len(c.Parts)-i), "~"+tokens(rest), "")))
				break
			}
			bar := categoryStyle(c.Name) + strings.Repeat("━", max(1, p.Tokens*partBarMax/top)) + tui.StyleReset
			out = append(out, row("", tildePath(p.Name), "~"+tokens(p.Tokens), bar))
		}
	}

	if last != nil {
		out = append(out, "", tui.StyleBold+"Last request"+tui.StyleReset+dim("  as the provider reported it"),
			row("", "Uncached input", tokens(last.Input), ""),
			row("", "Cache read", tokens(last.CacheRead), ""),
			row("", "Cache write", tokens(last.CacheWrite), ""))
	}
	return append(out, "", dim("~ estimated at about 4 characters per token"))
}

func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-tui.TextWidth(s)))
}
