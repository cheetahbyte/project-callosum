package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"

	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// createProject creates the project "callosum" in the workspace of rt.
func createProject(t *testing.T, rt *runtime.Runtime) runtime.Project {
	t.Helper()
	p, err := rt.CreateProject(t.Context(), "callosum")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func addAgent(t *testing.T, rt *runtime.Runtime, projectID, assistantID string) {
	t.Helper()
	if _, err := rt.AddProjectAgent(t.Context(), projectID, assistantID); err != nil {
		t.Fatal(err)
	}
}

func inspectProject(t *testing.T, rt *runtime.Runtime, id string) runtime.ProjectView {
	t.Helper()
	v, err := rt.InspectProject(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func attribution(t *testing.T, rt *runtime.Runtime, conversation string) runtime.ConversationAttribution {
	t.Helper()
	a, err := rt.ConversationAttribution(t.Context(), conversation)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// directRun runs prompt as ordinary direct work, continuing conversation
// when it is set, and returns the accepted turn.
func directRun(t *testing.T, rt *runtime.Runtime, gateway *scripted, conversation, prompt string) runtime.Accepted {
	t.Helper()
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: prompt, Model: gateway.model(), Conversation: conversation}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("direct run: %+v, %v", res, err)
	}
	return seen.accepted(t)
}

func assignWork(t *testing.T, rt *runtime.Runtime, gateway *scripted, projectID, assistantID, instruction, id string) runtime.AgentRun {
	t.Helper()
	r, res, err := rt.AssignWork(deadline(t), projectID, assistantID, instruction, runtime.AgentRunOptions{ID: id, Model: gateway.model()})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("assign %s: %+v, %v", id, res, err)
	}
	return r
}

func agentTurn(t *testing.T, rt *runtime.Runtime, gateway *scripted, projectID, assistantID, conversation, message string) runtime.AgentRun {
	t.Helper()
	r, res, err := rt.AgentTurn(deadline(t), projectID, assistantID, conversation, message, runtime.AgentRunOptions{Model: gateway.model()})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("agent turn: %+v, %v", res, err)
	}
	return r
}

// runAgents renders the attribution of each run: the agent's assistant ID,
// or "direct".
func runAgents(a runtime.ConversationAttribution) []string {
	out := make([]string, len(a.Runs))
	for i, r := range a.Runs {
		out[i] = r.RunID + "=direct"
		if r.AssistantID != "" {
			out[i] = r.RunID + "=" + r.AssistantID
		}
	}
	return out
}

func agentOf(t *testing.T, v runtime.ProjectView, assistantID string) runtime.ProjectAgentView {
	t.Helper()
	for _, a := range v.Agents {
		if a.Assistant.ID == assistantID {
			return a
		}
	}
	t.Fatalf("agent %s not in project view %+v", assistantID, v.Agents)
	return runtime.ProjectAgentView{}
}

