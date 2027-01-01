package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
)

func TestHostedContextRendersHostBreakdown(t *testing.T) {
	res := terminalapi.ContextResult{
		Tokens: 20000,
		Window: 80000,
		Categories: []terminalapi.ContextCategory{
			{Name: "System prompt", Tokens: 200, Parts: []terminalapi.ContextCategory{{Name: "Workspace guidance", Tokens: 200}}},
			{Name: "Tool results", Tokens: 150, Note: "2 collapsed"},
			{Name: "Free space", Tokens: 60000},
		},
		LastUsage: &terminalapi.ContextUsage{Input: 234, CacheRead: 1234, CacheWrite: 345},
	}
	got := strings.Join(hostedContextLines(res, 100), "\n")
	for _, want := range []string{"~20k", "of 80k tokens · 25%", "Workspace guidance", "2 collapsed", "Free space", "Last request", "Uncached input", "234", "Cache read", "1.2k", "Cache write", "345"} {
		if !strings.Contains(got, want) {
			t.Errorf("context view missing %q in:\n%s", want, got)
		}
	}
}
