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
		{[]string{"--help"}, "Usage: callosum host serve|"},
		{[]string{"start", "--help"}, "Usage: callosum host start [--socket PATH]"},
		{[]string{"serve", "-h"}, "Usage: callosum host serve [--socket PATH]"},
		{[]string{"assistant", "chat", "--help"}, "Usage: callosum host assistant --credential-file FILE chat [--attach FILE]..."},
		{[]string{"assistant", "manage", "--help"}, hostManageSyntax},
		{[]string{"soma", "use", "--help"}, "Usage: callosum host soma --credential-file FILE use [--effort E] UPSTREAM MODEL"},
	} {
		var out, diag bytes.Buffer
		if code := hostCommand(tc.args, &out, &diag); code != 0 || !strings.HasPrefix(out.String(), tc.want) || diag.Len() != 0 {
			t.Errorf("%q: code %d, stdout %q, stderr %q", tc.args, code, out.String(), diag.String())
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
