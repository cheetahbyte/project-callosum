//go:build darwin || linux

package hosted_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	somawire "github.com/cheetahbyte/soma/pkg/wire"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func startCommandArgs(t *testing.T, command string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func awaitJob(ctx context.Context, t *testing.T, c *callosum.Client, state string) callosum.Job {
	t.Helper()
	for {
		jobs, err := c.Jobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) == 1 && jobs[0].State == state {
			return jobs[0]
		}
		select {
		case <-ctx.Done():
			t.Fatalf("jobs = %s, want one %s", dump(jobs), state)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func awaitTurns(ctx context.Context, t *testing.T, c *callosum.Client, conversation string, want int) []callosum.DetailedTurn {
	t.Helper()
	for {
		page, err := c.Turns(ctx, conversation, callosum.TurnsOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(page.Turns); n >= want && page.Turns[n-1].Outcome == "completed" {
			return page.Turns
		}
		select {
		case <-ctx.Done():
			t.Fatalf("turns = %s, want %d completed", dump(page), want)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestBackgroundCommandRunsBesideItsAgentAndReportsItsEnd(t *testing.T) {
	ctx := testCtx(t)
	hold := make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("c1", "start_command", startCommandArgs(t, "echo ready; until [ -f gate ]; do sleep 0.05; done; echo finished; exit 3"))
		case 1:
			s.toolCall("c2", "write", `{"path":"beside.txt","content":"edited"}`)
		case 2:
			if s.wait(hold) {
				s.answer("Server is up.")
			}
		default:
			s.answer(fmt.Sprintf("answer %d", n))
		}
	})
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "bg", Prompt: "Start it", Background: true, Retain: true}).Run
	job := awaitJob(ctx, t, c, "running")
	if job.RunID != run.RunID || len(job.Command) != 3 || !strings.Contains(job.Command[2], "echo ready") {
		t.Errorf("job = %s", dump(job))
	}
	for {
		if _, err := os.Stat(filepath.Join(e.workspace, "beside.txt")); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("the agent did not edit beside its command")
		}
		time.Sleep(20 * time.Millisecond)
	}
	awaitJob(ctx, t, c, "running")
	_, err := c.StartJob(ctx, callosum.StartJobRequest{RequestID: "other", Command: []string{"/usr/bin/true"}})
	wantCode(t, "a separate job beside the agent", err, callosum.CodeBusy)
	close(hold)
	awaitTurns(ctx, t, c, run.ConversationID, 1)

	next := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "next", Prompt: "Go on", ConversationID: run.ConversationID}).Run
	awaitTurns(ctx, t, c, run.ConversationID, 2)
	awaitJob(ctx, t, c, "running")
	if err = os.WriteFile(filepath.Join(e.workspace, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	turns := awaitTurns(ctx, t, e.open(ctx, callosum.Options{}), run.ConversationID, 3)
	last := turns[2]
	if turns[1].RunID != next.RunID || !strings.Contains(last.Prompt, "not user input") || !strings.Contains(last.Prompt, "exited with code 3") ||
		!strings.Contains(last.Prompt, "finished") || last.Answer != "answer 4" {
		t.Errorf("the end started %s", dump(last))
	}
	e.wantModelRequests(5)
}

func TestIdleNotificationKeepsItsOriginAfterARestart(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("c1", "start_command", startCommandArgs(t, "until [ -f gate ]; do sleep 0.05; done; echo finished"))
			return
		}
		s.answer("Done.")
	})
	h := e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "bg", Prompt: "Start it", Background: true}).Run
	awaitTurns(ctx, t, c, run.ConversationID, 1)
	if err := os.WriteFile(filepath.Join(e.workspace, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	notice := awaitTurns(ctx, t, c, run.ConversationID, 2)[1]
	publicStart(ctx, t, c, callosum.StartRequest{RequestID: "quote", Prompt: notice.Prompt, ConversationID: run.ConversationID})
	awaitTurns(ctx, t, c, run.ConversationID, 3)
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}

	e.serve(e.runtime(runtime.Seams{}))
	c = e.open(ctx, callosum.Options{})
	turns := awaitTurns(ctx, t, c, run.ConversationID, 3)
	conversation, err := c.Conversation(ctx, run.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if turns[2].Prompt != turns[1].Prompt || len(conversation.Turns) != 3 {
		t.Fatalf("turns = %s, conversation = %s", dump(turns), dump(conversation))
	}
	for i := range turns {
		if want := i == 1; turns[i].Notification != want || conversation.Turns[i].Notification != want {
			t.Errorf("turn %d is a notification: %t, in the conversation %t; want %t", i, turns[i].Notification, conversation.Turns[i].Notification, want)
		}
	}
	queue, err := c.Queue(ctx, run.ConversationID)
	if err != nil || len(queue.Messages) != 1 || !queue.Messages[0].Notification {
		t.Errorf("queue = %s, %v", dump(queue), err)
	}
}

func TestBackgroundCommandReportsToAWorkingAgent(t *testing.T) {
	ctx := testCtx(t)
	hold := make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("c1", "start_command", startCommandArgs(t, "echo quick"))
		case 1:
			if s.wait(hold) {
				s.toolCall("c2", "list", `{}`)
			}
		default:
			s.answer("Seen.")
		}
	})
	requests := make(chan somawire.Request, 8)
	e.f.request = func(r somawire.Request) { requests <- r }
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "bg", Prompt: "Run it", Background: true}).Run
	awaitJob(ctx, t, c, "exited")
	for {
		conversation, err := c.Conversation(ctx, run.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		if len(conversation.Turns) == 1 && len(conversation.Turns[0].Steering) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(hold)
	awaitTurns(ctx, t, c, run.ConversationID, 1)
	<-requests
	<-requests
	if got := dump((<-requests).Messages); !strings.Contains(got, "exited with code 0") || !strings.Contains(got, "quick") {
		t.Errorf("the working agent was sent %s", got)
	}
	time.Sleep(600 * time.Millisecond)
	e.wantModelRequests(3)
}

func TestBackgroundCommandEndingInsideABatchCancelsNoCall(t *testing.T) {
	ctx := testCtx(t)
	block := func(id, name, args string) string {
		return fmt.Sprintf(`{"type":"tool_call","callId":%q,"name":%q,"args":%s}`, id, name, args)
	}
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("c1", "start_command", startCommandArgs(t, "until [ -f gate ]; do sleep 0.05; done; echo finished"))
		case 1:
			s.raw(`{"done":true,"message":{"role":"assistant","blocks":[` +
				block("c2", "shell", startCommandArgs(t, "touch gate; until [ -f go ]; do sleep 0.05; done")) + "," +
				block("c3", "write", `{"path":"after.txt","content":"written"}`) + `],"stopReason":"tool_calls"}}`)
		default:
			s.answer("Done.")
		}
	})
	requests := make(chan somawire.Request, 8)
	e.f.request = func(r somawire.Request) { requests <- r }
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "bg", Prompt: "Run it", Background: true, Retain: true}).Run
	for {
		conversation, err := c.Conversation(ctx, run.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		if got := conversation.Turns; len(got) == 1 && len(got[0].Steering) == 1 {
			if !got[0].Steering[0].Notification {
				t.Errorf("the client sees the notice as user steering: %s", dump(got[0].Steering))
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := os.WriteFile(filepath.Join(e.workspace, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	awaitTurns(ctx, t, c, run.ConversationID, 1)
	if got, err := os.ReadFile(filepath.Join(e.workspace, "after.txt")); err != nil || string(got) != "written" {
		t.Errorf("the call after the notice left %q, %v", got, err)
	}
	publicStart(ctx, t, c, callosum.StartRequest{RequestID: "next", Prompt: "Go on", ConversationID: run.ConversationID})
	awaitTurns(ctx, t, c, run.ConversationID, 2)
	<-requests
	<-requests
	for _, which := range []string{"working agent", "next turn"} {
		got := dump((<-requests).Messages)
		if strings.Count(got, "exited with code 0") != 1 || strings.Contains(got, "from the user") || strings.Contains(got, "not started") {
			t.Errorf("the %s was sent %s", which, got)
		}
	}
	e.wantModelRequests(4)
}

func TestStoppedBackgroundCommandReportsNothing(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("c1", "start_command", startCommandArgs(t, "sleep 60"))
			return
		}
		s.answer("Started.")
	})
	offered := make(chan []string, 8)
	e.f.request = func(r somawire.Request) { offered <- toolNames(r) }
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "bg", Prompt: "Start it", Background: true}).Run
	awaitTurns(ctx, t, c, run.ConversationID, 1)
	if _, err := c.StopJob(ctx, awaitJob(ctx, t, c, "running").ID); err != nil {
		t.Fatal(err)
	}
	awaitJob(ctx, t, c, "stopped")
	time.Sleep(600 * time.Millisecond)
	e.wantModelRequests(2)
	if names := <-offered; !slices.Contains(names, "stop_command") || !slices.Contains(names, "command_output") {
		t.Errorf("offered = %v", names)
	}
	<-offered
	publicStart(ctx, t, c, callosum.StartRequest{RequestID: "plain", Prompt: "Plain", ConversationID: run.ConversationID})
	if names := <-offered; slices.Contains(names, "start_command") {
		t.Errorf("a run that did not opt in is offered %v", names)
	}
	_, err := c.Start(ctx, callosum.StartRequest{RequestID: "ro", Prompt: "x", Background: true, ReadOnly: true})
	wantCode(t, "read-only with background commands", err, callosum.CodeInvalidRequest)
}

