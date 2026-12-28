package runtime_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// The timeline lists the saved runs of the workspace across conversations
// from the store, newest first, each linked to its conversation with its
// status and changes. It is the same from a runtime that never ran
// anything (a client opened later), and it holds no other workspace's runs.
func TestClientReadTimelineAcrossConversations(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	ctx := t.Context()
	empty, err := rt.ReadTimeline(ctx)
	if err != nil || encode(t, empty) != `{"version":1,"runs":[],"truncated":false}` {
		t.Fatalf("empty timeline = %s, %v", encode(t, empty), err)
	}

	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if strings.Contains(lastText(req), "write two files") {
			return calls(callBlock("w1", "write", `{"path":"a.txt","content":"one\n"}`), callBlock("w2", "write", `{"path":"b.txt","content":"two\n"}`))
		}
		return answer("plain")
	})
	run := func(r runtime.Request) (runtime.Accepted, inference.Result) {
		t.Helper()
		var seen events
		r.Model = gateway.model()
		res, runErr := rt.Run(deadline(t), r, seen.observe)
		if runErr != nil {
			t.Fatal(runErr)
		}
		return seen.accepted(t), res
	}
	firstAcc, first := run(runtime.Request{Prompt: "write two files"})
	secondAcc, second := run(runtime.Request{Prompt: "just talk"})
	followAcc, follow := run(runtime.Request{Prompt: "talk again", Conversation: firstAcc.ConversationID})
	if firstAcc.ConversationID == secondAcc.ConversationID || followAcc.ConversationID != firstAcc.ConversationID {
		t.Fatalf("conversations: %s %s %s", firstAcc.ConversationID, secondAcc.ConversationID, followAcc.ConversationID)
	}

	// Another workspace of the same data directory keeps its own timeline.
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	foreign := runtime.New(runtime.Options{DataDir: dataDir, Workspace: other})
	if _, err = foreign.Run(deadline(t), runtime.Request{Prompt: "elsewhere", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}

	// A fresh runtime on the same data directory sees the same history.
	reader := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	view, err := reader.ReadTimeline(ctx)
	if err != nil || view.Version != runtime.ReadVersion || view.Truncated {
		t.Fatalf("timeline = %+v, %v", view, err)
	}
	var ids []string
	for _, r := range view.Runs {
		ids = append(ids, r.RunID)
	}
	if want := []string{follow.RunID, second.RunID, first.RunID}; strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("runs = %v, want newest first %v", ids, want)
	}
	byRun := map[string]runtime.TimelineItem{}
	for _, r := range view.Runs {
		byRun[r.RunID] = r
	}
	if r := byRun[first.RunID]; r.ConversationID != firstAcc.ConversationID || r.Status != "completed" || r.Changes != 2 || r.Unknown != 0 ||
		strings.Join(r.Paths, ",") != "a.txt,b.txt" || !r.Tools || r.FinishedAt == nil || r.Live {
		t.Errorf("first run = %+v", r)
	}
	if r := byRun[second.RunID]; r.ConversationID != secondAcc.ConversationID || r.Changes != 0 || len(r.Paths) != 0 {
		t.Errorf("second run = %+v", r)
	}
	if r := byRun[follow.RunID]; r.ConversationID != followAcc.ConversationID || r.Status != "completed" {
		t.Errorf("continuation = %+v", r)
	}
	raw := encode(t, view)
	for _, part := range []string{`"paths":[]`, `"side_kind":""`, `"version":1`} {
		if !strings.Contains(raw, part) {
			t.Errorf("timeline JSON lacks %s: %s", part, raw)
		}
	}
	if strings.Contains(raw, "one") && strings.Contains(raw, "just talk") {
		t.Errorf("timeline JSON holds prompts or content: %s", raw)
	}
	var decoded struct{ Runs []struct{ Status string } }
	if json.Unmarshal([]byte(raw), &decoded) != nil || len(decoded.Runs) != 3 {
		t.Errorf("timeline does not decode: %s", raw)
	}
}

// A run that died is shown as the recovery decision says, a live run as
// unfinished and live, neither as a failure or success.
func TestClientReadTimelineShowsDeadAndLiveRuns(t *testing.T) {
	crashing := runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(lifeCrash{})
		}
	}}
	crashed, workspace, dataDir := host(t, crashing)
	g := lifeNewGate()
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls(callBlock("l1", "list", `{"path":"."}`))
		}
		return lifeStep(g)(n, req)
	})
	var dead events
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the barrier's crash", r)
			}
		}()
		_, runErr := crashed.Run(deadline(t), runtime.Request{Prompt: "list the files", Model: gateway.model()}, dead.observe)
		t.Fatalf("run returned %v instead of crashing", runErr)
	}()
	deadRun := dead.accepted(t).RunID

	// Before any sweep the dead run reads as unfinished, not live.
	owner := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	view, err := owner.ReadTimeline(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r := timelineRun(view, deadRun); r.Status != "unfinished" || r.Live {
		t.Errorf("dead run before recovery = %+v, want unfinished and not live", r)
	}
	chat, err := owner.ReadConversation(t.Context(), dead.accepted(t).ConversationID)
	if err != nil || len(chat.Turns) != 1 || chat.Turns[0].Progress != nil {
		t.Fatalf("dead chat must not show activity: %+v, %v", chat, err)
	}
	// Starting the next run sweeps the dead one and records its decision.
	live := lifeStart(t, owner, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	liveRun := live.seen.accepted(t).RunID
	chat, err = owner.ReadConversation(t.Context(), live.seen.accepted(t).ConversationID)
	if err != nil || len(chat.Turns) != 1 || chat.Turns[0].Progress == nil || !chat.Turns[0].Progress.Requesting || chat.Turns[0].Progress.LastActivity.Before(chat.Turns[0].StartedAt) {
		t.Fatalf("live chat must show the pending request: %+v, %v", chat, err)
	}
	threads, err := owner.ReadThreads(t.Context())
	if err != nil || len(threads.Threads) != 2 {
		t.Fatalf("threads: %+v %v", threads, err)
	}
	for _, thread := range threads.Threads {
		if thread.ID == live.seen.accepted(t).ConversationID {
			if !strings.Contains(encode(t, thread), `"requesting":true`) {
				t.Errorf("live activity missing from %s", encode(t, thread))
			}
		} else if strings.Contains(encode(t, thread), `"progress"`) {
			t.Errorf("dead thread has progress: %s", encode(t, thread))
		}
	}
	if view, err = owner.ReadTimeline(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r := timelineRun(view, liveRun); r.Status != "unfinished" || !r.Live || r.FinishedAt != nil {
		t.Errorf("live run = %+v", r)
	}
	if r := timelineRun(view, deadRun); r.Status != "interrupted" || r.Live || r.FinishedAt != nil || r.Unknown != 1 {
		t.Errorf("dead run = %+v, want interrupted with its unsettled operation unknown", r)
	}
}

func timelineRun(view runtime.TimelineView, id string) runtime.TimelineItem {
	for _, r := range view.Runs {
		if r.RunID == id {
			return r
		}
	}
	return runtime.TimelineItem{}
}
