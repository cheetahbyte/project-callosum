package runtime_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// done is a gateway whose every request completes with "done".
func done(t *testing.T) *scripted {
	t.Helper()
	return newScripted(t, func(int, wire.Request) string { return answer("done") })
}

// reopen returns a new Runtime on the data directory and workspace of a
// host, as a later process would have.
func reopen(dataDir, workspace string) *runtime.Runtime {
	return runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
}

// promptOf returns the prompt of the first request of a run.
func promptOf(req wire.Request) string {
	var b strings.Builder
	for _, block := range req.Messages[0].Blocks {
		b.WriteString(block.Text)
	}
	return b.String()
}

func createAssistant(t *testing.T, rt *runtime.Runtime, name string) runtime.Assistant {
	t.Helper()
	a, err := rt.CreateAssistant(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func assign(t *testing.T, rt *runtime.Runtime, assistantID, objective string) runtime.Responsibility {
	t.Helper()
	r, err := rt.Assign(t.Context(), assistantID, objective)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func remember(t *testing.T, rt *runtime.Runtime, assistantID, responsibilityID, text string) runtime.Memory {
	t.Helper()
	m, err := rt.Remember(t.Context(), assistantID, responsibilityID, text)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func inspectAssistant(t *testing.T, rt *runtime.Runtime, id string) runtime.AssistantView {
	t.Helper()
	v, err := rt.InspectAssistant(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// trigger triggers responsibilityID on gateway and expects a completed run.
func trigger(t *testing.T, rt *runtime.Runtime, gateway *scripted, responsibilityID, triggerID string) runtime.AssistantWork {
	t.Helper()
	w, res, err := rt.Trigger(deadline(t), responsibilityID, runtime.TriggerOptions{TriggerID: triggerID, Model: gateway.model()})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("trigger %s: %+v, %v", triggerID, res, err)
	}
	return w
}

func memoryTexts(ms []runtime.Memory) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.ID + "=" + m.Text
	}
	return out
}

// Acceptance: Restart.
func TestAssistantSurvivesRestartAndItsTriggerIsOneAttributableRun(t *testing.T) {
	first, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, first, "ada")
	general := remember(t, first, a.ID, "", "prefers small commits")
	r := assign(t, first, a.ID, "keep the test suite green")
	scoped := remember(t, first, a.ID, r.ID, "the flaky test is TestClock")

	second := reopen(dataDir, workspace)
	got, err := second.AssistantByName(t.Context(), "ada")
	if err != nil || got.ID != a.ID {
		t.Fatalf("assistant after restart = %+v, %v; want ID %s", got, err, a.ID)
	}
	v := inspectAssistant(t, second, a.ID)
	if len(v.Responsibilities) != 1 || v.Responsibilities[0].ID != r.ID || v.Responsibilities[0].Objective != r.Objective || v.Responsibilities[0].Ended() {
		t.Fatalf("responsibilities after restart = %+v", v.Responsibilities)
	}
	if got, want := memoryTexts(v.Memory), memoryTexts([]runtime.Memory{general}); !slices.Equal(got, want) {
		t.Fatalf("assistant memory = %q, want %q", got, want)
	}
	if got, want := memoryTexts(v.Responsibilities[0].Memory), memoryTexts([]runtime.Memory{scoped}); !slices.Equal(got, want) {
		t.Fatalf("responsibility memory = %q, want %q", got, want)
	}

	gateway := done(t)
	var seen events
	w, res, err := second.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: "t1", Model: gateway.model(), Observe: seen.observe})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("trigger: %+v, %v", res, err)
	}
	accepted := seen.accepted(t)
	if w.ID != "t1" || w.RunID != accepted.RunID || w.ConversationID != accepted.ConversationID || w.Outcome != "completed" {
		t.Fatalf("trigger work = %+v, accepted %+v", w, accepted)
	}

	third := reopen(dataDir, workspace)
	v = inspectAssistant(t, third, a.ID)
	work := v.Responsibilities[0].Work
	if len(work) != 1 {
		t.Fatalf("work after restart = %+v, want one trigger", work)
	}
	got1 := work[0]
	if got1.ID != "t1" || got1.AssistantID != a.ID || got1.ResponsibilityID != r.ID || got1.RunID != accepted.RunID ||
		got1.ConversationID != accepted.ConversationID || got1.Outcome != "completed" || got1.TriggeredAt.IsZero() {
		t.Fatalf("work = %+v", got1)
	}
	rec, err := third.RunRecord(t.Context(), got1.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Outcome != "completed" || rec.ConversationID != got1.ConversationID || rec.ClientRequest != runtime.TriggerRequestPrefix+"t1" || !rec.Tools {
		t.Fatalf("run record = outcome %q conversation %s request %q tools %v", rec.Outcome, rec.ConversationID, rec.ClientRequest, rec.Tools)
	}
}