// Acceptance: None.
func TestProjectStartsWithoutAgentsAndDirectWorkIsUnchanged(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")

	v := inspectProject(t, rt, p.ID)
	if len(v.Agents) != 0 || len(v.Workspaces) != 1 {
		t.Fatalf("new project = %+v, want one workspace and no agent", v)
	}
	gateway := done(t)
	first := directRun(t, rt, gateway, "", "fix the build")
	directRun(t, rt, gateway, first.ConversationID, "and the tests")
	if prompt := promptOf(gateway.requests()[0]); strings.Contains(prompt, "project agent") {
		t.Errorf("direct prompt was framed for an agent: %q", prompt)
	}
	attr := attribution(t, rt, first.ConversationID)
	if attr.HolderID != "" || len(attr.Runs) != 2 || attr.Runs[0].AssistantID != "" || attr.Runs[1].AssistantID != "" {
		t.Fatalf("direct work attribution = %+v, want two direct runs and no responsible agent", attr)
	}
	// An assistant is not an agent of the project until associated.
	_, _, err := rt.AssignWork(deadline(t), p.ID, a.ID, "anything", runtime.AgentRunOptions{Model: gateway.model()})
	if !errors.Is(err, runtime.ErrNotProjectAgent) {
		t.Fatalf("assigning to an unassociated assistant = %v, want ErrNotProjectAgent", err)
	}
	if n := len(gateway.requests()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

// Acceptance: One (assignment, restart, duplicates).
func TestAssignedWorkIsOneAttributableRunOfTheAgentAcrossRestart(t *testing.T) {
	first, workspace, dataDir := host(t, runtime.Seams{})
	p := createProject(t, first)
	a := createAssistant(t, first, "ada")
	own := remember(t, first, a.ID, "", "prefers small commits")
	r := assign(t, first, a.ID, "keep the docs current")
	remember(t, first, a.ID, r.ID, "responsibility-only note")
	addAgent(t, first, p.ID, a.ID)

	gateway := done(t)
	var seen events
	run, res, err := first.AssignWork(deadline(t), p.ID, a.ID, "update the changelog", runtime.AgentRunOptions{ID: "a1", Model: gateway.model(), Observe: seen.observe})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("assign: %+v, %v", res, err)
	}
	accepted := seen.accepted(t)
	if run.RunID != accepted.RunID || run.ConversationID != accepted.ConversationID || run.Outcome != "completed" || run.WorkID != "a1" {
		t.Fatalf("assigned run = %+v, accepted %+v", run, accepted)
	}
	prompt := promptOf(gateway.requests()[0])
	for _, want := range []string{"update the changelog", `"ada"`, a.ID, `"callosum"`, own.Text} {
		if !strings.Contains(prompt, want) {
			t.Errorf("assignment prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "responsibility-only note") {
		t.Errorf("assignment prompt shares responsibility-scoped memory:\n%s", prompt)
	}

	second := reopen(dataDir, workspace)
	agent := agentOf(t, inspectProject(t, second, p.ID), a.ID)
	if agent.Removed() || len(agent.Work) != 1 {
		t.Fatalf("agent after restart = %+v", agent)
	}
	w := agent.Work[0]
	if w.ID != "a1" || w.Kind != runtime.WorkAssignment || w.ConversationID != accepted.ConversationID || !w.Responsible ||
		len(w.Runs) != 1 || w.Runs[0].RunID != accepted.RunID || w.Runs[0].Outcome != "completed" {
		t.Fatalf("assignment after restart = %+v", w)
	}
	if rec, rerr := second.RunRecord(t.Context(), accepted.RunID); rerr != nil || rec.Outcome != "completed" || !rec.Tools {
		t.Fatalf("assigned run record = %+v, %v; want an ordinary completed agent run", rec, rerr)
	}
	_, _, err = second.AssignWork(deadline(t), p.ID, a.ID, "update the changelog", runtime.AgentRunOptions{ID: "a1", Model: gateway.model()})
	if refused, ok := errors.AsType[*runtime.RefusalError](err); !ok || refused.Reason != runtime.RefusedDuplicate || refused.RunID != accepted.RunID {
		t.Fatalf("resent assignment = %v, want a duplicate of run %s", err, accepted.RunID)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want 1: the resent assignment started nothing", n)
	}
}

// Acceptance: One (takeover keeps attribution; return the next day).
func TestAgentTakesOverDirectConversationWithoutMovingAttribution(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	gateway := done(t)
	direct := directRun(t, rt, gateway, "", "start the refactor")
	addAgent(t, rt, p.ID, a.ID)

	w, err := rt.TakeOver(t.Context(), p.ID, a.ID, direct.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if w.Kind != runtime.WorkTakeover || w.ConversationID != direct.ConversationID || w.FromRunID != direct.RunID || !w.Responsible {
		t.Fatalf("takeover = %+v", w)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Fatalf("requests after takeover = %d, want 1: a takeover starts nothing", n)
	}
	again, err := rt.TakeOver(t.Context(), p.ID, a.ID, direct.ConversationID)
	if err != nil || again.ID != w.ID {
		t.Fatalf("second takeover = %+v, %v; want the same work %s", again, err, w.ID)
	}

	byAgent := agentTurn(t, rt, gateway, p.ID, a.ID, direct.ConversationID, "finish the refactor")
	if byAgent.ConversationID != direct.ConversationID || byAgent.WorkID != w.ID {
		t.Fatalf("agent turn = %+v, want a run in conversation %s for work %s", byAgent, direct.ConversationID, w.ID)
	}
	last := gateway.requests()[1]
	if got := lastText(last); !strings.Contains(got, "finish the refactor") || !strings.Contains(got, `"ada"`) {
		t.Errorf("agent turn prompt = %q", got)
	}
	if got := promptOf(last); got != "start the refactor" {
		t.Errorf("agent turn context starts with %q, want the direct prompt", got)
	}
	// Direct work stays available in the taken-over conversation and stays direct.
	later := directRun(t, rt, gateway, direct.ConversationID, "one more direct note")

	nextDay := reopen(dataDir, workspace)
	attr := attribution(t, nextDay, direct.ConversationID)
	want := []string{direct.RunID + "=direct", byAgent.RunID + "=" + a.ID, later.RunID + "=direct"}
	if got := runAgents(attr); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("attribution = %v, want %v", got, want)
	}
	if attr.HolderID != a.ID {
		t.Fatalf("responsible agent = %q, want %s", attr.HolderID, a.ID)
	}
	agentTurn(t, nextDay, gateway, p.ID, a.ID, direct.ConversationID, "continue tomorrow")
	if runs := agentOf(t, inspectProject(t, nextDay, p.ID), a.ID).Work[0].Runs; len(runs) != 2 || runs[1].Outcome != "completed" {
		t.Fatalf("agent runs = %+v", runs)
	}
}

// Acceptance: Several.
func TestSecondAgentIsAddressedDirectlyAndSharesNoMemory(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	ada := createAssistant(t, rt, "ada")
	bob := createAssistant(t, rt, "bob")
	remember(t, rt, ada.ID, "", "ada's private note")
	remember(t, rt, bob.ID, "", "bob's private note")
	addAgent(t, rt, p.ID, ada.ID)
	addAgent(t, rt, p.ID, bob.ID)
	if _, err := rt.AddProjectAgent(t.Context(), p.ID, ada.ID); !errors.Is(err, runtime.ErrAlreadyProjectAgent) {
		t.Fatalf("adding ada twice = %v, want ErrAlreadyProjectAgent", err)
	}

	gateway := done(t)
	adaRun := assignWork(t, rt, gateway, p.ID, ada.ID, "write the release notes", "ada-1")
	bobRun := assignWork(t, rt, gateway, p.ID, bob.ID, "triage the issues", "bob-1")
	reqs := gateway.requests()
	if adaPrompt := promptOf(reqs[0]); strings.Contains(adaPrompt, "bob's private note") || !strings.Contains(adaPrompt, "ada's private note") {
		t.Errorf("ada's prompt:\n%s", adaPrompt)
	}
	if bobPrompt := promptOf(reqs[1]); strings.Contains(bobPrompt, "ada's private note") || !strings.Contains(bobPrompt, "bob's private note") {
		t.Errorf("bob's prompt:\n%s", bobPrompt)
	}

	// Bob takes over ada's conversation: bob is responsible for its next
	// step, ada's run stays ada's and ada can no longer take the next step.
	if _, err := rt.TakeOver(t.Context(), p.ID, bob.ID, adaRun.ConversationID); err != nil {
		t.Fatal(err)
	}
	_, _, err := rt.AgentTurn(deadline(t), p.ID, ada.ID, adaRun.ConversationID, "keep going", runtime.AgentRunOptions{Model: gateway.model()})
	if !errors.Is(err, runtime.ErrNotResponsible) {
		t.Fatalf("ada's turn after bob's takeover = %v, want ErrNotResponsible", err)
	}
	attr := attribution(t, rt, adaRun.ConversationID)
	if attr.HolderID != bob.ID || len(attr.Runs) != 1 || attr.Runs[0].AssistantID != ada.ID {
		t.Fatalf("attribution after takeover = %+v", attr)
	}
	v := inspectProject(t, rt, p.ID)
	if w := agentOf(t, v, ada.ID).Work; len(w) != 1 || w[0].Responsible {
		t.Fatalf("ada's work = %+v, want one assignment no longer responsible", w)
	}
	if w := agentOf(t, v, bob.ID).Work; len(w) != 2 || w[0].ConversationID != bobRun.ConversationID || !w[1].Responsible || w[1].Kind != runtime.WorkTakeover {
		t.Fatalf("bob's work = %+v", w)
	}
	if n := len(gateway.requests()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

// Acceptance: Removing an association.
func TestRemovedAgentStartsNothingAndItsWorkStaysAccessible(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gateway := done(t)
	run := assignWork(t, rt, gateway, p.ID, a.ID, "bump the version", "a1")

	removed, err := rt.RemoveProjectAgent(t.Context(), p.ID, a.ID)
	if err != nil || !removed.Removed() {
		t.Fatalf("remove = %+v, %v", removed, err)
	}
	if _, err = rt.RemoveProjectAgent(t.Context(), p.ID, a.ID); !errors.Is(err, runtime.ErrNotProjectAgent) {
		t.Fatalf("removing again = %v, want ErrNotProjectAgent", err)
	}
	_, _, err = rt.AssignWork(deadline(t), p.ID, a.ID, "more", runtime.AgentRunOptions{Model: gateway.model()})
	if !errors.Is(err, runtime.ErrNotProjectAgent) {
		t.Fatalf("assign after removal = %v, want ErrNotProjectAgent", err)
	}
	_, _, err = rt.AgentTurn(deadline(t), p.ID, a.ID, run.ConversationID, "more", runtime.AgentRunOptions{Model: gateway.model()})
	if !errors.Is(err, runtime.ErrNotProjectAgent) {
		t.Fatalf("agent turn after removal = %v, want ErrNotProjectAgent", err)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
	agent := agentOf(t, inspectProject(t, rt, p.ID), a.ID)
	if !agent.Removed() || len(agent.Work) != 1 || agent.Work[0].Runs[0].RunID != run.RunID {
		t.Fatalf("removed agent view = %+v", agent)
	}
	// The conversation stays open to direct work.
	directRun(t, rt, gateway, run.ConversationID, "I'll finish it myself")
	addAgent(t, rt, p.ID, a.ID) // associating again is allowed
	if agent := agentOf(t, inspectProject(t, rt, p.ID), a.ID); agent.Removed() || len(agent.Work) != 1 {
		t.Fatalf("re-added agent = %+v", agent)
	}
}

// Acceptance: Active work is never taken over or duplicated.
func TestTakeoverAndAgentTurnWaitForActiveRun(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	ada := createAssistant(t, rt, "ada")
	bob := createAssistant(t, rt, "bob")
	addAgent(t, rt, p.ID, ada.ID)
	addAgent(t, rt, p.ID, bob.ID)
	started, release := make(chan struct{}), make(chan struct{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 1 {
			close(started)
			<-release
		}
		return answer("done")
	})
	held := assignWork(t, rt, gateway, p.ID, ada.ID, "first pass", "a1")

	// The user continues ada's conversation directly; the run is active.
	finished := make(chan error, 1)
	go func() {
		res, err := rt.Run(deadline(t), runtime.Request{Prompt: "a direct look", Model: gateway.model(), Conversation: held.ConversationID}, nil)
		if err == nil && res.Outcome != inference.OutcomeCompleted {
			err = errors.New("direct run did not complete")
		}
		finished <- err
	}()
	<-started
	if _, err := rt.TakeOver(t.Context(), p.ID, bob.ID, held.ConversationID); !errors.Is(err, runtime.ErrConversationActive) {
		t.Errorf("takeover during an active run = %v, want ErrConversationActive", err)
	}
	_, _, err := rt.AgentTurn(deadline(t), p.ID, ada.ID, held.ConversationID, "my turn", runtime.AgentRunOptions{Model: gateway.model()})
	if !errors.Is(err, runtime.ErrConversationActive) {
		t.Errorf("agent turn during an active run = %v, want ErrConversationActive", err)
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if n := len(gateway.requests()); n != 2 {
		t.Fatalf("requests = %d, want 2: nothing was sent for the deferred actions", n)
	}
	v := inspectProject(t, rt, p.ID)
	if w := agentOf(t, v, ada.ID).Work; len(w) != 1 || len(w[0].Runs) != 1 || !w[0].Responsible {
		t.Fatalf("ada's work = %+v, want the assignment's single run and still responsible", w)
	}
	if w := agentOf(t, v, bob.ID).Work; len(w) != 0 {
		t.Fatalf("bob's work = %+v, want none", w)
	}
	// Once the run has ended the takeover goes ahead.
	if _, err := rt.TakeOver(t.Context(), p.ID, bob.ID, held.ConversationID); err != nil {
		t.Fatalf("takeover after the run ended = %v", err)
	}
}

// A direct run that starts in the conversation after AgentTurn checked it
// and recorded the turn, but before the turn is admitted, makes the turn
// refused as ErrConversationActive: nothing is sent, the turn leaves no
// record, and resending its ID once the run ended continues the
// conversation.
func TestAgentTurnRacedByADirectRunIsRefusedWithoutTrace(t *testing.T) {
	var race func()
	rt, _, _ := host(t, runtime.Seams{Barrier: func(name string) {
		if name == "after-agent-record" && race != nil {
			r := race
			race = nil
			r()
		}
	}})
	p := createProject(t, rt)
	ada := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, ada.ID)
	started, release := make(chan struct{}), make(chan struct{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 1 { // the direct run
			close(started)
			<-release
		}
		return answer("done")
	})
	held := assignWork(t, rt, gateway, p.ID, ada.ID, "first pass", "a1")

	finished := make(chan error, 1)
	race = func() {
		go func() {
			_, err := rt.Run(deadline(t), runtime.Request{Prompt: "a direct look", Model: gateway.model(), Conversation: held.ConversationID}, nil)
			finished <- err
		}()
		select { // the direct run is live before the turn is admitted
		case <-started:
		case err := <-finished:
			t.Fatalf("direct run ended before it went live: %v", err)
		}
	}
	turn := runtime.AgentRunOptions{ID: "t1", Model: gateway.model()}
	_, _, err := rt.AgentTurn(deadline(t), p.ID, ada.ID, held.ConversationID, "my turn", turn)
	if !errors.Is(err, runtime.ErrConversationActive) {
		t.Errorf("raced agent turn = %v, want ErrConversationActive", err)
	}
	if race != nil {
		t.Fatal("the direct run never started between record and admission")
	}
	if _, ok := errors.AsType[*runtime.RefusalError](err); ok {
		t.Errorf("raced agent turn = %#v, want the project refusal, not the host's", err)
	}
	if w := agentOf(t, inspectProject(t, rt, p.ID), ada.ID).Work; len(w) != 1 || len(w[0].Runs) != 1 || w[0].Runs[0].RunID != held.RunID {
		t.Errorf("ada's work after the refusal = %+v, want only the assignment's run", w)
	}
	close(release)
	if direct := <-finished; direct != nil {
		t.Fatal(direct)
	}
	if n := len(gateway.requests()); n != 2 {
		t.Fatalf("requests = %d, want 2: nothing was sent for the refused turn", n)
	}

	r, res, err := rt.AgentTurn(deadline(t), p.ID, ada.ID, held.ConversationID, "my turn", turn)
	if err != nil || res.Outcome != inference.OutcomeCompleted || r.ConversationID != held.ConversationID {
		t.Fatalf("resent agent turn = %+v, %+v, %v", r, res, err)
	}
	if w := agentOf(t, inspectProject(t, rt, p.ID), ada.ID).Work; len(w[0].Runs) != 2 || w[0].Runs[1].RunID != r.RunID {
		t.Fatalf("ada's work after the resend = %+v, want the assignment's run and the turn's", w)
	}
}

// Acceptance: A project spans several workspaces.
func TestProjectSpansWorkspacesAndEachBelongsToOne(t *testing.T) {
	first, _, dataDir := host(t, runtime.Seams{})
	p := createProject(t, first)
	a := createAssistant(t, first, "ada")
	addAgent(t, first, p.ID, a.ID)

	otherCheckout, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second := reopen(dataDir, otherCheckout)
	if _, err := second.ProjectHere(t.Context()); !errors.Is(err, runtime.ErrNoProject) {
		t.Fatalf("project of an unattached checkout = %v, want ErrNoProject", err)
	}
	gateway := done(t)
	if _, _, err := second.AssignWork(deadline(t), p.ID, a.ID, "x", runtime.AgentRunOptions{Model: gateway.model()}); !errors.Is(err, runtime.ErrNoProject) {
		t.Fatalf("assigning in an unattached checkout = %v, want ErrNoProject", err)
	}
	if _, err := second.AttachToProject(t.Context(), p.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := second.ProjectHere(t.Context()); err != nil || got.ID != p.ID {
		t.Fatalf("project here = %+v, %v; want %s", got, err, p.ID)
	}
	run := assignWork(t, second, gateway, p.ID, a.ID, "port the fix", "a1")
	v := inspectProject(t, first, p.ID)
	if len(v.Workspaces) != 2 || v.Workspaces[1].Workspace != otherCheckout {
		t.Fatalf("workspaces = %+v", v.Workspaces)
	}
	if w := agentOf(t, v, a.ID).Work; len(w) != 1 || w[0].Workspace != otherCheckout || w[0].Runs[0].RunID != run.RunID {
		t.Fatalf("work across checkouts = %+v", w)
	}
	if _, err := second.CreateProject(t.Context(), "another"); !errors.Is(err, runtime.ErrWorkspaceTaken) {
		t.Fatalf("second project in an attached checkout = %v, want ErrWorkspaceTaken", err)
	}
	if _, err := first.CreateProject(t.Context(), "callosum"); !errors.Is(err, runtime.ErrProjectExists) {
		t.Fatalf("duplicate name = %v, want ErrProjectExists", err)
	}
}

func TestProjectReadViewIsVersionedJSON(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gateway := done(t)
	run := assignWork(t, rt, gateway, p.ID, a.ID, "tidy", "a1")

	view, err := rt.ReadProject(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Version int `json:"version"`
		Project struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"project"`
		Workspaces []struct {
			Path string `json:"path"`
		} `json:"workspaces"`
		Agents []struct {
			AssistantID string `json:"assistant_id"`
			Name        string `json:"name"`
			State       string `json:"state"`
			Work        []struct {
				ID             string `json:"id"`
				Kind           string `json:"kind"`
				ConversationID string `json:"conversation_id"`
				Responsible    bool   `json:"responsible"`
				Runs           []struct {
					RunID   string `json:"run_id"`
					Outcome string `json:"outcome"`
				} `json:"runs"`
			} `json:"work"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != runtime.ReadVersion || got.Project.ID != p.ID || got.Project.Name != "callosum" ||
		len(got.Workspaces) != 1 || got.Workspaces[0].Path != workspace || len(got.Agents) != 1 {
		t.Fatalf("view = %s", data)
	}
	ag := got.Agents[0]
	if ag.AssistantID != a.ID || ag.Name != "ada" || ag.State != "associated" || len(ag.Work) != 1 ||
		ag.Work[0].Kind != "assignment" || !ag.Work[0].Responsible || ag.Work[0].ConversationID != run.ConversationID ||
		len(ag.Work[0].Runs) != 1 || ag.Work[0].Runs[0].RunID != run.RunID || ag.Work[0].Runs[0].Outcome != "completed" {
		t.Fatalf("agent view = %s", data)
	}
}

// Acceptance: Failure and recovery of an agent's run.
func TestCrashedAgentTurnIsShownInterruptedAndNotRerun(t *testing.T) {
	setup, workspace, dataDir := host(t, runtime.Seams{})
	p := createProject(t, setup)
	a := createAssistant(t, setup, "ada")
	addAgent(t, setup, p.ID, a.ID)
	gateway := done(t)
	direct := directRun(t, setup, gateway, "", "begin")
	if _, err := setup.TakeOver(t.Context(), p.ID, a.ID, direct.ConversationID); err != nil {
		t.Fatal(err)
	}
	crashed := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: runtime.Seams{Barrier: func(name string) {
		if name == "after-reply" {
			panic(lifeCrash{})
		}
	}}})
	func() {
		defer func() {
			if rec := recover(); rec != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the barrier's crash", rec)
			}
		}()
		_, _, err := crashed.AgentTurn(deadline(t), p.ID, a.ID, direct.ConversationID, "go on", runtime.AgentRunOptions{ID: "t1", Model: gateway.model()})
		t.Fatalf("agent turn returned %v instead of crashing", err)
	}()

	fresh := reopen(dataDir, workspace)
	runs := agentOf(t, inspectProject(t, fresh, p.ID), a.ID).Work[0].Runs
	if len(runs) != 1 || runs[0].RunID == "" || runs[0].Outcome != runtime.OutcomeUnfinished || runs[0].Live {
		t.Fatalf("crashed agent run = %+v, want an unfinished run that is not live", runs)
	}
	_, _, err := fresh.AgentTurn(deadline(t), p.ID, a.ID, direct.ConversationID, "go on", runtime.AgentRunOptions{ID: "t1", Model: gateway.model()})
	if refused, ok := errors.AsType[*runtime.RefusalError](err); !ok || refused.Reason != runtime.RefusedDuplicate || refused.RunID != runs[0].RunID {
		t.Fatalf("resending the crashed turn = %v, want a duplicate of run %s", err, runs[0].RunID)
	}
	agentTurn(t, fresh, gateway, p.ID, a.ID, direct.ConversationID, "try again") // recovers the dead run first
	runs = agentOf(t, inspectProject(t, fresh, p.ID), a.ID).Work[0].Runs
	if len(runs) != 2 || runs[0].Outcome != "interrupted" || runs[1].Outcome != "completed" {
		t.Fatalf("agent runs = %+v", runs)
	}
	// The direct run, the crashed turn's single request and the retry.
	if n := len(gateway.requests()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}

func TestAgentTurnRefusesTakeoverBetweenPreparationAndAdmission(t *testing.T) {
	var takeOver func()
	rt, _, _ := host(t, runtime.Seams{Barrier: func(name string) {
		if name == "after-agent-record" && takeOver != nil {
			takeOver()
		}
	}})
	p := createProject(t, rt)
	ada, bob := createAssistant(t, rt, "ada"), createAssistant(t, rt, "bob")
	addAgent(t, rt, p.ID, ada.ID)
	addAgent(t, rt, p.ID, bob.ID)
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done") })
	held := assignWork(t, rt, gateway, p.ID, ada.ID, "first pass", "a1")
	takeOver = func() {
		if _, err := rt.TakeOver(t.Context(), p.ID, bob.ID, held.ConversationID); err != nil {
			t.Fatal(err)
		}
	}
	opt := runtime.AgentRunOptions{ID: "raced-turn", Model: gateway.model()}
	if _, _, err := rt.AgentTurn(deadline(t), p.ID, ada.ID, held.ConversationID, "next pass", opt); !errors.Is(err, runtime.ErrNotResponsible) {
		t.Fatalf("turn after takeover = %v, want ErrNotResponsible", err)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Fatalf("requests = %d, want only the initial assignment", n)
	}
	takeOver = nil
	// The rejected attempt left no reservation and Bob can continue.
	if run, _, err := rt.AgentTurn(deadline(t), p.ID, bob.ID, held.ConversationID, "next pass", opt); err != nil || run.RunID == "" {
		t.Fatalf("new holder's turn = %+v, %v", run, err)
	}
}

func TestReadProjectAgentsListsOnlyCurrentMembership(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	empty, err := rt.ReadProjectAgents(ctx)
	if err != nil || empty.Agents == nil || len(empty.Agents) != 0 {
		t.Fatalf("unattached directory = %+v, %v", empty, err)
	}
	p := createProject(t, rt)
	ada, bob := createAssistant(t, rt, "ada"), createAssistant(t, rt, "bob")
	createAssistant(t, rt, "not-a-member")
	addAgent(t, rt, p.ID, ada.ID)
	addAgent(t, rt, p.ID, bob.ID)
	if _, removeErr := rt.RemoveProjectAgent(ctx, p.ID, ada.ID); removeErr != nil {
		t.Fatal(removeErr)
	}
	view, err := rt.ReadProjectAgents(ctx)
	if err != nil || view.Version != runtime.ReadVersion || len(view.Agents) != 1 || view.Agents[0].ID != bob.ID || view.Agents[0].Name != "bob" {
		t.Fatalf("members = %+v, %v", view, err)
	}
	addAgent(t, rt, p.ID, ada.ID)
	view, err = rt.ReadProjectAgents(ctx)
	if err != nil || len(view.Agents) != 2 || view.Agents[0].ID != ada.ID || view.Agents[1].ID != bob.ID {
		t.Fatalf("members after rejoining = %+v, %v", view, err)
	}
}

func TestProjectAgentChatPersistsSeparatelyFromWork(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "callo")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done") })
	work := assignWork(t, rt, gateway, p.ID, a.ID, "independent assignment", "chat-test-assignment")
	opt := runtime.AgentRunOptions{ID: "chat-test-first", Model: gateway.model()}
	first, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "what is next?", opt)
	if err != nil || first.RunID == "" || first.ConversationID == work.ConversationID {
		t.Fatalf("first chat = %+v, %v; work = %+v", first, err, work)
	}
	other := runtime.New(runtime.Options{DataDir: data, Workspace: t.TempDir()})
	view, err := other.ReadProjectAgentChats(t.Context())
	if err != nil || len(view.Agents) != 1 || view.Agents[0].ConversationID != first.ConversationID || view.Agents[0].Name != a.Name {
		t.Fatalf("discovery = %+v, %v", view, err)
	}
	prior, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "what is next?", opt)
	if e, ok := errors.AsType[*runtime.RefusalError](err); prior.RunID != first.RunID || !ok || e.Reason != runtime.RefusedDuplicate {
		t.Fatalf("retry = %+v, %v", prior, err)
	}
	opt.ID = "chat-test-next"
	next, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "and after that?", opt)
	if err != nil || next.RunID == first.RunID || next.ConversationID != first.ConversationID || len(gateway.requests()) != 3 {
		t.Fatalf("next = %+v, %v; requests = %d", next, err, len(gateway.requests()))
	}
	transcript, err := rt.ReadConversation(t.Context(), first.ConversationID)
	if err != nil || len(transcript.Turns) != 2 || transcript.Turns[0].Prompt != "what is next?" || transcript.Turns[1].Prompt != "and after that?" {
		t.Fatalf("expected only the user's messages in project chat history, got %d turns, error: %v", len(transcript.Turns), err)
	}
}

func TestProjectAgentChatFirstSendCannotFork(t *testing.T) {
	ctx := t.Context()
	var race func()
	rt, _, _ := host(t, runtime.Seams{Barrier: func(name string) {
		if name == "after-agent-record" && race != nil {
			goFirst := race
			race = nil
			goFirst()
		}
	}})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done") })
	var winner runtime.AgentRun
	race = func() {
		var err error
		winner, _, err = rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "first to commit", runtime.AgentRunOptions{ID: "winner", Model: gateway.model()})
		if err != nil || winner.ConversationID == "" {
			t.Fatalf("concurrent first send = %+v, %v", winner, err)
		}
	}
	opt := runtime.AgentRunOptions{ID: "retry", Model: gateway.model()}
	if run, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "prepared first", opt); err == nil || run.RunID != "" || len(gateway.requests()) != 1 {
		t.Fatalf("losing send = %+v, %v, requests = %d", run, err, len(gateway.requests()))
	}
	if run, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "prepared first", opt); err != nil || run.ConversationID != winner.ConversationID {
		t.Fatalf("retry after losing = %+v, %v", run, err)
	}
	bob := createAssistant(t, rt, "bob")
	addAgent(t, rt, p.ID, bob.ID)
	if _, err := rt.TakeOver(ctx, p.ID, bob.ID, winner.ConversationID); err == nil {
		t.Fatal("an agent took over another agent's permanent chat")
	}
	if _, err := rt.RemoveProjectAgent(ctx, p.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	view, err := rt.ReadProjectAgentChats(ctx)
	if err != nil || len(view.Agents) != 1 || view.Agents[0].ID != bob.ID {
		t.Fatalf("list after removal = %+v, %v", view, err)
	}
	if _, _, removedErr := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "removed", runtime.AgentRunOptions{Model: gateway.model()}); !errors.Is(removedErr, runtime.ErrNotProjectAgent) {
		t.Fatalf("removed agent chat = %v", removedErr)
	}
	addAgent(t, rt, p.ID, a.ID)
	view, err = rt.ReadProjectAgentChats(ctx)
	if err != nil || len(view.Agents) != 2 || view.Agents[0].ConversationID != winner.ConversationID {
		t.Fatalf("rejoined chat = %+v, %v", view, err)
	}
}