func TestAgentReadsAndStopsItsOwnCommand(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	e.f.stream = func(s *somaSession) {
		s.start()
		last := ""
		if m := s.req.Messages[len(s.req.Messages)-1]; len(m.Blocks) > 0 {
			last = m.Blocks[0].Text
		}
		var view struct {
			ID    string `json:"command_id"`
			State string `json:"state"`
			Out   string `json:"output"`
		}
		_ = json.Unmarshal([]byte(last), &view)
		switch {
		case view.ID == "":
			s.toolCall("c1", "start_command", startCommandArgs(t, "echo ready; sleep 60"))
		case view.State == "stopped":
			s.answer("Stopped.")
		case strings.Contains(view.Out, "ready"):
			s.toolCall(fmt.Sprintf("stop-%d", len(s.req.Messages)), "stop_command", fmt.Sprintf(`{"command_id":%q}`, view.ID))
		default:
			time.Sleep(50 * time.Millisecond)
			s.toolCall(fmt.Sprintf("read-%d", len(s.req.Messages)), "command_output", fmt.Sprintf(`{"command_id":%q}`, view.ID))
		}
	}
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "own", Prompt: "Try it", Background: true}).Run
	if turns := awaitTurns(ctx, t, c, run.ConversationID, 1); turns[0].Answer != "Stopped." {
		t.Errorf("turn = %s", dump(turns[0]))
	}
	awaitJob(ctx, t, c, "stopped")
}
