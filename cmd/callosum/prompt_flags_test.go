package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPromptFlagBoundary(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		sub  string
		want []string
	}{
		{"separator forces prompt", []string{"--", "resume"}, "", []string{"resume"}},
		{"separator as inline flag value", []string{"--model=--", "resume", "id", "follow up"}, "resume", []string{"resume", "id", "follow up"}},
		{"value and separator", []string{"--model=--", "--", "resume"}, "", []string{"resume"}},
		{"positionals stay literal", []string{"resume", "--context", "id"}, "resume", []string{"resume", "--context", "id"}},
		{"later separator is literal", []string{"resume", "id", "--"}, "resume", []string{"resume", "id", "--"}},
		{"later help is literal", []string{"resume", "id", "--help"}, "resume", []string{"resume", "id", "--help"}},
		{"second separator is literal", []string{"--", "--"}, "", []string{"--"}},
		{"ephemeral forces prompt", []string{"--ephemeral", "resume"}, "", []string{"resume"}},
		{"help as prompt", []string{"--", "--help"}, "", []string{"--help"}},
		{"dash as prompt", []string{"-"}, "", []string{"-"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, help, ok := parse(tt.args)
			if !ok || help || c.sub != tt.sub || !slices.Equal(c.args, tt.want) {
				t.Fatalf("parse(%q) = %q, %q, help=%v, ok=%v", tt.args, c.sub, c.args, help, ok)
			}
		})
	}
}

func TestPromptFlagValues(t *testing.T) {
	c, help, ok := parse([]string{"--ephemeral=true", "--ephemeral=false", "--max-calls=16", "--skill", "a,b", "--skill=c", "--attach=a,b", "--attach=-c", "--request-id=req-1", "--timeout=2s", "--upstream=up", "--model=--", "--effort=low", "prompt"})
	a, err := filepath.Abs("a,b")
	if err != nil {
		t.Fatal(err)
	}
	b, err := filepath.Abs("-c")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || help || c.ephemeral || c.budget.MaxCalls != 16 || !slices.Equal(c.skills, []string{"a,b", "c"}) || !slices.Equal(c.attachments, []string{a, b}) ||
		c.requestID != "req-1" || c.timeout != 2*time.Second || c.upstream != "up" || c.model != "--" || c.effort != "low" {
		t.Fatalf("unexpected result: %+v, help=%v, ok=%v", c, help, ok)
	}
}

func TestPromptFlagHelpAndErrors(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"--help=false", "private-prompt"}, {"--max-calls=0", "--help"}} {
		if _, help, ok := parse(args); !help || ok {
			t.Errorf("parse(%q): help=%v, ok=%v", args, help, ok)
		}
	}
	for _, args := range [][]string{
		{"--ephemeral=maybe", "prompt"}, {"--ephemeral", "false", "prompt"},
		{"--retain-context=false", "history", "id"}, {"---model=x", "prompt"},
		{"-model=x", "prompt"}, {"--model", "--", "resume"}, {"--attach", "-c", "prompt"},
		{"--timeout=private", "--help"}, {"--attach= ", "--help"}, {"--model", "--help"},
		{"--"}, {"--model=x"},
	} {
		if _, help, ok := parse(args); help || ok {
			t.Errorf("parse(%q): help=%v, ok=%v", args, help, ok)
		}
	}
}

func TestPromptFlagErrorsStayPrivateAndDoNotRun(t *testing.T) {
	for _, args := range [][]string{
		{"--private-flag", "private-prompt"},
		{"--timeout=private-value", "private-prompt"},
		{"--model", "--private-value", "private-prompt"},
	} {
		var out, diag bytes.Buffer
		code := runWithSavedChat(args, &out, &diag, nil)
		if code != 2 || out.Len() != 0 || !bytes.Contains(diag.Bytes(), []byte("Usage: callosum")) || bytes.Contains(diag.Bytes(), []byte("private-")) {
			t.Errorf("run(%q): code=%d, stdout=%q, stderr=%q", args, code, out.String(), diag.String())
		}
	}
}
