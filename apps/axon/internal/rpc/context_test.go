package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
)

func TestContextRPCReflectsTheLatestCompletedRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// Serve closes its input before flushing its output. Use independent
	// streams like stdin/stdout, not both sides of one duplex connection.
	input, writer := net.Pipe()
	reader, output := net.Pipe()
	defer func() { _ = reader.Close() }()
	done := make(chan error, 1)
	cwd := t.TempDir()
	go func() { done <- Serve(ctx, input, output, app.Options{Cwd: cwd}) }()
	c := NewClient(reader, writer)
	defer func() { _ = c.Close() }()
	params := json.RawMessage(fmt.Sprintf(`{"version":1,"config":{"storage_dir":%q,"scripted_model":{"replies":[{"blocks":[{"type":"text","text":"A scripted reply"}],"usage":{"input":31,"cache_read":101,"cache_write":23,"output":8}}]}}}`, t.TempDir()))
	if _, _, err := c.call(ctx, "hello", params); err != nil {
		t.Fatal(err)
	}
	before, err := c.Context(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.Tokens <= 0 || before.LastUsage != nil {
		t.Fatalf("before a prompt, want standing context but no provider usage: %+v", before)
	}
	op, err := c.Prompt(ctx, "What is already in context?", nil)
	if err != nil {
		t.Fatal(err)
	}
	finished := waitNote(t, c.Notifications(), func(n Notification) bool {
		return n.OpFinished != nil && n.OperationID == op
	})
	if finished.OpFinished.Outcome != "completed" {
		t.Fatalf("prompt failed: %+v", finished.OpFinished)
	}
	after, err := c.Context(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := (ContextUsage{Input: 31, CacheRead: 101, CacheWrite: 23}); after.LastUsage == nil || *after.LastUsage != want || after.Tokens != 163 {
		t.Fatalf("after the reply, want last usage %+v and 163 context tokens: %+v", want, after)
	}
	cats := map[string]ContextCategory{}
	for _, category := range after.Categories {
		cats[category.Name] = category
	}
	for _, want := range []string{"User messages", "Assistant messages"} {
		if cats[want].Tokens == 0 {
			t.Errorf("missing estimated tokens for %s: %+v", want, cats)
		}
	}
	if len(cats["System prompt"].Parts) == 0 || len(cats["Tools"].Parts) == 0 {
		t.Errorf("missing standing prompt or tool parts: %+v", cats)
	}
	// Keep reading until the server has flushed the reply and shut down.
	if err := c.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