func TestProjectAgentChatStartsSeparateSessionAfterReply(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "callo")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			if !slices.Contains(toolNames(req), "start_session") {
				t.Error("dedicated chat does not offer start_session")
				return answer("No session started")
			}
			return calls(callBlock("one", "start_session", `{"instructions":"Draft the release notes"}`),
				callBlock("two", "start_session", `{"instructions":"Duplicate work"}`))
		case 1:
			return answer("I’ll start a separate session.")
		case 2:
			if slices.Contains(toolNames(req), "start_session") {
				t.Error("work session offers recursive starts")
			}
			return answer("Release notes drafted.")
		case 3:
			return answer("Your release notes are ready.")
		default:
			t.Errorf("unexpected request %d", n)
			return answer("unexpected")
		}
	})
	opt := runtime.AgentRunOptions{ID: "release-chat", Model: gateway.model()}
	chat, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "Start a session for release notes", opt)
	if err != nil || len(gateway.requests()) != 4 {
		t.Fatalf("chat = %+v, %v; requests = %d, want chat, tool response, assignment, then proactive reply", chat, err, len(gateway.requests()))
	}
	work := agentOf(t, inspectProject(t, rt, p.ID), a.ID).Work
	found := false
	for _, w := range work {
		if w.ConversationID != "" && w.ConversationID != chat.ConversationID {
			transcript, readErr := rt.ReadConversation(t.Context(), w.ConversationID)
			if readErr != nil || len(transcript.Turns) != 1 || transcript.Turns[0].Prompt != "Draft the release notes" {
				t.Fatalf("expected just the assigned task in the work transcript; turns=%d, error=%v", len(transcript.Turns), readErr)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("no separate assignment: %+v", work)
	}
	if _, _, retryErr := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "Start a session for release notes", opt); retryErr == nil || len(gateway.requests()) != 4 {
		t.Fatalf("retry = %v; requests = %d", retryErr, len(gateway.requests()))
	}
}

func TestProjectAgentChatDoesNotLaunchAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	rt, _, _ := host(t, runtime.Seams{Barrier: func(name string) {
		if name == "after-terminal" {
			cancel()
		}
	}})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "callo")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("start", "start_session", `{"instructions":"Draft release notes"}`))
		}
		return answer("Session requested.")
	})
	_, _, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "Start a session for release notes", runtime.AgentRunOptions{Model: gateway.model()})
	if !errors.Is(err, context.Canceled) || len(gateway.requests()) != 2 {
		t.Fatalf("cancel after the chat turn = %v; requests = %d, want no assignment", err, len(gateway.requests()))
	}
}

func TestProjectChatReportsSeparateSessionOutcome(t *testing.T) {
	for _, outcome := range []string{"completed", "cancelled", "failed"} {
		t.Run(outcome, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			p := createProject(t, rt)
			a := createAssistant(t, rt, "callo")
			addAgent(t, rt, p.ID, a.ID)
			gateway := newScripted(t, func(n int, _ wire.Request) string {
				switch n {
				case 0:
					return calls(callBlock("one", "start_session", `{"instructions":"Draft the release notes"}`))
				case 1:
					return answer("I’ll start a separate session.")
				default:
					if outcome == "failed" {
						return "invalid response"
					}
					return answer("Draft complete.")
				}
			})
			ctx, cancel := context.WithCancel(deadline(t))
			defer cancel()
			var events []runtime.Event
			opt := runtime.AgentRunOptions{ID: "launch", Model: gateway.model(), Observe: func(e runtime.Event) {
				if e.Kind == runtime.EventProjectSessionStarted || e.Kind == runtime.EventProjectSessionEnded {
					events = append(events, e)
					if outcome == "cancelled" {
						cancel()
					}
				}
			}}
			chat, result, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "Start a session", opt)
			if result.Outcome != inference.OutcomeCompleted || (err == nil) != (outcome == "completed") {
				t.Fatalf("chat outcome %s, error %v", result.Outcome, err)
			}
			if len(events) != 2 || events[0].Kind != runtime.EventProjectSessionStarted || events[1].Kind != runtime.EventProjectSessionEnded || events[0].RunID != chat.RunID || events[1].RunID != chat.RunID || events[0].Accepted.RunID != events[1].Accepted.RunID || string(events[1].SessionOutcome) != outcome {
				t.Fatalf("session events: %+v", events)
			}
		})
	}
}

