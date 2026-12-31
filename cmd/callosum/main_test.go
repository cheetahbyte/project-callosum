package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnsupportedInput(t *testing.T) {
	var out, stderr bytes.Buffer
	status := run([]string{"--unknown", "private prompt"}, &out, &stderr)
	if status != 2 || out.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "private prompt") {
		t.Fatalf("status %d, output %q, stderr %q", status, out.String(), stderr.String())
	}
}

func TestConfigurationErrors(t *testing.T) {
	t.Setenv("SOMA_TOKEN", "")
	t.Setenv("SOMA_URL", "http://127.0.0.1:1")
	t.Setenv("SOMA_UPSTREAM", "fixture")
	t.Setenv("SOMA_MODEL", "fixture")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--ephemeral", "sensitive"}, "SOMA_TOKEN"},
		{[]string{"--ephemeral", "--timeout", "0", "sensitive"}, "timeout"},
		{[]string{"--ephemeral", "--timeout", "sensitive", "prompt"}, "Usage:"},
		{[]string{"--ephemeral", " "}, "Usage:"},
	} {
		var out, stderr bytes.Buffer
		status := run(tc.args, &out, &stderr)
		if status != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), tc.want) || strings.Contains(stderr.String(), "sensitive") {
			t.Errorf("%q: status %d, output %q, stderr %q", tc.args, status, out.String(), stderr.String())
		}
	}
}

func TestEphemeralStream(t *testing.T) {
	t.Chdir(t.TempDir()) // an ephemeral prompt is an agent run in the current directory
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/stream" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("unexpected request or missing authentication")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Soma-Protocol", "2")
		w.Header().Set("Content-Type", "application/x-ndjson")
		if _, err := io.WriteString(w, `{"stream":"cli-test"}
{"delta":{"kind":"text","text":"answer"}}
{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":"answer"}],"stopReason":"stop"}}
`); err != nil {
			t.Errorf("write fixture response: %v", err)
		}
	}))
	defer server.Close()
	t.Setenv("SOMA_URL", server.URL)
	t.Setenv("SOMA_TOKEN", "fixture-token")
	t.Setenv("SOMA_MODEL", "fixture-model")
	t.Setenv("SOMA_UPSTREAM", "fixture")
	var out, stderr bytes.Buffer
	status := run([]string{"--ephemeral", "--timeout", "5s", "sensitive prompt"}, &out, &stderr)
	if status != 0 || out.String() != "answer" || !strings.Contains(stderr.String(), "completed") {
		t.Fatalf("status %d, output %q, stderr %q", status, out.String(), stderr.String())
	}
	for _, private := range []string{"fixture-token", "sensitive prompt", "answer"} {
		if strings.Contains(stderr.String(), private) {
			t.Errorf("diagnostics leaked %q", private)
		}
	}
}

func writeFixtureLine(t *testing.T, w http.ResponseWriter, line string) {
	t.Helper()
	if _, err := fmt.Fprintln(w, line); err != nil {
		t.Errorf("write fixture response: %v", err)
	}
}

func TestHelp(t *testing.T) {
	var out, stderr bytes.Buffer
	status := run([]string{"--help"}, &out, &stderr)
	if status != 0 || !strings.Contains(out.String(), "Usage: callosum") || stderr.Len() != 0 {
		t.Fatalf("status %d, output %q, stderr %q", status, out.String(), stderr.String())
	}
	for _, want := range []string{"Chat", "resume", "Management", "workspace", "Runtime", "read", "--model", "--worktree"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help does not list %q", want)
		}
	}
}
