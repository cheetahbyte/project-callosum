package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestReadInboxEmpty(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	var out, diag bytes.Buffer
	if code := run([]string{"read", "inbox"}, &out, &diag); code != 0 || out.String() != "{\"version\":1,\"items\":[]}\n" || diag.Len() != 0 {
		t.Fatalf("read inbox: status %d, stdout %q, stderr %q", code, &out, &diag)
	}
}

func TestReadInboxCompletedMetadata(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(int, wire.Request) string { return answer("private-answer", "") })
	gateway.setenv(t)
	assistant := field(t, assistantOK(t, "create", "ada"), "assistant=")
	responsibility := field(t, assistantOK(t, "assign", "ada", "private-objective"), "responsibility=")
	assistantOK(t, "remember", "ada", "private-memory")
	assistantOK(t, "trigger", "--trigger-id", "trigger-one", "--timeout", "30s", responsibility)
	items, err := hostRuntime().AssistantInbox(t.Context())
	if err != nil || len(items) != 1 {
		t.Fatalf("fixture: %+v, %v", items, err)
	}
	var out, diag bytes.Buffer
	if code := run([]string{"read", "inbox"}, &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatalf("read inbox: %d %q %q", code, &out, &diag)
	}
	var view struct {
		Version int              `json:"version"`
		Items   []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(out.Bytes(), &view); err != nil || view.Version != 1 || len(view.Items) != 1 {
		t.Fatalf("JSON = %q, %v", &out, err)
	}
	row := view.Items[0]
	want := map[string]any{"assistant_id": assistant, "assistant_name": "ada", "responsibility_id": responsibility, "trigger_id": "trigger-one", "triggered": items[0].TriggeredAt.UTC().Format(time.RFC3339Nano), "run_id": items[0].RunID, "conversation_id": items[0].ConversationID, "outcome": "completed", "live": false}
	if len(row) != len(want) {
		t.Fatalf("unexpected fields: %+v", row)
	}
	for key, value := range want {
		if row[key] != value {
			t.Errorf("%s = %v, want %v", key, row[key], value)
		}
	}
	if strings.Contains(out.String(), "private-") || len(gateway.requests()) != 1 {
		t.Fatalf("read disclosed content or invoked model: %q", &out)
	}
}

func TestReadInboxErrorLeavesStdoutEmpty(t *testing.T) {
	var out, diag bytes.Buffer
	if code := readJSON(runtime.New(runtime.Options{}), []string{"inbox"}, &out, &diag); code != 1 || out.Len() != 0 || diag.Len() == 0 {
		t.Fatalf("read inbox error: %d %q %q", code, &out, &diag)
	}
}
