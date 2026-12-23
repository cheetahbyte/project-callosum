package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

func TestNestedAgentShellCannotStartAnotherConversation(t *testing.T) {
	binary := sessionBinary(t) // Build with the real Go cache before isolating HOME.
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	ws, err := localtools.OpenNative(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	command := fmt.Sprintf(`printf 'build ok'; %q --name Nested -- 'private prompt'`, binary)
	args, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ws.Call(t.Context(), "shell", args)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ExitCode       int `json:"exit_code"`
		Stdout, Stderr string
	}
	if err = json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	if out.Stdout != "build ok" || out.ExitCode != 2 || !strings.Contains(out.Stderr, "agent shell") || strings.Contains(out.Stderr, "private prompt") {
		t.Fatalf("expected shell command followed by safe refusal, got %+v", out)
	}
}