// Acceptance: the triggered run is ordinary work of the runtime.
func TestTriggeredRunIsAnOrdinaryAgentRunInSharedHistory(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage new issues")
	remember(t, rt, a.ID, "", "label bugs with kind/bug")
	remember(t, rt, a.ID, r.ID, "issues older than a week are stale")
	gateway := done(t)
	w := trigger(t, rt, gateway, r.ID, "")
	if w.ID == "" || w.RunID == "" {
		t.Fatalf("work = %+v", w)
	}

	convs, err := rt.Conversations(t.Context())
	if err != nil || len(convs) != 1 || convs[0].ID != w.ConversationID || convs[0].State != "completed" {
		t.Fatalf("conversations = %+v, %v", convs, err)
	}
	turns, err := rt.Turns(t.Context(), w.ConversationID)
	if err != nil || len(turns) != 1 || turns[0].RunID != w.RunID || turns[0].Answer != "done" {
		t.Fatalf("turns = %+v, %v", turns, err)
	}
	reqs := gateway.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	prompt := promptOf(reqs[0])
	for _, want := range []string{`"ada"`, a.ID, r.ID, "triage new issues", "label bugs with kind/bug", "issues older than a week are stale"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	// No new authority: exactly the tools of any durable agent run.
	if got := toolNames(reqs[0]); !slices.Equal(got, rootTools) {
		t.Errorf("tools = %v, want %v", got, rootTools)
	}
}

// filesContain reports whether a database file in dataDir holds needle.
func filesContain(t *testing.T, dataDir, needle string) bool {
	t.Helper()
	for _, name := range []string{"history.db", "history.db-wal", "history.db-shm"} {
		b, err := os.ReadFile(filepath.Join(dataDir, name)) //nolint:gosec // G304: a fixed file name in the test's data directory
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(needle)) {
			return true
		}
	}
	return false
}

