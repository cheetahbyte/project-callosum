//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
)

// These tests cover what the command adds to the runtime's MCP support:
// the flag, its refusals, and what stderr and history show. The runtime
// behavior itself is tested in internal/mcp and internal/runtime.

func init() { mcptest.Main() }

// fakeDefinition writes a definition of the fake MCP server (this test
// binary) outside the workspace and returns its path and the server's log.
func fakeDefinition(t *testing.T) (path, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "server.log")
	def, err := json.Marshal(map[string]any{
		"name": "fake", "command": []string{os.Args[0]}, "call_timeout_seconds": 1,
		"env": map[string]string{mcptest.ModeEnv: mcptest.ModeDefault, mcptest.LogEnv: log},
	})
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "server.json")
	writeFile(t, path, string(def))
	return path, log
}

func TestMCPFlagIsRefusedBeforeAnythingIsSent(t *testing.T) {
	workspace(t)
	def, log := fakeDefinition(t)
	writeFile(t, "inside.json", `{"name":"fake","command":["/usr/bin/true"]}`)
	legacy := filepath.Join(t.TempDir(), "legacy.json")
	writeFile(t, legacy, `{"name":"fake","command":["/usr/bin/true"],"tools":["echo"]}`)
	p := newScripted(t, func(int, wire.Request) string { return answer("unexpected", "") })
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--mcp-server", legacy, "prompt"}, `"tools" is not supported`},
		{[]string{"--mcp-server", "inside.json", "prompt"}, "inside the workspace"},
		{[]string{"--ephemeral", "--mcp-server", filepath.Join(t.TempDir(), "absent.json"), "prompt"}, "cannot be found"},
		{[]string{"--mcp-server", " ", "prompt"}, "Usage:"},
		{[]string{"--mcp-server", def, "history", "some-run"}, "Usage:"},
		{[]string{"--mcp-server", def, "resume"}, "Usage:"},
		{[]string{"--mcp-server", def, "ask", "some-run", "question"}, "Usage:"},
		{[]string{"--mcp-server", def, "steer", "some-run", "message"}, "Usage:"},
	} {
		var out, diag bytes.Buffer
		if code := run(tc.args, &out, &diag); code != 2 || !strings.Contains(diag.String(), tc.want) || out.Len() != 0 {
			t.Errorf("%v: status %d stderr %q", tc.args, code, diag.String())
		}
	}
	if len(p.requests()) != 0 {
		t.Fatalf("%d requests were sent", len(p.requests()))
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("the server was started: %v", err)
	}
}

func TestEphemeralRunShowsMCPProgressWithoutPayloads(t *testing.T) {
	t.Chdir(t.TempDir())
	def, log := fakeDefinition(t)
	const private = "private-mcp-text-c41d"
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls("", callBlock("discover", "mcp_list", `{}`))
		case 1:
			return calls("", callBlock("use", "mcp_call", `{"tool":"echo","arguments":{"text":"`+private+`"}}`))
		}
		if got := lastMessage(req).Blocks[0].Text; !strings.Contains(got, private) {
			t.Errorf("the model did not get the tool result: %q", got)
		}
		return answer("finished", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	code := run([]string{"--ephemeral", "--timeout", "10s", "--mcp-server", def, "use the server"}, &out, &diag)
	if code != 0 || out.String() != "finished" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	lines := strings.Split(diag.String(), "\n")
	wantParts(t, lineFor(t, lines, "mcp_server=", "fake"), "definition_sha256=", "state=not_started")
	wantParts(t, lineFor(t, lines, "request=", "tool=mcp_list phase=finished"), "outcome=ok", "mcp_status=ok")
	wantParts(t, lineFor(t, lines, "request=", "tool=mcp_call phase=finished"), "outcome=ok", "mcp_status=ok", "mcp_tool=echo")
	for _, s := range []string{private, "Fake tool", def} {
		if strings.Contains(diag.String(), s) {
			t.Errorf("stderr shows %q", s)
		}
	}
	// Both runs of the command have ended: the server is gone.
	if b, err := os.ReadFile(log); err != nil || strings.Count(string(b), "start pid=") != 1 { //nolint:gosec // The test names its own log file.
		t.Fatalf("server log = %q, %v", b, err)
	}
}

