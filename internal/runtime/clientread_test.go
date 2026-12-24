package runtime_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// A client reads saved work as typed views that encode to the documented
// JSON: multi-line text that looks like transcript labels stays exact, a
// run reads as an agent run without a grant, missing token usage stays
// null, and the changes of a file name the run that made them.
func TestClientReadViewsOfSavedWork(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	view, err := rt.ReadConversations(ctx)
	if err != nil || view.Version != runtime.ReadVersion || len(view.Conversations) != 0 {
		t.Fatalf("empty list = %+v, %v", view, err)
	}
	if got := encode(t, view); got != `{"version":1,"conversations":[]}` {
		t.Errorf("empty list encodes as %s", got)
	}

	prompt := "write a note\nuser: not a new turn\n\nassistant [completed]: nor this"
	reply := "done\nuser: still the answer\nassistant [failed]: also the answer"
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("w1", "write", `{"path":"note","content":"hello\n"}`))
		}
		return answer(reply)
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: prompt, Model: gateway.model()}, seen.observe)
	if err != nil {
		t.Fatal(err)
	}
	conv := seen.accepted(t).ConversationID

	list, err := rt.ReadConversations(ctx)
	if err != nil || len(list.Conversations) != 1 || list.Conversations[0].ID != conv || list.Conversations[0].State != "completed" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	shown, err := rt.ReadConversation(ctx, conv[:8])
	if err != nil || shown.ID != conv || len(shown.Turns) != 1 {
		t.Fatalf("conversation by prefix = %+v, %v", shown, err)
	}
	if turn := shown.Turns[0]; turn.Prompt != prompt || turn.Answer != reply || turn.Outcome != "completed" || turn.RunID != res.RunID {
		t.Errorf("turn = %+v", turn)
	} else if age := time.Since(turn.StartedAt); age < 0 || age > time.Minute {
		t.Errorf("the turn started at %v", turn.StartedAt)
	}
	var decoded struct {
		Turns []struct{ Prompt, Answer string }
	}
	if derr := json.Unmarshal([]byte(encode(t, shown)), &decoded); derr != nil || decoded.Turns[0].Prompt != prompt || decoded.Turns[0].Answer != reply {
		t.Errorf("encoded turn does not round-trip: %+v, %v", decoded, derr)
	}

	run, err := rt.ReadRun(ctx, res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r := run.Run
	if r.Outcome != "completed" || !r.Tools || r.LegacyGrant != nil || r.Recovery != nil || r.FinishedAt == nil || r.ConversationID != conv {
		t.Errorf("run = %+v", r)
	}
	if len(r.Requests) != 2 || r.Requests[0].InputTokens != nil {
		t.Errorf("requests = %+v, want two without reported usage", r.Requests)
	}
	if len(r.Operations) != 1 || r.Operations[0].Tool != "write" || r.Operations[0].Effect != "confirmed" {
		t.Errorf("operations = %+v", r.Operations)
	}
	if len(r.Changes) != 1 || r.Changes[0].Path != "note" || !r.Changes[0].Created || r.Changes[0].Before != nil || r.Changes[0].After.Size != 6 {
		t.Errorf("changes = %+v", r.Changes)
	}
	if req, op, ch := r.Requests[0].Seq, r.Operations[0].Seq, r.Changes[0].Seq; req >= op || op >= ch || ch >= r.Requests[1].Seq {
		t.Errorf("record order: request %d, operation %d, change %d, request %d", req, op, ch, r.Requests[1].Seq)
	}
	if len(r.Calls) != 1 || r.Calls[0].State != history.CallConfirmed || r.Calls[0].Path != "note" {
		t.Errorf("calls = %+v", r.Calls)
	}
	raw := encode(t, run)
	for _, part := range []string{`"version":1`, `"legacy_grant":null`, `"input_tokens":null`, `"recovery":null`, `"tools":true`, `"before":null`} {
		if !strings.Contains(raw, part) {
			t.Errorf("run JSON lacks %s: %s", part, raw)
		}
	}
	if strings.Contains(raw, "hello") {
		t.Errorf("run JSON holds file content: %s", raw)
	}

	changes, err := rt.ReadChanges(ctx, "note")
	if err != nil || len(changes.Changes) != 1 || changes.Changes[0].RunID != res.RunID || changes.Changes[0].ConversationID != conv || !changes.Changes[0].Created {
		t.Errorf("changes = %+v, %v", changes, err)
	}
	if none, err := rt.ReadChanges(ctx, "other"); err != nil || encode(t, none) != `{"version":1,"changes":[]}` {
		t.Errorf("unchanged file = %+v, %v", none, err)
	}
}

// Reading what does not exist, or a path outside the workspace, is an
// error and no view.
func TestClientReadRefusals(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	if _, err := rt.ReadConversation(ctx, "missing-conversation"); err == nil {
		t.Error("unknown conversation read without error")
	}
	if _, err := rt.ReadRun(ctx, "missing-run"); err == nil {
		t.Error("unknown run read without error")
	}
	if _, err := rt.ReadChanges(ctx, "../outside"); !errors.Is(err, runtime.ErrOutsideWorkspace) {
		t.Errorf("outside path: %v", err)
	}
	unset := runtime.New(runtime.Options{Workspace: t.TempDir()})
	if _, err := unset.ReadConversations(ctx); !errors.Is(err, runtime.ErrNoDataDir) {
		t.Errorf("no data directory: %v", err)
	}
}

func encode(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestConversationSeparatesCommentaryWithoutRetainingTools(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	const update = "Checking…"
	const final = "**Done**\n"
	gateway := newScripted(t, func(i int, _ wire.Request) string {
		if i < 2 {
			before, _, _ := strings.Cut(answer(update), `],"stopReason"`)
			return before + "," + callBlock("list", "list", `{}`) + `],"stopReason":"tool_calls"}`
		}
		return answer(final)
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "check", Model: gateway.model()}, seen.observe)
	if err != nil {
		t.Fatal(err)
	}
	view, err := rt.ReadConversation(t.Context(), seen.accepted(t).ConversationID)
	if err != nil || len(view.Turns) != 1 {
		t.Fatalf("read: %+v %v", view, err)
	}
	turn := view.Turns[0]
	if turn.Answer != update+update+final || len(turn.CommentaryEnds) != 2 || turn.CommentaryEnds[0] != len(update) || turn.CommentaryEnds[1] != 2*len(update) || turn.ElapsedMS == nil || len(turn.Activity) != 1 || turn.Activity[0] != "list" || res.FinalReply != final {
		t.Fatalf("got %+v, final %q", turn, res.FinalReply)
	}
}
