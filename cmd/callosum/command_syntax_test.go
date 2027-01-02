package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestServiceNestedHelp(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func([]string, io.Writer, io.Writer) int
		args []string
		want string
	}{
		{"runtime status", runtimeServiceCommand, []string{"status", "--help"}, "Usage: callosum runtime status\n"},
		{"device invite", deviceCommand, []string{"invite", "-h"}, "Usage: callosum device invite [--socket PATH] NAME\n"},
		{"server user add", serverCommand, []string{"user", "add", "--help"}, "Usage: callosum server user add NAME\n"},
		{"server hub install", serverCommand, []string{"hub", "install", "--help"}, "Usage: callosum server hub install --listen IP:PORT NAME\n"},
		{"web", webCommand, []string{"--help"}, "Usage: callosum web serve [--listen IP:PORT] [--page DIR]\n       callosum web open\n"},
		{"review", reviewCommand, []string{"--help"}, "Usage: callosum review --cwd PATH [--untracked] [--timeout DURATION]\n"},
		{"integration add", integrationCommand, []string{"add", "--help"}, "Usage: callosum integration add ABSOLUTE_FILE\n"},
		{"soma use", somaCommand, []string{"use", "--help"}, "Usage: callosum soma [--json] use [--account-default] [--effort E] [UPSTREAM] [MODEL]\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out, diag bytes.Buffer
			if code := tt.run(tt.args, &out, &diag); code != 0 || out.String() != tt.want || diag.Len() != 0 {
				t.Fatalf("got (%d, %q, %q), want (0, %q, empty stderr)", code, &out, &diag, tt.want)
			}
		})
	}
}

func TestServiceUsageDoesNotEchoArguments(t *testing.T) {
	const private = "private-argument-sentinel"
	for _, tt := range []struct {
		run  func([]string, io.Writer, io.Writer) int
		args []string
	}{
		{runtimeServiceCommand, []string{"status", private}},
		{deviceCommand, []string{"redeem", private}},
		{deviceCommand, []string{"invite", "-socket", private, "ada"}},
		{deviceCommand, []string{"help", private}},
		{serverCommand, []string{"init", "--address", "127.0.0.1", "--first-port", private}},
		{serverCommand, []string{"hub", "install", "--wrong=" + private}},
		{webCommand, []string{"--socket", "/h.sock", "--token-file", "t", private}},
		{webCommand, []string{"--socket", private, "--token-file", "t"}},
		{somaCommand, []string{"--json=" + private, "status"}},
		{somaCommand, []string{"use", "--account-default", "upstream", private}},
	} {
		var out, diag bytes.Buffer
		if code := tt.run(tt.args, &out, &diag); code != 2 || out.Len() != 0 || !strings.HasPrefix(diag.String(), "Usage:") || strings.Contains(diag.String(), private) {
			t.Errorf("got (%d, %q, %q), want redacted usage on stderr", code, &out, &diag)
		}
	}
}
