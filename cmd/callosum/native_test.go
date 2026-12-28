package main

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// agentTools are the tools every agent run is offered (ADR 0011); a
// delegated lead is offered leadTools and a durable root durableTools.
var (
	agentTools   = []string{"list", "read", "find", "grep", "code", "write", "edit", "shell", "report_feedback"}
	leadTools    = append(slices.Clone(agentTools), "delegate", "delegation_result")
	durableTools = append(slices.Clone(leadTools), "attach_file")
)

// toolNames returns the sorted names of the tools a request offered.
func toolNames(req wire.Request) []string {
	var names []string
	for _, tool := range req.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// wantTools fails unless req offered exactly want.
func wantTools(t *testing.T, req wire.Request, want ...string) {
	t.Helper()
	want = slices.Sorted(slices.Values(want))
	if got := toolNames(req); !slices.Equal(got, want) {
		t.Errorf("offered tools %v, want %v", got, want)
	}
}

// TestRemovedToolFlagsAreUsageErrors: the former grant flags are unknown
// flags on every command that used to take them; nothing is sent.
func TestRemovedToolFlagsAreUsageErrors(t *testing.T) {
	_, home := workspace(t)
	p := newScripted(t, func(int, wire.Request) string { return answer("unexpected", "") })
	p.setenv(t)
	for _, flag := range []string{"--read-only", "--allow-write", "--allow-native"} {
		for _, args := range [][]string{
			{flag, "sensitive"},
			{"--ephemeral", flag, "sensitive"},
			{flag, "resume", "conv", "sensitive"},
			{flag, "handoff", "conv", "sensitive"},
		} {
			var out, diag bytes.Buffer
			code := run(args, &out, &diag)
			if code != 2 || out.Len() != 0 || !strings.Contains(diag.String(), "Usage:") || strings.Contains(diag.String(), "sensitive") ||
				strings.Contains(diag.String(), "unrestricted") {
				t.Errorf("%q: status %d stdout %q stderr %q", args, code, out.String(), diag.String())
			}
		}
	}
	if n := len(p.requests()); n != 0 {
		t.Fatalf("removed flags sent %d requests", n)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("a usage error touched the data directory: %v", err)
	}
}

// TestFlaglessRunWritesAndRunsShell: a prompt with no flag is an agent run
// offered every tool; its write and a harmless command take effect, the
// command's output reaches only the model and no native notice is shown.
func TestFlaglessRunWritesAndRunsShell(t *testing.T) {
	t.Chdir(t.TempDir())
	p := newScripted(t, func(n int, req wire.Request) string {
		wantTools(t, req, agentTools...)
		switch n {
		case 0:
			return calls("",
				callBlock("w", "write", `{"path":"note.txt","content":"written"}`),
				callBlock("s", "shell", `{"command":"printf marker > proof; printf private-output; exit 7"}`))
		case 1:
			msgs := req.Messages[len(req.Messages)-2:]
			if msgs[0].CallID != "w" || msgs[0].IsError {
				t.Errorf("write result = %+v", msgs[0])
			}
			var got struct {
				Status   string
				Stdout   string
				ExitCode int `json:"exit_code"`
			}
			if msgs[1].CallID != "s" || len(msgs[1].Blocks) == 0 || json.Unmarshal([]byte(msgs[1].Blocks[0].Text), &got) != nil ||
				got.Status != "exited" || got.Stdout != "private-output" || got.ExitCode != 7 {
				t.Errorf("shell result = %+v", msgs[1])
			}
		}
		return answer("finished", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	status := run([]string{"--ephemeral", "--timeout", "5s", "run test"}, &out, &diag)
	d := diag.String()
	if status != 0 || out.String() != "finished" || strings.Contains(d, "private-output") || !strings.Contains(d, "exit_code=7") ||
		!strings.Contains(d, `changed="note.txt"`) || strings.Contains(d, "unrestricted") {
		t.Fatalf("status=%d stdout=%q stderr=%q", status, out.String(), d)
	}
	for name, want := range map[string]string{"proof": "marker", "note.txt": "written"} {
		if got, err := os.ReadFile(name); err != nil || string(got) != want { //nolint:gosec // A fixed name in the test's temp directory.
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if len(p.requests()) != 2 {
		t.Fatalf("requests = %d", len(p.requests()))
	}
}
