package main

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestPromptFlagBoundary(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		sub  string
		want []string
	}{
		{"separator forces prompt", []string{"--", "resume"}, "", []string{"resume"}},
		{"separator is a flag value", []string{"--model", "--", "resume", "id", "follow up"}, "resume", []string{"resume", "id", "follow up"}},
		{"value and separator", []string{"--model", "--", "--", "resume"}, "", []string{"resume"}},
		{"positionals stay literal", []string{"resume", "--context", "id"}, "resume", []string{"resume", "--context", "id"}},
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
	c, help, ok := parse([]string{"-ephemeral=t", "--ephemeral=F", "-max-calls=0x10", "--skill", "a,b", "--skill=c", "--attach=a,b", "--attach", "-c", "prompt"})
	a, err := filepath.Abs("a,b")
	if err != nil {
		t.Fatal(err)
	}
	b, err := filepath.Abs("-c")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || help || c.ephemeral || c.budget.MaxCalls != 16 || !slices.Equal(c.skills, []string{"a,b", "c"}) || !slices.Equal(c.attachments, []string{a, b}) {
		t.Fatalf("unexpected result: %+v, help=%v, ok=%v", c, help, ok)
	}
}

func TestPromptFlagHelpAndErrors(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"--help=false"}, {"--max-calls=0", "--help"}} {
		if _, help, ok := parse(args); !help || ok {
			t.Errorf("parse(%q): help=%v, ok=%v", args, help, ok)
		}
	}
	for _, args := range [][]string{
		{"--ephemeral=yes", "prompt"}, {"--ephemeral", "false", "prompt"},
		{"--retain-context=false", "history", "id"}, {"---model=x", "prompt"},
		{"--timeout=private", "--help"}, {"--attach= ", "--help"}, {"--model", "--help"},
	} {
		if _, help, ok := parse(args); help || ok {
			t.Errorf("parse(%q): help=%v, ok=%v", args, help, ok)
		}
	}
}
