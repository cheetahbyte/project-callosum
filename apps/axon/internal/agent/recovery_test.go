package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

type recoveryProvider struct {
	replies []core.Message
	calls   int
}

func (p *recoveryProvider) Stream(_ context.Context, _ core.Request, _ func(core.Delta)) (core.Message, error) {
	i := p.calls
	p.calls++
	if i >= len(p.replies) {
		return core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}, nil
	}
	return p.replies[i], nil
}

func TestStopLengthTextContinues(t *testing.T) {
	log := session.Create(t.TempDir(), t.TempDir(), "")
	p := &recoveryProvider{replies: []core.Message{
		{Role: core.RoleAssistant, StopReason: core.StopLength, Blocks: []core.Block{{Type: core.BlockText, Text: "part 1"}}},
		{Role: core.RoleAssistant, StopReason: core.StopEnd, Blocks: []core.Block{{Type: core.BlockText, Text: "part 2"}}},
	}}
	a := New(Options{Provider: p, Model: "m", Log: log})
	if err := a.Run(t.Context(), core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "go"}}}); err != nil {
		t.Fatal(err)
	}
	if p.calls != 2 {
		t.Fatalf("calls = %d, want 2 (auto-continued after StopLength)", p.calls)
	}
}

func TestEmptyReplyRetriesOnce(t *testing.T) {
	log := session.Create(t.TempDir(), t.TempDir(), "")
	p := &recoveryProvider{replies: []core.Message{
		{Role: core.RoleAssistant, StopReason: core.StopEnd},
		{Role: core.RoleAssistant, StopReason: core.StopEnd, Blocks: []core.Block{{Type: core.BlockText, Text: "actual answer"}}},
	}}
	a := New(Options{Provider: p, Model: "m", Log: log})
	if err := a.Run(t.Context(), core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "go"}}}); err != nil {
		t.Fatal(err)
	}
	if p.calls != 2 {
		t.Fatalf("calls = %d, want 2 (retried once after empty reply)", p.calls)
	}
}

func TestCountErrorLoop(t *testing.T) {
	a := New(Options{})
	if msg := a.countErrorLoop("edit", `{"path":"a"}`, true); msg != "" {
		t.Fatalf("1st failure nudged: %q", msg)
	}
	if msg := a.countErrorLoop("edit", `{"path":"a"}`, true); msg != "" {
		t.Fatalf("2nd failure nudged: %q", msg)
	}
	if msg := a.countErrorLoop("edit", `{"path":"a"}`, true); !strings.Contains(msg, "failed 3 times") {
		t.Fatalf("3rd identical failure = %q", msg)
	}
	// Success resets counters.
	if msg := a.countErrorLoop("edit", `{"path":"a"}`, false); msg != "" {
		t.Fatalf("success nudged: %q", msg)
	}
	// 5 distinct consecutive errors trigger general nudge.
	for i := 1; i <= 4; i++ {
		if msg := a.countErrorLoop("bash", string(rune('a'+i)), true); msg != "" {
			t.Fatalf("failure %d nudged early: %q", i, msg)
		}
	}
	if msg := a.countErrorLoop("bash", "z", true); !strings.Contains(msg, "5 consecutive tool calls") {
		t.Fatalf("5th consecutive failure = %q", msg)
	}
}