// Acceptance: Scoped memory.
func TestTriggerSendsOnlyInScopeMemoryAndForgottenTextLeavesTheFile(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	alpha := assign(t, rt, a.ID, "objective alpha")
	bravo := assign(t, rt, a.ID, "objective bravo")
	remember(t, rt, a.ID, "", "global-note-3141")
	remember(t, rt, a.ID, alpha.ID, "alpha-note-2718")
	remaining := remember(t, rt, a.ID, bravo.ID, "bravo-secret-1618")
	small := "zebra-quartz-7731"
	large := strings.Repeat("okapi-marble-4410 ", 200)
	forgotten := []runtime.Memory{remember(t, rt, a.ID, alpha.ID, small), remember(t, rt, a.ID, "", large)}
	if filesContain(t, dataDir, small) || filesContain(t, dataDir, "okapi-marble-4410") {
		t.Fatal("new Markdown note text was copied into SQLite")
	}
	for _, m := range forgotten {
		path, err := rt.MemoryPath(t.Context(), m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if b, readErr := os.ReadFile(filepath.Clean(path)); readErr != nil || string(b) != m.Text {
			t.Fatalf("expected the complete note before forget: %v", readErr)
		}
		got, err := rt.Forget(t.Context(), m.ID)
		if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("forgotten note still on disk: %v", statErr)
		}
		if err != nil || !got.Forgotten() || got.Text != "" {
			t.Fatalf("forget %s = %+v, %v", m.ID, got, err)
		}
	}
	for _, needle := range []string{small, "okapi-marble-4410"} {
		if filesContain(t, dataDir, needle) {
			t.Errorf("forgotten text %q is still in the database files", needle)
		}
	}
	path, err := rt.MemoryPath(t.Context(), remaining.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b, readErr := os.ReadFile(filepath.Clean(path)); readErr != nil || string(b) != remaining.Text {
		t.Errorf("unrelated Markdown memory changed: %v", readErr)
	}

	gateway := done(t)
	trigger(t, rt, gateway, alpha.ID, "")
	prompt := promptOf(gateway.requests()[0])
	for _, want := range []string{"objective alpha", "global-note-3141", "alpha-note-2718"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	for _, never := range []string{"objective bravo", "bravo-secret-1618", small, "okapi-marble-4410"} {
		if strings.Contains(prompt, never) {
			t.Errorf("prompt holds out-of-scope or forgotten %q", never)
		}
	}

	v := inspectAssistant(t, rt, a.ID)
	tombstones := 0
	for _, m := range append(append(v.Memory, v.Responsibilities[0].Memory...), v.Responsibilities[1].Memory...) {
		if m.Forgotten() {
			tombstones++
			if m.Text != "" {
				t.Errorf("tombstone %s holds text", m.ID)
			}
		}
	}
	if tombstones != 2 || len(v.Memory) != 2 || len(v.Responsibilities[0].Memory) != 2 || len(v.Responsibilities[1].Memory) != 1 {
		t.Errorf("memory by scope = %+v, want two tombstones among 2 assistant, 2 alpha and 1 bravo entries", v)
	}
	again, err := rt.Forget(t.Context(), forgotten[0].ID)
	if err != nil || !again.ForgottenAt.Equal(v.Responsibilities[0].Memory[1].ForgottenAt) {
		t.Errorf("forgetting a tombstone = %+v, %v; want it unchanged", again, err)
	}
}

// Acceptance: Ending.
func TestEndedResponsibilityRefusesTriggerBeforeAnythingIsRecordedOrSent(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "water the plants")
	remember(t, rt, a.ID, r.ID, "the fern needs less")
	gateway := done(t)
	before := trigger(t, rt, gateway, r.ID, "t1")

	ended, err := rt.EndResponsibility(t.Context(), r.ID)
	if err != nil || !ended.Ended() {
		t.Fatalf("end = %+v, %v", ended, err)
	}
	for _, id := range []string{"t2", "t1"} {
		var seen events
		w, _, err := rt.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: id, Model: gateway.model(), Observe: seen.observe})
		if !errors.Is(err, runtime.ErrResponsibilityEnded) || w.ID != "" || len(seen.all) != 0 {
			t.Fatalf("trigger %s after end: work %+v, events %d, err %v; want ErrResponsibilityEnded", id, w, len(seen.all), err)
		}
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want only the one before the end", n)
	}
	if convs, err := rt.Conversations(t.Context()); err != nil || len(convs) != 1 {
		t.Errorf("conversations = %+v, %v; want only the one before the end", convs, err)
	}
	v := inspectAssistant(t, rt, a.ID)
	got := v.Responsibilities[0]
	if !got.Ended() || len(got.Work) != 1 || got.Work[0].RunID != before.RunID || got.Work[0].Outcome != "completed" || len(got.Memory) != 1 {
		t.Errorf("after end = %+v", got)
	}
	if _, err := rt.EndResponsibility(t.Context(), r.ID); !errors.Is(err, runtime.ErrResponsibilityEnded) {
		t.Errorf("ending again = %v, want ErrResponsibilityEnded", err)
	}
	if _, err := rt.Remember(t.Context(), a.ID, r.ID, "more"); !errors.Is(err, runtime.ErrResponsibilityEnded) {
		t.Errorf("remember for an ended responsibility = %v, want ErrResponsibilityEnded", err)
	}
}