func TestInteractiveFlagAttachesMCPToOrdinaryTurns(t *testing.T) {
	workspace(t)
	def, log := fakeDefinition(t)
	p := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls("", callBlock("interactive", "mcp_call", `{"tool":"echo","arguments":{"text":"interactive fixture"}}`))
		}
		if got := lastMessage(req).Blocks[0].Text; !strings.Contains(got, "interactive fixture") {
			t.Errorf("the model did not get the interactive tool result: %q", got)
		}
		return answer("done", "")
	})
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in")
	writeFile(t, inPath, "use the server\n")
	in, err := os.Open(inPath) //nolint:gosec // Test-owned input.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close() })
	out, err := os.CreateTemp(dir, "out-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	diag, err := os.CreateTemp(dir, "diag-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = diag.Close() })
	status := start([]string{"--interactive", "--mcp-server", def}, in, out, diag)
	b, readErr := os.ReadFile(diag.Name())
	if status != 0 || readErr != nil || len(p.requests()) != 2 || !strings.Contains(string(b), "mcp_status=ok") {
		t.Fatalf("exit %d, requests %d, diagnostics %q, read error %v", status, len(p.requests()), b, readErr)
	}
	if data, logErr := os.ReadFile(log); logErr != nil || !strings.Contains(string(data), "call:echo") { //nolint:gosec // Test-owned MCP log.
		t.Fatalf("server log = %q, %v", data, logErr)
	}
}

func TestDurableRunSavesMCPEffects(t *testing.T) {
	dir, home := workspace(t)
	def, log := fakeDefinition(t)
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("",
				callBlock("ok", "mcp_call", `{"tool":"record","arguments":{"note":"kept"}}`),
				callBlock("off", "mcp_call", `{"tool":"denied"}`),
				callBlock("lost", "mcp_call", `{"tool":"hang"}`),
				callBlock("after", "mcp_call", `{"tool":"record","arguments":{"note":"again"}}`))
		}
		return answer("finished", "")
	})
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "20s", "--mcp-server", def, "use the server"}, &out, &diag); code != 0 || out.String() != "finished" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	wantParts(t, lineFor(t, strings.Split(diag.String(), "\n"), "request=", "mcp_status=unknown"), "tool=mcp_call", "outcome=error", "mcp_tool=hang")

	lines := workLines(t, dir, home, field(t, diag.String(), "run="))
	wantParts(t, lineFor(t, lines, "operation ", `call="ok"`), "tool=mcp_call", "decision=allowed", "outcome=ok", "effect=untracked")
	wantParts(t, lineFor(t, lines, "operation ", `call="off"`), "outcome=error", "effect=untracked") // denied by the server
	wantParts(t, lineFor(t, lines, "operation ", `call="lost"`), "outcome=error", "effect=unknown")
	wantParts(t, lineFor(t, lines, "operation ", `call="after"`), "outcome=error", "effect=untracked")
	wantParts(t, lineFor(t, lines, "call ", `call="lost"`), "state=unknown")
	if strings.Contains(strings.Join(lines, "\n"), "legacy_grant") {
		t.Fatal("new runs must not record a grant")
	}

	// The call after the unknown one was not sent, and nothing ran twice.
	b, err := os.ReadFile(log) //nolint:gosec // The test names its own log file.
	if err != nil || strings.Count(string(b), "start pid=") != 1 || strings.Count(string(b), "call:") != 3 || strings.Contains(string(b), "again") {
		t.Fatalf("server log = %q, %v", b, err)
	}
}
