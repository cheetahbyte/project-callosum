package main

import (
	"slices"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
)

func TestBarCells(t *testing.T) {
	cats := []terminalapi.ContextCategory{
		{Name: "System prompt", Tokens: 3000},
		{Name: "Tools", Tokens: 50}, // under half a percent still shows
		{Name: "Summary"},
		{Name: "Tool results", Tokens: 25000},
		{Name: freeSpace, Tokens: 72000},
	}
	got := barCells(cats, 100000, 100)
	if want := []int{3, 1, 0, 25, 71}; !slices.Equal(got, want) {
		t.Errorf("cells = %v, want %v", got, want)
	}
	// Rounding up the small ones cannot push Free space below zero.
	full := []terminalapi.ContextCategory{{Name: "Tools", Tokens: 1}, {Name: "Tool results", Tokens: 100}, {Name: freeSpace}}
	if got := barCells(full, 100, 100); got[2] != 0 || got[0]+got[1] != 101 {
		t.Errorf("full window cells = %v", got)
	}
}