func TestResentTriggerIDStartsNothingNew(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "sweep the floor")
	other := assign(t, rt, a.ID, "dust the shelves")
	gateway := done(t)
	first := trigger(t, rt, gateway, r.ID, "t1")

	w, _, err := rt.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: "t1", Model: gateway.model()})
	refused, ok := errors.AsType[*runtime.RefusalError](err)
	if !ok || refused.Reason != runtime.RefusedDuplicate || refused.RunID != first.RunID || refused.Outcome != "completed" || w.RunID != first.RunID {
		t.Fatalf("resent trigger: work %+v, err %v; want a duplicate of run %s", w, err, first.RunID)
	}
	if _, _, err := rt.Trigger(deadline(t), other.ID, runtime.TriggerOptions{TriggerID: "t1", Model: gateway.model()}); !errors.Is(err, runtime.ErrTriggerReused) {
		t.Errorf("trigger ID for another responsibility = %v, want ErrTriggerReused", err)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	v := inspectAssistant(t, rt, a.ID)
	if len(v.Responsibilities[0].Work) != 1 || len(v.Responsibilities[1].Work) != 0 {
		t.Errorf("work = %+v", v.Responsibilities)
	}
}

func TestEndResponsibilityRacesWithAssistantAdmission(t *testing.T) {
	t.Run("end wins", func(t *testing.T) {
		testEndAgainstAssistantAdmission(t, "before-input", false)
	})
	t.Run("admission wins", func(t *testing.T) {
		testEndAgainstAssistantAdmission(t, "after-input", true)
	})
}

