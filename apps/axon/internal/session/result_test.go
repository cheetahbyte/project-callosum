package session

import (
	"errors"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestToolResult(t *testing.T) {
	l, _ := newLog(t)
	call := core.Block{Type: core.BlockToolCall, CallID: "call_1", Name: "bash"}
	for _, m := range []core.Message{
		{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "mentions call_1 in text"}}},
		{Role: core.RoleAssistant, Blocks: []core.Block{call}},
		{Role: core.RoleTool, CallID: "call_1", ToolName: "bash", Blocks: []core.Block{{Type: core.BlockText, Text: "first output"}}},
		{Role: core.RoleTool, CallID: "call_10", ToolName: "bash", Blocks: []core.Block{{Type: core.BlockText, Text: "other call"}}},
	} {
		if err := l.Append(Entry{Kind: KindMessage, Message: &m}); err != nil {
			t.Fatal(err)
		}
	}
	c, m, err := ToolResult(l.Path(), "call_1")
	if err != nil || m.Text() != "first output" || c.Name != "bash" {
		t.Fatalf("got %+v, %v, %v; want the bash call and first output", c, m, err)
	}
	if _, _, err := ToolResult(l.Path(), "call_2"); !errors.Is(err, ErrNoResult) {
		t.Errorf("missing call: err = %v", err)
	}
}
