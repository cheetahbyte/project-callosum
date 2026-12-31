package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestHostNestedHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, "Usage: callosum host serve [--socket PATH]"},
		{[]string{"start", "--help"}, "Usage: callosum host start [--socket PATH]"},
		{[]string{"serve", "-h"}, "Usage: callosum host serve [--socket PATH]"},
		{[]string{"assistant", "chat", "--help"}, "Usage: callosum host assistant --credential-file FILE chat [--attach FILE]..."},
		{[]string{"assistant", "manage", "--help"}, "Usage: callosum host assistant --credential-file FILE manage"},
		{[]string{"soma", "use", "--help"}, "Usage: callosum host soma --credential-file FILE use [--account-default] [--effort E] [UPSTREAM] [MODEL]"},
	} {
		var out, diag bytes.Buffer
		if code := hostCommand(tc.args, &out, &diag); code != 0 || !strings.HasPrefix(out.String(), tc.want) || diag.Len() != 0 {
			t.Errorf("%q: code %d, stdout %q, stderr %q", tc.args, code, out.String(), diag.String())
		}
	}
}

func TestHostRootHelpListsLeaves(t *testing.T) {
	var out, diag bytes.Buffer
	if code := hostCommand([]string{"--help"}, &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, diag.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	for _, want := range []string{
		"callosum host bridge",
		"callosum host cancel [--socket PATH] RUN_ID",
		"callosum host status [--socket PATH] [RUN_ID]",
		"callosum host assistant --credential-file FILE manage",
		"callosum host soma --credential-file FILE connect [ENDPOINT]",
	} {
		found := false
		for _, line := range lines {
			if strings.TrimSpace(strings.TrimPrefix(line, "Usage: ")) == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing usage line %q in %q", want, out.String())
		}
	}
}

func TestHostNestedParseErrorsHideArguments(t *testing.T) {
	for _, args := range [][]string{
		{"assistant", "--credential-file", "private-path", "private-operation"},
		{"assistant", "--credential-file", "private-path", "chat", "--private-option"},
		{"soma", "--credential-file", "private-path", "enroll", "private-key", "private-expiry"},
	} {
		var out, diag bytes.Buffer
		if code := hostCommand(args, &out, &diag); code != 2 || out.Len() != 0 || !strings.HasPrefix(diag.String(), "Usage: callosum host ") || strings.Contains(diag.String(), "private") {
			t.Errorf("%q: code %d, stdout %q, stderr %q", args, code, out.String(), diag.String())
		}
	}
}