func testEndAgainstAssistantAdmission(t *testing.T, barrier string, admitted bool) {
	t.Helper()
	ctx := deadline(t)
	reached, resume := make(chan struct{}), make(chan struct{})
	rt, workspace, dataDir := host(t, runtime.Seams{Barrier: func(name string) {
		if name == barrier {
			close(reached)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
	}})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage new issues")
	gateway := done(t)
	var seen events
	type outcome struct {
		work runtime.AssistantWork
		err  error
	}
	finished := make(chan outcome, 1)
	go func() {
		work, _, err := rt.Trigger(ctx, r.ID, runtime.TriggerOptions{TriggerID: "racing-trigger", Model: gateway.model(), Observe: seen.observe})
		finished <- outcome{work, err}
	}()
	select {
	case <-reached:
	case got := <-finished:
		t.Fatalf("trigger returned before barrier: %+v", got)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	other := reopen(dataDir, workspace)
	beforeEnd := inspectAssistant(t, other, a.ID).Responsibilities[0].Work
	if len(beforeEnd) != 1 || beforeEnd[0].ID != "racing-trigger" || (beforeEnd[0].RunID != "") != admitted {
		t.Errorf("before end: work = %+v, want one recorded trigger, admitted = %t", beforeEnd, admitted)
	}
	if requests := len(gateway.requests()); requests != 0 {
		t.Errorf("provider requests at barrier = %d, want zero", requests)
	}
	_, endErr := other.EndResponsibility(ctx, r.ID)
	close(resume)
	got := <-finished
	if endErr != nil {
		t.Fatal(endErr)
	}
	afterEnd := inspectAssistant(t, other, a.ID).Responsibilities[0]
	if !afterEnd.Ended() || len(afterEnd.Work) != 1 || afterEnd.Work[0].ID != "racing-trigger" {
		t.Fatalf("after end: responsibility = %+v, want an ended responsibility with one recorded trigger", afterEnd)
	}
	saved := afterEnd.Work[0]
	wantRuns := 0
	if admitted {
		wantRuns = 1
		if got.err != nil || got.work.RunID == "" || got.work.RunID != saved.RunID || saved.Outcome != "completed" {
			t.Errorf("trigger = %+v, %v; want the preserved completed run %+v", got.work, got.err, saved)
		}
	} else if !errors.Is(got.err, runtime.ErrResponsibilityEnded) || got.work.RunID != "" || saved.RunID != "" || saved.Outcome != "" {
		t.Errorf("trigger = %+v, %v; saved %+v; want ErrResponsibilityEnded and no run", got.work, got.err, saved)
	}
	convs, err := other.Conversations(ctx)
	if err != nil || len(convs) != wantRuns {
		t.Errorf("conversations = %+v, %v; want %d", convs, err, wantRuns)
	}
	if accepted, requests := len(seen.of(runtime.EventAccepted)), len(gateway.requests()); accepted != wantRuns || requests != wantRuns {
		t.Errorf("accepted events = %d, provider requests = %d; want %d of each", accepted, requests, wantRuns)
	}
}

func TestResponsibilityIsUsedOnlyFromItsWorkspace(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "keep the docs current")
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := reopen(dataDir, elsewhere)
	gateway := done(t)
	if _, _, err := other.Trigger(deadline(t), r.ID, runtime.TriggerOptions{Model: gateway.model()}); !errors.Is(err, runtime.ErrResponsibilityElsewhere) {
		t.Errorf("trigger from another workspace = %v, want ErrResponsibilityElsewhere", err)
	}
	if _, err := other.EndResponsibility(t.Context(), r.ID); !errors.Is(err, runtime.ErrResponsibilityElsewhere) {
		t.Errorf("end from another workspace = %v, want ErrResponsibilityElsewhere", err)
	}
	if _, err := other.Remember(t.Context(), a.ID, r.ID, "note"); !errors.Is(err, runtime.ErrResponsibilityElsewhere) {
		t.Errorf("remember from another workspace = %v, want ErrResponsibilityElsewhere", err)
	}
	if n := len(gateway.requests()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
	// The assistant itself is not bound to a workspace.
	v := inspectAssistant(t, other, a.ID)
	if got := v.Responsibilities[0]; got.Ended() || len(got.Work) != 0 || len(got.Memory) != 0 {
		t.Errorf("responsibility = %+v, want unchanged", got)
	}
}

func TestUnknownIDsAndInvalidInputAreClearErrors(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bob")
	rb := assign(t, rt, b.ID, "bob's objective")
	gateway := done(t)
	checks := []struct {
		name string
		err  error
		want error
	}{
		{"duplicate name", second(rt.CreateAssistant(ctx, "ada")), runtime.ErrAssistantExists},
		{"lookup", second(rt.AssistantByName(ctx, "carol")), runtime.ErrAssistantNotFound},
		{"inspect", second(rt.InspectAssistant(ctx, "nope")), runtime.ErrAssistantNotFound},
		{"assign", second(rt.Assign(ctx, "nope", "x")), runtime.ErrAssistantNotFound},
		{"remember", second(rt.Remember(ctx, "nope", "", "x")), runtime.ErrAssistantNotFound},
		{"remember for another's responsibility", second(rt.Remember(ctx, a.ID, rb.ID, "x")), runtime.ErrResponsibilityNotFound},
		{"remember for an unknown responsibility", second(rt.Remember(ctx, a.ID, "nope", "x")), runtime.ErrResponsibilityNotFound},
		{"forget", second(rt.Forget(ctx, "nope")), runtime.ErrMemoryNotFound},
		{"end", second(rt.EndResponsibility(ctx, "nope")), runtime.ErrResponsibilityNotFound},
		{"trigger", third(rt.Trigger(deadline(t), "nope", runtime.TriggerOptions{Model: gateway.model()})), runtime.ErrResponsibilityNotFound},
	}
	for _, c := range checks {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, c.err, c.want)
		}
	}
	for name, err := range map[string]error{
		"blank name":      second(rt.CreateAssistant(ctx, " ")),
		"long name":       second(rt.CreateAssistant(ctx, strings.Repeat("a", runtime.MaxAssistantName+1))),
		"blank memory":    second(rt.Remember(ctx, a.ID, "", "  ")),
		"blank objective": second(rt.Assign(ctx, a.ID, "")),
		"bad trigger ID":  third(rt.Trigger(deadline(t), rb.ID, runtime.TriggerOptions{TriggerID: "a\nb", Model: gateway.model()})),
	} {
		if _, ok := errors.AsType[*inference.InputError](err); !ok {
			t.Errorf("%s: err = %v, want an input error", name, err)
		}
	}
	if n := len(gateway.requests()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
	if v := inspectAssistant(t, rt, b.ID); len(v.Responsibilities[0].Work) != 0 {
		t.Errorf("work = %+v, want none", v.Responsibilities[0].Work)
	}
}

func second[T any](_ T, err error) error { return err }

func third[T, U any](_ T, _ U, err error) error { return err }

// Acceptance: failure and recovery.
func TestFailedTriggeredRunIsInspectableAndNotRerun(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "renew the certificate")
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return "error:upstream unavailable"
		}
		return answer("done")
	})
	w, res, _ := rt.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: "t1", Model: gateway.model()})
	if res.Outcome != inference.OutcomeFailed || w.RunID == "" || w.Outcome != "failed" {
		t.Fatalf("failed trigger: work %+v, result %+v", w, res)
	}
	sent := len(gateway.requests())

	later := reopen(dataDir, workspace)
	_, _, err := later.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: "t1", Model: gateway.model()})
	if refused, ok := errors.AsType[*runtime.RefusalError](err); !ok || refused.Reason != runtime.RefusedDuplicate || refused.Outcome != "failed" {
		t.Fatalf("resending the failed trigger = %v, want a duplicate of the failed run", err)
	}
	if n := len(gateway.requests()); n != sent {
		t.Fatalf("requests = %d after resending, want %d", n, sent)
	}
	next := trigger(t, later, gateway, r.ID, "t2")
	work := inspectAssistant(t, later, a.ID).Responsibilities[0].Work
	if len(work) != 2 || work[0].ID != "t1" || work[0].Outcome != "failed" || work[1].ID != "t2" || work[1].RunID != next.RunID || work[1].Outcome != "completed" {
		t.Fatalf("work = %+v", work)
	}
	if rec, err := later.RunRecord(t.Context(), w.RunID); err != nil || rec.Outcome != "failed" {
		t.Errorf("failed run record = %q, %v", rec.Outcome, err)
	}
}

