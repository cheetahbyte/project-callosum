package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantInboxRendersMetadataOnly(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(int, wire.Request) string { return answer("private-answer", "") })
	gateway.setenv(t)

	var out, diag bytes.Buffer
	if code := assistantInbox(hostRuntime(), &out, &diag); code != 0 || out.String() != "No assistant work in this checkout.\n" || diag.Len() != 0 {
		t.Fatalf("empty inbox: status %d, stdout %q, stderr %q", code, &out, &diag)
	}
	if got := assistantOK(t, "inbox"); got != out.String() {
		t.Fatalf("inbox command = %q, want %q", got, out.String())
	}
	out.Reset()

	assistant := field(t, assistantOK(t, "create", "ada helper"), "assistant=")
	resp := field(t, assistantOK(t, "assign", "ada helper", "private-objective"), "responsibility=")
	assistantOK(t, "remember", "ada helper", "private-memory")
	const trigger = `test trigger "one"`
	assistantOK(t, "trigger", "--trigger-id", trigger, "--timeout", "30s", resp)
	rt := hostRuntime()
	items, err := rt.AssistantInbox(t.Context())
	if err != nil || len(items) != 1 {
		t.Fatalf("inbox fixture = %+v, %v; want one row", items, err)
	}
	item := items[0]
	if code := assistantInbox(rt, &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatalf("inbox: status %d, stdout %q, stderr %q", code, &out, &diag)
	}
	for _, part := range []string{"assistant=" + assistant, `name="ada helper"`, "responsibility=" + resp,
		fmt.Sprintf("trigger=%q", trigger), "triggered=", "run=" + item.RunID, "conversation=" + item.ConversationID,
		"outcome=completed", "live=false"} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("inbox lacks %q: %q", part, &out)
		}
	}
	if strings.Count(out.String(), "\n") != 1 || strings.Contains(out.String(), "private-") {
		t.Errorf("inbox should show exactly one line of metadata: %q", &out)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want only the one trigger", n)
	}
}

func TestAssistantInboxReadErrorLeavesStdoutEmpty(t *testing.T) {
	var out, diag bytes.Buffer
	if code := assistantInbox(runtime.New(runtime.Options{}), &out, &diag); code != 1 || out.Len() != 0 || !strings.Contains(diag.String(), "CALLOSUM_HOME") {
		t.Fatalf("inbox error: status %d, stdout %q, stderr %q", code, &out, &diag)
	}
}
