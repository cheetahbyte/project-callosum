//go:build unix

package loginshell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func source(t *testing.T, script string) *Source {
	t.Helper()
	home := t.TempDir()
	shell := filepath.Join(home, "shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // G306: the fake has to run
		t.Fatal(err)
	}
	return &Source{Shell: func(context.Context) string { return shell }, Home: func() string { return home }, Timeout: 2 * time.Second}
}

func TestAgentEnvironmentPrefersTheHostAndKeepsOneValue(t *testing.T) {
	s := source(t, `export BOTH=login LOGIN_ONLY="two
lines" PATH=/tools:/usr/bin:/bin; eval "$4"`)
	t.Setenv("BOTH", "host")
	t.Setenv("PATH", "/usr/bin:relative:/venv/bin:/bin")
	env := s.AgentEnvironment(t.Context())
	for _, want := range []string{"BOTH=host", "LOGIN_ONLY=two\nlines", "PATH=/venv/bin:/tools:/usr/bin:/bin"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %q in %q", want, env)
		}
	}
	seen := map[string]bool{}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if seen[name] {
			t.Errorf("%s is set twice", name)
		}
		seen[name] = true
	}
}

func TestAgentEnvironmentSurvivesABrokenShellAndAsksOnce(t *testing.T) {
	s := source(t, `echo ran >> "$HOME/runs"; exit 1`)
	t.Setenv("PATH", "/usr/bin")
	t.Setenv("PROJECT_SETTING", "host")
	for range 2 {
		env := s.AgentEnvironment(t.Context())
		if !slices.Contains(env, "PATH="+FixedPATH) || !slices.Contains(env, "PROJECT_SETTING=host") {
			t.Fatalf("environment = %q", env)
		}
	}
	runs, err := os.ReadFile(filepath.Join(s.Home(), "runs"))
	if err != nil || string(runs) != "ran\n" {
		t.Errorf("runs = %q %v", runs, err)
	}
}

func TestACancelledLookupIsNotKept(t *testing.T) {
	s := source(t, `export LOGIN_ONLY=yes; eval "$4"`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.AgentEnvironment(ctx)
	if env := s.AgentEnvironment(t.Context()); !slices.Contains(env, "LOGIN_ONLY=yes") {
		t.Errorf("environment = %q", env)
	}
}
