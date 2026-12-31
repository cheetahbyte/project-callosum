package main

import (
	"strings"
	"testing"
)

func TestAssistantHierarchicalHelp(t *testing.T) {
	for _, sub := range []string{"create", "profile", "listen-events", "watch-build", "on-commit", "repeat", "unrepeat", "repeats", "serve", "inbox", "watch"} {
		t.Run(sub, func(t *testing.T) {
			out, diag, code := assistantRun(t, sub, "--help")
			if code != 0 || diag != "" || !strings.HasPrefix(out, "Usage: callosum assistant "+sub) || strings.Contains(out, "\nCommands:") {
				t.Fatalf("got code %d, stdout %q, stderr %q", code, out, diag)
			}
		})
	}
}

func TestAssistantParseErrorsDoNotEchoValues(t *testing.T) {
	const private = "private-canary"
	for _, args := range [][]string{
		{"chat", "id", "message", private},
		{"chat", "--attach", private},
		{"find", "--limit=" + private, "query"},
		{"followup", "--timeout=" + private, "id", "prompt"},
		{"schedule", "--at", private, "--trigger-id", "t", "--start-within", "1m", "--timeout", "1m", "id"},
		{"repeat", "--every", private, "--timeout", "1m", "id"},
		{"avatar", "id", private},
		{"profile", "--set", " ", private},
		{"on-commit", "--timeout", private, "id"},
	} {
		out, diag, code := assistantRun(t, args...)
		if code != 2 || out != "" || strings.Contains(diag, private) || !strings.HasPrefix(diag, "Usage: callosum assistant "+args[0]+" ") {
			t.Fatalf("%s: got code %d, stdout %q, stderr %q", args[0], code, out, diag)
		}
	}
}