func TestCrashedTriggeredRunIsShownInterruptedAndNotRerun(t *testing.T) {
	crashing := runtime.Seams{Barrier: func(name string) {
		// The first reply is committed; the process dies before the run ends.
		if name == "after-reply" {
			panic(lifeCrash{})
		}
	}}
	crashed, workspace, dataDir := host(t, crashing)
	a := createAssistant(t, crashed, "ada")
	r := assign(t, crashed, a.ID, "rotate the logs")
	gateway := done(t)
	func() {
		defer func() {
			if rec := recover(); rec != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the barrier's crash", rec)
			}
		}()
		_, _, err := crashed.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: "t1", Model: gateway.model()})
		t.Fatalf("trigger returned %v instead of crashing", err)
	}()

	fresh := reopen(dataDir, workspace)
	dead := inspectAssistant(t, fresh, a.ID).Responsibilities[0].Work
	if len(dead) != 1 || dead[0].RunID == "" || dead[0].Outcome != runtime.OutcomeUnfinished || dead[0].Live {
		t.Fatalf("crashed work = %+v, want an unfinished run that is not live", dead)
	}
	_, _, err := fresh.Trigger(deadline(t), r.ID, runtime.TriggerOptions{TriggerID: "t1", Model: gateway.model()})
	if refused, ok := errors.AsType[*runtime.RefusalError](err); !ok || refused.Reason != runtime.RefusedDuplicate || refused.RunID != dead[0].RunID {
		t.Fatalf("resending the crashed trigger = %v, want a duplicate of run %s", err, dead[0].RunID)
	}
	trigger(t, fresh, gateway, r.ID, "t2") // recovers the dead run first
	work := inspectAssistant(t, fresh, a.ID).Responsibilities[0].Work
	if len(work) != 2 || work[0].RunID != dead[0].RunID || work[0].Outcome != "interrupted" || work[1].Outcome != "completed" {
		t.Fatalf("work = %+v", work)
	}
	// One request of the crashed run, one of the second trigger: the
	// crashed run was never sent again.
	if reqs := gateway.requests(); len(reqs) != 2 {
		t.Errorf("requests = %d, want 2", len(reqs))
	}
}