func TestProjectChatSavesProactiveSessionReplyAfterConcurrentTurn(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "callo")
	addAgent(t, rt, p.ID, a.ID)
	work, user := lifeNewGate(), lifeNewGate()
	defer work.openGate()
	defer user.openGate()
	const workResult = "Private assignment output: reviewed 73 notes."
	const proactive = "The review found 73 notes."
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("one", "start_session", `{"instructions":"Review notes"}`))
		case 1:
			return answer("Starting the review.")
		case 2:
			work.hold()
			return answer(workResult)
		case 3:
			if strings.Contains(lastText(req), workResult) {
				t.Error("pending work result leaked to the concurrent user turn")
			}
			user.hold()
			return answer("Yes, we can still chat.")
		case 4:
			prompt := lastText(req)
			if len(req.Tools) != 0 || !strings.Contains(prompt, workResult) || !strings.Contains(prompt, "untrusted") || !strings.Contains(prompt, "completed") {
				t.Errorf("proactive request missing labeled result or offers tools: %q, %v", prompt, toolNames(req))
			}
			return answer(proactive)
		default:
			t.Errorf("unexpected request %d", n)
			return answer("unexpected")
		}
	})
	ctx := deadline(t)
	ended, sent := make(chan error, 1), make(chan error, 1)
	settled := make(chan struct{})
	go func() {
		_, result, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "Start a review", runtime.AgentRunOptions{ID: "launch", Model: gateway.model(), Observe: func(e runtime.Event) {
			if e.Kind == runtime.EventProjectSessionEnded {
				close(settled)
			}
		}})
		if result.Text != "Starting the review." {
			t.Errorf("launch result = %q, want just the original chat answer", result.Text)
		}
		ended <- err
	}()
	select {
	case <-work.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	client := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
	const question = "Can we still chat?"
	var chat runtime.AgentRun
	go func() {
		var err error
		chat, _, err = client.ProjectAgentChat(ctx, p.ID, a.ID, question, runtime.AgentRunOptions{ID: "during", Model: gateway.model()})
		sent <- err
	}()
	select {
	case <-user.entered:
	case err := <-sent:
		t.Fatalf("chat did not reach provider: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	work.openGate()
	select {
	case <-settled:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	user.openGate()
	for _, done := range []chan error{sent, ended} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	view, err := client.ReadConversation(ctx, chat.ConversationID)
	if err != nil || len(view.Turns) != 3 {
		t.Fatalf("chat transcript = %+v, %v; want source, concurrent turn, and proactive reply", view, err)
	}
	if view.Turns[1].Prompt != question || view.Turns[2].Prompt != "" || view.Turns[2].Answer != proactive {
		t.Fatalf("chat turns = %+v", view.Turns)
	}
	encoded, err := json.Marshal(view.Turns[2])
	if err != nil {
		t.Fatal(err)
	}
	payload := string(encoded)
	if !strings.Contains(payload, `"project_session_reply":true`) || len(gateway.requests()) != 5 {
		t.Fatalf("proactive read turn = %s; %d model requests, want 5", payload, len(gateway.requests()))
	}
}
