package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

// modelItems lists refs grouped by provider, the current model's provider
// first and the rest in the order they first appear. window gives the
// context window of a model.
func modelItems(refs []string, current string, window func(ref string) int) []tui.Item {
	currentProvider, _, _ := strings.Cut(current, "/")
	var providers []string
	for _, ref := range refs {
		p, _, _ := strings.Cut(ref, "/")
		if !slices.Contains(providers, p) {
			providers = append(providers, p)
		}
	}
	if i := slices.Index(providers, currentProvider); i > 0 {
		providers = slices.Concat([]string{currentProvider}, providers[:i], providers[i+1:])
	}
	var items []tui.Item
	for _, p := range providers {
		for _, ref := range refs {
			prov, id, ok := strings.Cut(ref, "/")
			if prov != p {
				continue
			}
			it := tui.Item{Label: tui.ModelLabel(id), Detail: prov, Alias: ref, Value: ref, Mark: ref == current}
			if !ok {
				it.Label, it.Detail = tui.ModelLabel(ref), ""
			}
			if n := window(ref); n > 0 {
				it.Right = tokens(n)
			}
			items = append(items, it)
		}
	}
	return items
}

func levelItems(levels []string, current string) []tui.Item {
	items := make([]tui.Item, 0, len(levels))
	for _, l := range levels {
		it := tui.Item{Label: l, Value: l}
		if l == current {
			it.Right = "current"
		}
		items = append(items, it)
	}
	return items
}

func resumeItems(infos []resumeSummary, skip string, now time.Time) []tui.Item {
	var items []tui.Item
	for _, in := range infos {
		if in.ID == skip {
			continue
		}
		it := tui.Item{Label: tui.PlainText(in.FirstUser), Right: relativeAge(in.Modified, now), Value: in.ID}
		if it.Label == "" {
			it.Label, it.Detail = "(no messages)", in.ID
		}
		items = append(items, it)
	}
	return items
}

// relativeAge is how long before now t was: minutes or hours ago within a
// day, yesterday, then the date.
func relativeAge(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	y, m, day := now.Date()
	if py, pm, pd := t.Date(); time.Date(py, pm, pd, 0, 0, 0, 0, now.Location()).Equal(time.Date(y, m, day-1, 0, 0, 0, 0, now.Location())) {
		return "yesterday"
	}
	if t.Year() == now.Year() {
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2 2006")
}
