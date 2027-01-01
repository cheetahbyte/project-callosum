package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/tui"
)

func TestBarCells(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sizes []int
		want  []int
	}{
		{"small parts stay visible", []int{3000, 50, 0, 25000}, []int{3, 1, 0, 25}},
		{"a full bar does not overflow", []int{1, 99999}, []int{1, 99}},
	} {
		if got := barCells(tc.sizes, 100000, 100); !slices.Equal(got, tc.want) {
			t.Errorf("%s: cells = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestContextLinesKeepBytesAndTokensApart(t *testing.T) {
	got := plainText(contextLines(client.ContextUsage{
		Bytes: 30000, Limit: 150000, WindowTokens: 80000,
		User: 500, Assistant: 1500, Calls: 2000, Results: 19856, Images: 6144, Masked: 2, MaskedBytes: 70000,
		LastRequest: &client.ContextRequest{Input: 234, CacheRead: 19000, CacheWrite: 766},
	}, 100))
	for _, want := range []string{
		"30.0 kB of 150.0 kB · 20%", "500 B", "1.5 kB", "2.0 kB", "19.9 kB", "6.1 kB", "120.0 kB  80%",
		"2 tool results left out, originally 70.0 kB", "20k  25% of 80k window", "234", "19k", "766",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "~") {
		t.Errorf("the view shows an estimate:\n%s", got)
	}
}

func TestContextLinesClaimNothingUnknown(t *testing.T) {
	got := plainText(contextLines(client.ContextUsage{Bytes: 9, Limit: 1000, User: 9, WindowTokens: 80000}, 100))
	if !strings.Contains(got, "reported no token usage") || strings.Contains(got, "window") || strings.Contains(got, "Images") {
		t.Errorf("without usage:\n%s", got)
	}
	got = plainText(contextLines(client.ContextUsage{Bytes: 9, User: 9, LastRequest: &client.ContextRequest{Input: 42}}, 100))
	if !strings.Contains(got, "42") || strings.Contains(got, "window") || strings.Contains(got, "Free space") {
		t.Errorf("without limits:\n%s", got)
	}
}

func TestContextLinesFitWhenOverTheLimit(t *testing.T) {
	usage := client.ContextUsage{
		Bytes: 2000, Limit: 1000, User: 1, Assistant: 1, Calls: 1, Results: 1996, Images: 1, Masked: 1,
		WindowTokens: 1000, LastRequest: &client.ContextRequest{Input: 900},
	}
	lines := contextLines(usage, 28)
	for _, line := range lines {
		if w := tui.TextWidth(line); w > 28 {
			t.Errorf("line is %d cells wide: %q", w, line)
		}
	}
	if got := plainText(lines); !strings.Contains(got, "2.0 kB\n") || !strings.Contains(got, "900\n") {
		t.Errorf("a narrow view cuts the amounts:\n%s", got)
	}
	if got := plainText(contextLines(usage, 100)); !strings.Contains(got, "200%") || strings.Contains(got, "─") {
		t.Errorf("over the limit:\n%s", got)
	}
}
