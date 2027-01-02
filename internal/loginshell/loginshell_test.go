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

func TestAgentEnvironmentWithholdsCredentialsAndAllowsOptIn(t *testing.T) {
	s := source(t, `export OPENAI_API_KEY=sk-login-secret-12345 GH_TOKEN=ghp_login_token_12345 GIT_AUTHOR_NAME=Ada KEYMAP=us SHORT_TOKEN=1234; eval "$4"`)
	t.Setenv("SSH_AUTH_SOCK", "/tmp/ssh.sock")
	t.Setenv("JAVA_HOME", "/jdk")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "aws-secret-value-9999")
	t.Setenv("SOMA_TOKEN", "soma-runtime-secret-8888")
	t.Setenv("CALLOSUM_HOME", "/private/callosum")
	t.Setenv("DB_PASSWORD", "db-pass-secret-7777")
	t.Setenv("NPM_AUTH", "npm-auth-secret-6666")
	t.Setenv("CUSTOM_KEY", "custom-key-secret-5555")

	res := s.AgentEnvironmentWith(t.Context(), []string{"GH_TOKEN", "SOMA_TOKEN", "CALLOSUM_HOME"})

	for _, want := range []string{
		"GH_TOKEN=ghp_login_token_12345",
		"SSH_AUTH_SOCK=/tmp/ssh.sock",
		"JAVA_HOME=/jdk",
		"GIT_AUTHOR_NAME=Ada",
		"KEYMAP=us",
	} {
		if !slices.Contains(res.Env, want) {
			t.Errorf("missing %q in %q", want, res.Env)
		}
	}
	for _, hidden := range []string{
		"OPENAI_API_KEY=",
		"AWS_SECRET_ACCESS_KEY=",
		"SOMA_TOKEN=",
		"CALLOSUM_HOME=",
		"DB_PASSWORD=",
		"NPM_AUTH=",
		"CUSTOM_KEY=",
		"SHORT_TOKEN=",
	} {
		for _, entry := range res.Env {
			if strings.HasPrefix(entry, hidden) {
				t.Errorf("credential %q leaked into env", entry)
			}
		}
	}
	for _, secret := range []string{
		"sk-login-secret-12345",
		"aws-secret-value-9999",
		"soma-runtime-secret-8888",
		"db-pass-secret-7777",
		"npm-auth-secret-6666",
		"custom-key-secret-5555",
	} {
		if !slices.Contains(res.Secrets, secret) {
			t.Errorf("missing withheld secret %q in %q", secret, res.Secrets)
		}
	}
	for _, excluded := range []string{"ghp_login_token_12345", "1234"} {
		if slices.Contains(res.Secrets, excluded) {
			t.Errorf("unexpected secret %q in %q", excluded, res.Secrets)
		}
	}
}

func TestRedactValuesReplacesLongestFirstAndIgnoresShort(t *testing.T) {
	in := "prefix super-secret-token-longer and super-secret and 1234567"
	got := RedactValues(in, []string{"super-secret", "super-secret-token-longer", "1234567"})
	want := "prefix [redacted] and [redacted] and 1234567"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
