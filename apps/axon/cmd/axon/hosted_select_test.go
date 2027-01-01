package main

import (
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
)

func TestHostedSelectionRoutesLinkClicks(t *testing.T) {
	press := tui.Click{Col: 6, Row: 2}
	release := tui.Click{Col: 6, Row: 2, Release: true}
	drag := tui.Click{Col: 9, Row: 2, Drag: true}
	movedRelease := tui.Click{Col: 9, Row: 2, Release: true}
	for _, tc := range []struct {
		name     string
		keys     []tui.Key
		wantLink bool
	}{
		{"stationary release reaches link handling", []tui.Key{{Click: &press}, {Click: &release}}, true},
		{"a drag back to the press cell does not open a link", []tui.Key{{Click: &press}, {Click: &drag}, {Click: &release}}, false},
		{"release at a different cell does not open a link", []tui.Key{{Click: &press}, {Click: &movedRelease}}, false},
		{"release without a press does not open a link", []tui.Key{{Click: &release}}, false},
		{"typing cancels a pending link click", []tui.Key{{Click: &press}, {Rune: 'x'}, {Click: &release}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &attachUI{screen: tui.NewScreen(nil)}
			var last pressStamp
			var link bool
			for _, k := range tc.keys {
				if !a.hostedSelection(k, &last) && k.Click != nil {
					link = true
				}
			}
			if link != tc.wantLink {
				t.Errorf("mouse event reached link handling: %t; want %t", link, tc.wantLink)
			}
		})
	}
}
