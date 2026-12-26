//go:build darwin || linux

package hosted_test

import (
	"context"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// wantCode fails unless err is a refusal with code.
func wantCode(t *testing.T, what string, err error, code wire.ErrorCode) {
	t.Helper()
	if !client.IsCode(err, code) {
		t.Errorf("%s: error = %v, want %s", what, err, code)
	}
}

// listed returns the run IDs the host lists as active.
func listed(ctx context.Context, t *testing.T, c *client.Client) []string {
	t.Helper()
	runs, err := c.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := make([]string, 0, len(runs))
	for _, r := range runs {
		if r.Status == wire.StatusEnded {
			t.Errorf("List reported an ended run: %s", dump(r))
		}
		ids = append(ids, r.RunID)
	}
	return ids
}

// TestDurableConversationIsListedSteeredAndContinued: a client lists the
// host's ongoing work, steers it exactly once across a resend, cannot slip
// a second turn into the working conversation, and continues the same
// conversation once the run ended, also deduplicated by request ID.
func TestDurableConversationIsListedSteeredAndContinued(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		switch n {
		case 0:
			s.start()
			if s.wait(gate) {
				s.toolCall("w1", "write", `{"path":"note","content":"first\n"}`)
			}
		case 1:
			s.start()
			s.answer("Steered.")
		case 2:
			s.start()
			s.answer("Second turn.")
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	a, b := client.New(e.path), client.New(e.path)

	first := start(ctx, t, a, "req-first", "write the note")
	<-e.f.dispatched
	if ids := listed(ctx, t, b); len(ids) != 1 || ids[0] != first.RunID {
		t.Errorf("listed = %v, want [%s]", ids, first.RunID)
	}

	next := wire.StartRequest{RequestID: "req-next", Prompt: "now the second turn", ConversationID: first.ConversationID}
	_, err := b.Start(ctx, next)
	wantCode(t, "a turn while the conversation works", err, wire.CodeConversationBusy)

	steer := wire.SteerRequest{RequestID: "steer-1", Message: "steering-sentinel: change course"}
	steered, err := b.Steer(ctx, first.RunID, steer)
	if err != nil || steered.SteeringID == "" || steered.Duplicate {
		t.Fatalf("Steer = %s, %v; want new steering", dump(steered), err)
	}
	again, err := a.Steer(ctx, first.RunID, steer)
	if err != nil || again.SteeringID != steered.SteeringID || !again.Duplicate {
		t.Errorf("resent Steer = %s, %v; want the same steering, duplicate", dump(again), err)
	}

	o := follow(ctx, t, a, first.RunID, client.Latest()).connected(ctx)
	release(ctx, t, gate)
	frames, err := o.end(ctx)
	if err != nil {
		t.Fatalf("follow: %v", err)
	}
	wantEnded(t, fold(t, client.View{}, frames), first.RunID, "Steered.", "completed")
	var steeringIDs []string
	for _, f := range frames {
		if f.Event != nil && f.Event.Kind == wire.EventSteering {
			steeringIDs = append(steeringIDs, f.Event.Steering.ID)
		}
	}
	if len(steeringIDs) == 0 || steeringIDs[len(steeringIDs)-1] != steered.SteeringID {
		t.Errorf("steering events = %v, want %s", steeringIDs, steered.SteeringID)
	}
	if ids := listed(ctx, t, b); len(ids) != 0 {
		t.Errorf("listed after the end = %v, want none", ids)
	}
	_, err = b.Steer(ctx, first.RunID, wire.SteerRequest{RequestID: "steer-2", Message: "too late"})
	wantCode(t, "steering an ended run", err, wire.CodeNotSteerable)
	_, err = b.Steer(ctx, "no-such-run", wire.SteerRequest{RequestID: "steer-3", Message: "nobody"})
	wantCode(t, "steering an unknown run", err, wire.CodeUnknownRun)

	// The refused request ID is free again: the same request now continues.
	cont, err := b.Start(ctx, next)
	if err != nil || cont.Duplicate || cont.Run.ConversationID != first.ConversationID || cont.Run.RunID == first.RunID {
		t.Fatalf("continuation = %s, %v; want a new run of %s", dump(cont), err, first.ConversationID)
	}
	cframes, err := follow(ctx, t, b, cont.Run.RunID, client.Latest()).end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, fold(t, client.View{}, cframes), cont.Run.RunID, "Second turn.", "completed")
	dup, err := a.Start(ctx, next)
	if err != nil || !dup.Duplicate || dup.Run.RunID != cont.Run.RunID {
		t.Errorf("resent continuation = %s, %v; want run %s, duplicate", dump(dup), err, cont.Run.RunID)
	}
	moved := next
	moved.ConversationID = ""
	_, err = a.Start(ctx, moved)
	wantCode(t, "the request ID without its conversation", err, wire.CodeRequestConflict)
	_, err = a.Start(ctx, wire.StartRequest{RequestID: "req-unknown", Prompt: "p", ConversationID: "no-such-conversation"})
	wantCode(t, "an unknown conversation", err, wire.CodeInvalidRequest)

	turns, err := rt.Turns(ctx, first.ConversationID)
	if err != nil || len(turns) != 2 || turns[0].RunID != first.RunID || turns[1].RunID != cont.Run.RunID {
		t.Errorf("turns = %+v, %v; want the two runs in order", turns, err)
	}
	rec, err := rt.RunRecord(ctx, first.RunID)
	if err != nil || len(rec.Steering) != 1 || rec.Steering[0].ID != steered.SteeringID || rec.Steering[0].State != "delivered" {
		t.Errorf("steering record = %+v, %v; want one delivered", rec.Steering, err)
	}
	e.wantModelRequests(3)
	wantNoSecrets(t, map[string]string{"steered": dump(steered), "frames": dump(frames)}, e.secrets(steer.Message)...)
}

func TestInMemoryHostHasNoConversationsOrSteering(t *testing.T) {
	ctx := testCtx(t)
	path, f, gate := setup(t, hosted.Options{}, []string{"held"})
	c := client.New(path)
	_, err := c.Start(ctx, wire.StartRequest{RequestID: "req-conv", Prompt: "p", ConversationID: "c1"})
	wantCode(t, "a conversation on an in-memory host", err, wire.CodeInvalidRequest)
	_, err = c.Start(ctx, wire.StartRequest{RequestID: "req-model", Prompt: "p", Model: "other-model"})
	if !client.IsCode(err, wire.CodeInvalidRequest) {
		t.Fatalf("a model selection on an in-memory host: error = %v, want %s", err, wire.CodeInvalidRequest)
	}

	_, err = c.Start(ctx, wire.StartRequest{RequestID: "req-skill", Prompt: "p", Skill: "release"})
	wantCode(t, "skill selection on an in-memory host", err, wire.CodeInvalidRequest)
	_, err = c.Start(ctx, wire.StartRequest{RequestID: "req-attach", Prompt: "p", Attachments: []string{"/etc/hosts"}})
	wantCode(t, "attachments on an in-memory host", err, wire.CodeInvalidRequest)

	run := start(ctx, t, c, "req-1", "p")
	<-f.dispatched
	if ids := listed(ctx, t, c); len(ids) != 1 || ids[0] != run.RunID {
		t.Errorf("listed = %v, want [%s]", ids, run.RunID)
	}
	_, err = c.Steer(ctx, run.RunID, wire.SteerRequest{RequestID: "s1", Message: "m"})
	wantCode(t, "steering an in-memory run", err, wire.CodeNotSteerable)
	o := follow(ctx, t, c, run.RunID, client.Latest())
	release(ctx, t, gate)
	release(ctx, t, gate)
	if _, err := o.end(ctx); err != nil {
		t.Fatal(err)
	}
	if ids := listed(ctx, t, c); len(ids) != 0 {
		t.Errorf("listed after the end = %v", ids)
	}
}
