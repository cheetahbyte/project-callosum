package main

import (
	"slices"
	"strings"
	"testing"
)

func TestCommandDiscovery(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"read", "--help"}, []string{"timeline", "assistants", "assistant NAME"}},
		{[]string{"workspace", "--help"}, []string{"create", "cleanup"}},
		{[]string{"resume", "--help"}, []string{"--context", "follow-up"}},
		{[]string{"completion", "fish"}, []string{"complete -c callosum", "resume", "project"}},
	} {
		var out, diag strings.Builder
		if status := run(tc.args, &out, &diag); status != 0 || diag.Len() != 0 {
			t.Errorf("%v: status %d, stderr %q", tc.args, status, diag.String())
		}
		for _, word := range tc.want {
			if !strings.Contains(out.String(), word) {
				t.Errorf("%v missing %q in %q", tc.args, word, out.String())
			}
		}
	}
}

func TestAutomationLiteralArgs(t *testing.T) {
	args := []string{"--request-id", "example", "--at", "2027-01-01T10:00:00+01:00", "--start-within", "1m", "--timeout", "5m", "--cwd", "/tmp", "--", "/bin/echo", "--help", "--", "literal"}
	var diag strings.Builder
	req, code := parseAutomation(append([]string{"run"}, args...), &diag, &diag)
	if code != 0 || !slices.Equal(req.Argv, args[11:]) {
		t.Fatalf("argv %q code %v diag %v", req.Argv, code, diag.String())
	}
}
