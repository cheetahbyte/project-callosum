package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func projectCheckout(t *testing.T, data, name, guidance string) (runtime.Project, *runtime.Runtime) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(guidance), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	rt := runtime.New(runtime.Options{DataDir: data, Workspace: dir})
	p, err := rt.CreateProject(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return p, rt
}

func allText(req wire.Request) string {
	var b strings.Builder
	b.WriteString(req.System)
	for _, m := range req.Messages {
		for _, block := range m.Blocks {
			b.WriteString(block.Text)
			b.Write(block.Args)
		}
	}
	return b.String()
}

func startWork(id, project, instructions string) string {
	return callBlock(id, "start_work", `{"project":"`+project+`","instructions":"`+instructions+`"}`)
}

type twoProjects struct {
	data           string
	crumble, cortx runtime.Project
	crumbleRT      *runtime.Runtime
	assistant      runtime.Assistant
	chat           *runtime.Runtime
}

func setupTwoProjects(t *testing.T) twoProjects {
	t.Helper()
	data := filepath.Join(t.TempDir(), "data")
	crumble, crumbleRT := projectCheckout(t, data, "crumble", "CRUMBLE-GUIDE")
	cortx, cortexRT := projectCheckout(t, data, "cortex", "CORTEX-GUIDE")
	a := createAssistant(t, crumbleRT, "callo")
	addAgent(t, crumbleRT, crumble.ID, a.ID)
	addAgent(t, cortexRT, cortx.ID, a.ID)
	return twoProjects{data: data, crumble: crumble, cortx: cortx, crumbleRT: crumbleRT, assistant: a, chat: runtime.New(runtime.Options{DataDir: data})}
}

// workGateway answers assignments by their project's guidance and reports by
// the result they carry. main answers every main-chat turn.
func workGateway(t *testing.T, main func(last string, req wire.Request) string) *scripted {
	t.Helper()
	return newScripted(t, func(_ int, req wire.Request) string {
		last := lastText(req)
		switch {
		case strings.Contains(last, "Runtime notification") && strings.Contains(last, "CRUMBLE-RESULT"):
			return answer("REPORT-CRUMBLE")
		case strings.Contains(last, "Runtime notification") && strings.Contains(last, "CORTEX-RESULT"):
			return answer("REPORT-CORTEX")
		case strings.Contains(last, "Runtime notification"):
			return answer("REPORT-OTHER")
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return answer("CRUMBLE-RESULT")
		case strings.Contains(req.System, "CORTEX-GUIDE"):
			return answer("CORTEX-RESULT")
		}
		return main(last, req)
	})
}

func countSystem(g *scripted, marker string) int {
	n := 0
	for _, r := range g.requests() {
		if strings.Contains(r.System, marker) {
			n++
		}
	}
	return n
}

func TestAssistantChatStartsWorkInTwoProjectsAndReportsEachBack(t *testing.T) {
	s := setupTwoProjects(t)
	var mainReqs []wire.Request
	var mu sync.Mutex
	gateway := workGateway(t, func(last string, req wire.Request) string {
		mu.Lock()
		mainReqs = append(mainReqs, req)
		mu.Unlock()
		if strings.Contains(last, "Investigate both") {
			return calls(startWork("a", "crumble", "check memory"), startWork("b", s.cortx.ID, "check memory"))
		}
		return answer("Started both.")
	})
	var seen events
	result, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Investigate both", runtime.AgentRunOptions{ID: "both", Model: gateway.model(), Observe: seen.observe})
	if err != nil || result.FinalReply != "Started both." {
		t.Fatalf("chat: %+v, %v", result, err)
	}
	for _, req := range mainReqs {
		text := allText(req)
		if strings.Contains(text, "CRUMBLE-GUIDE") || strings.Contains(text, "CORTEX-GUIDE") {
			t.Fatalf("main chat received project guidance: %q", text)
		}
	}
	if first := allText(mainReqs[0]); !strings.Contains(first, `"crumble"`) || !strings.Contains(first, `"cortex"`) || !slices.Contains(toolNames(mainReqs[0]), "start_work") {
		t.Fatalf("main chat should list assigned projects and offer start_work: %q %v", first, toolNames(mainReqs[0]))
	}
	if countSystem(gateway, "CRUMBLE-GUIDE") != 1 || countSystem(gateway, "CORTEX-GUIDE") != 1 {
		t.Fatalf("each project should run once with its own guidance")
	}
	var started []string
	for _, e := range seen.of(runtime.EventProjectSessionStarted) {
		started = append(started, e.Project)
	}
	slices.Sort(started)
	if !slices.Equal(started, []string{"cortex", "crumble"}) {
		t.Fatalf("started events = %v", started)
	}

	view, err := runtime.New(runtime.Options{DataDir: s.data}).ReadAssistantChat(t.Context(), s.assistant.ID)
	if err != nil || len(view.Turns) != 3 {
		t.Fatalf("reloaded chat: %+v, %v", view, err)
	}
	work := view.Turns[0].ProjectWork
	if len(work) != 2 || work[0].ProjectName != "cortex" || work[1].ProjectName != "crumble" || work[0].Outcome != "completed" || work[1].Outcome != "completed" {
		t.Fatalf("project work = %+v", work)
	}
	var reports []string
	for _, turn := range view.Turns[1:] {
		if !turn.ProjectSessionReply {
			t.Fatalf("a report turn must not appear as a user message: %+v", turn)
		}
		reports = append(reports, turn.Answer)
	}
	slices.Sort(reports)
	if !slices.Equal(reports, []string{"REPORT-CORTEX", "REPORT-CRUMBLE"}) {
		t.Fatalf("reports = %v", reports)
	}
	if work[1].Workspace == "" || work[1].Workspace == work[0].Workspace {
		t.Fatalf("project work should name each checkout: %+v", work)
	}
	detail, err := s.crumbleRT.ReadAssistant(t.Context(), "callo")
	if err != nil || len(detail.Projects) != 2 || detail.Projects[0].Name != "cortex" || detail.Projects[1].Workspace != work[1].Workspace {
		t.Fatalf("assistant projects: %+v, %v", detail.Projects, err)
	}
	assignment, err := s.crumbleRT.ReadConversation(t.Context(), work[1].ConversationID)
	if err != nil || len(assignment.Turns) != 1 || assignment.Turns[0].Answer != "CRUMBLE-RESULT" {
		t.Fatalf("crumble work conversation: %+v, %v", assignment, err)
	}

	if _, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Investigate both", runtime.AgentRunOptions{ID: "both", Model: gateway.model()}); err == nil {
		t.Fatal("a resent request ID should be refused")
	}
	if countSystem(gateway, "CRUMBLE-GUIDE") != 1 {
		t.Fatal("a resent request started work again")
	}
}

func TestAssistantChatRefusesUnassignedAndRepeatedProjects(t *testing.T) {
	s := setupTwoProjects(t)
	if _, err := s.crumbleRT.RemoveProjectAgent(t.Context(), s.cortx.ID, s.assistant.ID); err != nil {
		t.Fatal(err)
	}
	var results string
	gateway := workGateway(t, func(last string, req wire.Request) string {
		if strings.Contains(last, "Try everything") {
			return calls(startWork("a", "cortex", "x"), startWork("b", "crumble", "x"), startWork("c", "crumble", "y"), startWork("d", "nowhere", "x"))
		}
		results = allText(req)
		return answer("Done.")
	})
	if _, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Try everything", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(results, "not one of your assigned projects") != 2 || !strings.Contains(results, "already requested work in") {
		t.Fatalf("tool results = %q", results)
	}
	if countSystem(gateway, "CRUMBLE-GUIDE") != 1 || countSystem(gateway, "CORTEX-GUIDE") != 0 {
		t.Fatal("only the one valid start should run")
	}
}

func TestAssistantChatWithoutProjectsRefusesEveryStart(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "solo")
	chat := runtime.New(runtime.Options{DataDir: data})
	var results string
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls(startWork("a", "anything", "x"))
		}
		results = allText(req)
		return answer("Nothing to start.")
	})
	if _, err := chat.AssistantChat(deadline(t), a.ID, "Start work", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(results, "you have no assigned projects") || len(gateway.requests()) != 2 {
		t.Fatalf("tool results = %q, %d requests", results, len(gateway.requests()))
	}
}

func TestAssistantChatBusyCheckoutFailsOnlyThatProject(t *testing.T) {
	s := setupTwoProjects(t)
	holding, release := make(chan struct{}), make(chan struct{})
	work := workGateway(t, func(last string, _ wire.Request) string {
		if strings.Contains(last, "Investigate both") {
			return calls(startWork("a", "crumble", "x"), startWork("b", "cortex", "x"))
		}
		return answer("Started.")
	})
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if strings.Contains(lastText(req), "HOLD") {
			close(holding)
			<-release
			return answer("held")
		}
		return work.step(n, req)
	})
	held := make(chan error, 1)
	go func() {
		_, err := s.crumbleRT.Run(deadline(t), runtime.Request{Prompt: "HOLD", Model: gateway.model()}, nil)
		held <- err
	}()
	select {
	case <-holding:
	case err := <-held:
		t.Fatalf("holding run ended early: %v", err)
	}
	_, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Investigate both", runtime.AgentRunOptions{Model: gateway.model()})
	close(release)
	if heldErr := <-held; heldErr != nil {
		t.Fatal(heldErr)
	}
	if err == nil || !strings.Contains(err.Error(), `"crumble"`) || strings.Contains(err.Error(), `"cortex"`) {
		t.Fatalf("want only crumble to fail: %v", err)
	}
	view, readErr := s.chat.ReadAssistantChat(t.Context(), s.assistant.ID)
	if readErr != nil || len(view.Turns) != 2 || view.Turns[1].Answer != "REPORT-CORTEX" || len(view.Turns[0].ProjectWork) != 1 {
		t.Fatalf("want cortex reported: %+v, %v", view, readErr)
	}
}

func TestAssistantChatKeepsTalkingWhileWorkRunsAndReportsOnce(t *testing.T) {
	s := setupTwoProjects(t)
	working, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		last := lastText(req)
		switch {
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			once.Do(func() { close(working) })
			<-release
			return answer("CRUMBLE-RESULT")
		case strings.Contains(last, "Runtime notification"):
			return answer("REPORT-CRUMBLE")
		case strings.Contains(last, "Investigate crumble"):
			return calls(startWork("a", "crumble", "x"))
		case strings.Contains(last, "dentist"):
			return answer("Thursday at 14:30.")
		}
		return answer("Started.")
	})
	first := make(chan error, 1)
	go func() {
		_, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Investigate crumble", runtime.AgentRunOptions{Model: gateway.model()})
		first <- err
	}()
	<-working
	result, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "When is my dentist appointment?", runtime.AgentRunOptions{Model: gateway.model()})
	close(release)
	if err != nil || result.FinalReply != "Thursday at 14:30." {
		t.Fatalf("second turn during work: %+v, %v", result, err)
	}
	if firstErr := <-first; firstErr != nil {
		t.Fatal(firstErr)
	}
	view, err := s.chat.ReadAssistantChat(t.Context(), s.assistant.ID)
	if err != nil || len(view.Turns) != 3 || view.Turns[2].Answer != "REPORT-CRUMBLE" || countSystem(gateway, "CRUMBLE-GUIDE") != 1 {
		t.Fatalf("want one report after the second turn: %+v, %v", view, err)
	}
}

func TestAssistantChatReportsFailedWorkWithoutPartialAnswer(t *testing.T) {
	s := setupTwoProjects(t)
	var report string
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		last := lastText(req)
		switch {
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return "error:boom"
		case strings.Contains(last, "Runtime notification"):
			report = last
			return answer("It failed.")
		case strings.Contains(last, "Investigate"):
			return calls(startWork("a", "crumble", "x"))
		}
		return answer("Started.")
	})
	_, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Investigate", runtime.AgentRunOptions{Model: gateway.model()})
	if err == nil || !strings.Contains(err.Error(), `"crumble"`) {
		t.Fatalf("want failure of crumble work: %v", err)
	}
	if !strings.Contains(report, `"outcome":"failed"`) || !strings.Contains(report, `"result":""`) || !strings.Contains(report, `"project":"crumble"`) {
		t.Fatalf("report prompt = %q", report)
	}
}

func TestAssistantChatCancelledTurnStartsNoWork(t *testing.T) {
	s := setupTwoProjects(t)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	gateway := workGateway(t, func(last string, _ wire.Request) string {
		if strings.Contains(last, "Investigate") {
			return calls(startWork("a", "crumble", "x"))
		}
		cancel()
		<-ctx.Done()
		return answer("late")
	})
	_, err := s.chat.AssistantChat(ctx, s.assistant.ID, "Investigate", runtime.AgentRunOptions{Model: gateway.model()})
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if countSystem(gateway, "CRUMBLE-GUIDE") != 0 {
		t.Fatal("a cancelled turn started work")
	}
}

func TestAssistantAvatarDefaultsFromItsIDUntilChosen(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "callo")
	first, err := rt.ReadAssistants(t.Context())
	if err != nil || len(first.Assistants) != 1 || first.Assistants[0].Avatar.Chosen || first.Assistants[0].Avatar.Shape == "" {
		t.Fatalf("default avatar: %+v, %v", first, err)
	}
	again, _ := rt.ReadAssistants(t.Context())
	if again.Assistants[0].Avatar != first.Assistants[0].Avatar {
		t.Fatal("the default avatar should be stable")
	}
	for _, bad := range []runtime.AssistantAvatar{
		{Shape: "dragon", Material: "soft", Color: "#ff6a1a"},
		{Shape: "mug", Material: "velvet", Color: "#ff6a1a"},
		{Shape: "mug", Material: "soft", Color: "orange"},
	} {
		var input *inference.InputError
		if setErr := rt.SetAssistantAvatar(t.Context(), a.ID, bad); !errors.As(setErr, &input) {
			t.Fatalf("%+v: %v", bad, setErr)
		}
	}
	if err = rt.SetAssistantAvatar(t.Context(), a.ID, runtime.AssistantAvatar{Shape: "mug", Material: "fluffy", Color: "#3b82f6"}); err != nil {
		t.Fatal(err)
	}
	detail, err := rt.ReadAssistant(t.Context(), "callo")
	if err != nil || detail.Assistant.Avatar != (runtime.AvatarItem{Shape: "mug", Material: "fluffy", Color: "#3b82f6", Chosen: true}) {
		t.Fatalf("chosen avatar: %+v, %v", detail.Assistant.Avatar, err)
	}
	if _, err = rt.RemoveAssistant(t.Context(), "callo"); err != nil {
		t.Fatal(err)
	}
	if err = rt.SetAssistantAvatar(t.Context(), a.ID, runtime.AssistantAvatar{Shape: "mug", Material: "flat", Color: "#3b82f6"}); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("archived assistant: %v", err)
	}
}

func writeSkill(t *testing.T, root, name, description, body string) {
	t.Helper()
	dir := filepath.Join(root, ".agents", "skills", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: " + description + "\n---\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAssistantRunsOfferEverySkillOnDemand(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, home, "review", "Review a change for bugs.", "USER-SKILL-BODY")
	data := filepath.Join(t.TempDir(), "data")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeSkill(t, dir, "release", "Prepare release notes.", "PROJECT-SKILL-BODY")
	checkout := runtime.New(runtime.Options{DataDir: data, Workspace: dir, UserHome: home})
	p, err := checkout.CreateProject(t.Context(), "crumble")
	if err != nil {
		t.Fatal(err)
	}
	a := createAssistant(t, checkout, "callo")
	addAgent(t, checkout, p.ID, a.ID)

	var mu sync.Mutex
	var loaded []string
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		last := lastText(req)
		switch {
		case strings.Contains(last, "Runtime notification"):
			return answer("reported")
		case strings.Contains(last, "Review this"):
			return calls(callBlock("s", "load_skill", `{"name":"review"}`))
		case strings.Contains(last, "Ship it"):
			return calls(startWork("w", "crumble", "write the release notes"))
		case strings.Contains(last, "release notes") && !strings.Contains(allText(req), "PROJECT-SKILL-BODY"):
			return calls(callBlock("s", "load_skill", `{"name":"release"}`))
		}
		mu.Lock()
		loaded = append(loaded, allText(req))
		mu.Unlock()
		return answer("done")
	})

	chat := runtime.New(runtime.Options{DataDir: data, UserHome: home})
	var seen events
	if _, err = chat.AssistantChat(deadline(t), a.ID, "Review this", runtime.AgentRunOptions{Model: gateway.model(), Observe: seen.observe}); err != nil {
		t.Fatal(err)
	}
	first := gateway.requests()[0]
	if !strings.Contains(first.System, "review (user): Review a change for bugs.") || strings.Contains(first.System, "release") ||
		strings.Contains(first.System, "USER-SKILL-BODY") || !slices.Contains(toolNames(first), "load_skill") {
		t.Fatalf("main chat should list user skills only, without their text: %q", first.System)
	}
	if len(loaded) != 1 || !strings.Contains(loaded[0], "USER-SKILL-BODY") || len(seen.of(runtime.EventSkill)) != 1 {
		t.Fatalf("loaded skill = %q, skill events %d", loaded, len(seen.of(runtime.EventSkill)))
	}

	writeSkill(t, home, "review", "Review a change for bugs.", "EXPLICIT_REVIEW_BODY")
	beforeShip := len(gateway.requests())
	if _, err = chat.AssistantChat(deadline(t), a.ID, "Ship it", runtime.AgentRunOptions{Model: gateway.model(), Skill: "review"}); err != nil {
		t.Fatal(err)
	}
	ship := gateway.requests()[beforeShip:]
	if !strings.Contains(ship[0].System, "EXPLICIT_REVIEW_BODY") {
		t.Fatalf("source turn did not load the updated selection: %q", ship[0].System)
	}
	for _, req := range ship {
		if strings.Contains(req.System, "release (project)") && strings.Contains(allText(req), "EXPLICIT_REVIEW_BODY") {
			t.Fatal("started assignment inherited the main chat's explicit skill body")
		}
	}
	if !slices.ContainsFunc(loaded, func(text string) bool {
		return strings.Contains(text, "release (project)") && strings.Contains(text, "PROJECT-SKILL-BODY")
	}) {
		t.Fatalf("project work should list and load the project's skill: %q", loaded)
	}

	before := len(gateway.requests())
	if _, err = checkout.Run(deadline(t), runtime.Request{Prompt: "plain direct work", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	direct := gateway.requests()[before]
	if strings.Contains(direct.System, "available_skills") || slices.Contains(toolNames(direct), "load_skill") {
		t.Fatal("direct work without an assistant should not get the skill library")
	}
}

func TestAssistantChatFromAPairedClientReloadsItsProjectWork(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := workGateway(t, func(last string, _ wire.Request) string {
		if strings.Contains(last, "Check crumble") {
			return calls(startWork("a", "crumble", "check memory"))
		}
		return answer("Started.")
	})
	ctx := requestid.WithScope(deadline(t), "client:mac/credential")
	if _, err := s.chat.AssistantChat(ctx, s.assistant.ID, "Check crumble", runtime.AgentRunOptions{ID: "one", Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	view, err := s.chat.ReadAssistantChat(t.Context(), s.assistant.ID)
	if err != nil || len(view.Turns) != 2 || view.Turns[1].Answer != "REPORT-CRUMBLE" {
		t.Fatalf("reloaded chat: %+v, %v", view, err)
	}
	if work := view.Turns[0].ProjectWork; len(work) != 1 || work[0].ProjectName != "crumble" || work[0].Outcome != "completed" {
		t.Fatalf("project work = %+v, want the completed crumble work", work)
	}
}

func TestAssistantChatReportsProjectWorkWithSavedSomaConnection(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := workGateway(t, func(last string, _ wire.Request) string {
		if strings.Contains(last, "Check crumble") {
			return calls(startWork("a", "crumble", "check memory"))
		}
		return answer("Started.")
	})
	// Model and credentials come from the runtime's saved sign-in, not from
	// the message or the environment.
	model := gateway.model()
	connection := fmt.Sprintf(`{"version":1,"endpoint":%q,"token":%q,"upstream":%q,"model":%q,"effort":"default"}`,
		model.Endpoint, model.Token, model.Upstream, model.Model)
	if err := os.WriteFile(filepath.Join(s.data, "soma.json"), []byte(connection), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Check crumble", runtime.AgentRunOptions{})
	if err != nil || result.FinalReply != "Started." {
		t.Fatalf("chat reply = %q, err = %v", result.FinalReply, err)
	}
	view, err := runtime.New(runtime.Options{DataDir: s.data}).ReadAssistantChat(t.Context(), s.assistant.ID)
	if err != nil || len(view.Turns) != 2 || !view.Turns[1].ProjectSessionReply || view.Turns[1].Answer != "REPORT-CRUMBLE" {
		t.Fatalf("reloaded chat = %+v, %v; want a saved automatic report", view, err)
	}
}

func TestAssistantChatWorkFailureKeepsTheCompletedTurn(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch last := lastText(req); {
		case strings.Contains(last, "Check crumble"):
			return calls(startWork("a", "crumble", "check memory"))
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return "error:broken"
		case strings.Contains(last, "Runtime notification"):
			if strings.Contains(last, "HTTP 500") && strings.Contains(last, "1 model request") && !strings.Contains(last, "broken") {
				return answer("Model request failed. Inspect the workspace before continuing.")
			}
		}
		return answer("Started.")
	})
	result, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Check crumble", runtime.AgentRunOptions{Model: gateway.model()})
	if _, ok := errors.AsType[*runtime.ChatWorkError](err); !ok || result.Outcome != inference.OutcomeCompleted || result.FinalReply != "Started." {
		t.Fatalf("chat = %+v, %v; want the completed turn with a separate work error", result, err)
	}
	view, readErr := runtime.New(runtime.Options{DataDir: s.data}).ReadAssistantChat(t.Context(), s.assistant.ID)
	if readErr != nil || len(view.Turns) != 2 || view.Turns[1].Answer != "Model request failed. Inspect the workspace before continuing." {
		t.Fatalf("missing failure report after reload: %d turns, %v", len(view.Turns), readErr)
	}
}

func TestAssistantChatStartsAndReportsTwoIsolatedChatsInOneProject(t *testing.T) {
	s := setupTwoProjects(t)
	p := inspectProject(t, s.crumbleRT, s.crumble.ID)
	commitFixture(t, p.Workspaces[0].Workspace)
	fixtureGit(t, p.Workspaces[0].Workspace, "add", "AGENTS.md")
	fixtureGit(t, p.Workspaces[0].Workspace, "commit", "-qm", "guide")
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch {
		case n == 0:
			return calls(
				callBlock("one", "start_work", `{"project":"crumble","instructions":"First task","worktree":true,"branch":"first","name":"First"}`),
				callBlock("two", "start_work", `{"project":"crumble","instructions":"Second task","worktree":true,"branch":"second","name":"Second"}`))
		case strings.Contains(lastText(req), "Runtime notification"):
			if strings.Contains(lastText(req), `"name":"First"`) {
				return answer("Reported first")
			}
			if strings.Contains(lastText(req), `"name":"Second"`) {
				return answer("Reported second")
			}
			t.Error("report did not identify its coding chat")
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return answer("Coding chat finished")
		}
		return answer("Requested both")
	})
	var seen events
	observe := func(e runtime.Event) {
		if e.Kind != runtime.EventProjectSessionStarted {
			return
		}
		seen.observe(e)
		view, err := s.crumbleRT.ReadThreads(t.Context())
		if err != nil || !slices.ContainsFunc(view.Threads, func(thread runtime.ThreadItem) bool {
			return thread.ID == e.Accepted.ConversationID && thread.Workspace == e.Accepted.Workspace
		}) {
			t.Errorf("accepted work %+v missing from project threads %+v (%v)", e.Accepted, view, err)
		}
	}
	if _, chatErr := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Start two chats", runtime.AgentRunOptions{Model: gateway.model(), Observe: observe}); chatErr != nil {
		t.Fatal(chatErr)
	}
	if started := seen.of(runtime.EventProjectSessionStarted); len(started) != 2 {
		t.Fatalf("started events = %+v, want two", started)
	}
	fresh := runtime.New(runtime.Options{DataDir: s.data})
	view, err := fresh.ReadAssistantChat(t.Context(), s.assistant.ID)
	if err != nil || len(view.Turns) != 3 || len(view.Turns[0].ProjectWork) != 2 {
		t.Fatalf("reloaded chat = %+v, %v", view, err)
	}
	a, b := view.Turns[0].ProjectWork[0], view.Turns[0].ProjectWork[1]
	if a.ConversationID == b.ConversationID || a.RunID == b.RunID || a.Workspace == b.Workspace || a.Outcome != "completed" || b.Outcome != "completed" {
		t.Fatalf("chats were not isolated: %+v %+v", a, b)
	}
	for _, linked := range []runtime.ProjectWorkItem{a, b} {
		chat := runtime.New(runtime.Options{DataDir: s.data, Workspace: linked.Workspace})
		transcript, readErr := chat.ReadConversation(t.Context(), linked.ConversationID)
		if readErr != nil || len(transcript.Turns) != 1 || transcript.Turns[0].Answer != "Coding chat finished" {
			t.Fatalf("reloaded coding chat = %+v, %v", transcript, readErr)
		}
	}
	got := []string{view.Turns[1].Answer, view.Turns[2].Answer}
	slices.Sort(got)
	if !view.Turns[1].ProjectSessionReply || !view.Turns[2].ProjectSessionReply || !slices.Equal(got, []string{"Reported first", "Reported second"}) {
		t.Fatalf("reports = %+v", view.Turns[1:])
	}
}

func TestAssistantCoordinatesOnlyItsLinkedCodingChat(t *testing.T) {
	s := setupTwoProjects(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var work runtime.ProjectWorkItem
	var follow func(int, wire.Request) string
	ready := make(chan struct{})
	blocked := make(chan error, 1)
	original := func(n int, req wire.Request) string {
		switch {
		case n == 0:
			return calls(startWork("work", s.crumble.ID, "Draft release"))
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return calls(callBlock("decision", "ask_user", `{"question":"Which window?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`))
		case strings.Contains(lastText(req), "Runtime notification"):
			if slices.Contains(toolNames(req), "continue_work") {
				t.Error("interrupt offered automatic continuation")
			}
			return answer("Work stopped")
		default:
			return answer("Requested")
		}
	}
	starter := newScripted(t, func(n int, req wire.Request) string {
		select {
		case <-ready:
			return follow(n, req)
		default:
			return original(n, req)
		}
	})
	go func() {
		_, err := s.chat.AssistantChat(ctx, s.assistant.ID, "Draft release", runtime.AgentRunOptions{Model: starter.model(), Questions: true})
		blocked <- err
	}()
	q := waitUserQuestion(ctx, t, s.chat, blocked)
	view, err := s.chat.ReadAssistantChat(ctx, s.assistant.ID)
	if err != nil || len(view.Turns) == 0 || len(view.Turns[0].ProjectWork) != 1 {
		t.Fatalf("linked work = %+v, %v", view, err)
	}
	work = view.Turns[0].ProjectWork[0]
	if q.CodingConversationID != work.ConversationID || q.RunID != work.RunID || q.ConversationID != view.ID {
		t.Fatalf("question routing: %+v vs %+v", q, work)
	}
	controlArgs := func(action, run, message string) string {
		return fmt.Sprintf(`{"action":%q,"conversation_id":%q,"run_id":%q,"message":%q}`, action, work.ConversationID, run, message)
	}
	// Use one gateway connection for all turns; Soma's endpoint is pinned in the main chat.
	follow = func(n int, req wire.Request) string {
		last := lastText(req)
		switch {
		case strings.HasSuffix(last, "User message:\nControl work"):
			return calls(
				callBlock("links", "coding_chat", `{"action":"list"}`),
				callBlock("status", "coding_chat", controlArgs("status", "", "")),
				callBlock("steer", "coding_chat", controlArgs("steer", work.RunID, "Use the Tuesday window")),
				callBlock("wrong", "coding_chat", controlArgs("interrupt", view.Turns[0].RunID, "")),
				callBlock("interrupt", "coding_chat", controlArgs("interrupt", work.RunID, "")))
		case strings.HasSuffix(last, "User message:\nContinue work"):
			return calls(callBlock("next", "coding_chat", controlArgs("continue", "", "Finish the changelog")))
		case last == "Finish the changelog":
			return answer("Changelog finished")
		case strings.HasSuffix(last, "User message:\nForeign control"):
			return calls(callBlock("foreign", "coding_chat", controlArgs("status", "", "")))
		}
		if resultOf(req, "status") != "" {
			for id, want := range map[string]string{"links": work.ConversationID, "status": `"state":"active","operation":"ask_user"`, "steer": "Steering saved", "wrong": "not the coding chat's live turn", "interrupt": "Interrupt requested"} {
				if !strings.Contains(resultOf(req, id), want) {
					t.Errorf("%s = %q", id, resultOf(req, id))
				}
			}
			return answer("Controls applied")
		}
		if got := resultOf(req, "foreign"); got != "" {
			if !strings.Contains(got, "not a linked coding chat") {
				t.Errorf("foreign status = %q", got)
			}
			return answer("Not linked")
		}
		if got := resultOf(req, "next"); got != "" {
			return answer("Continuation requested")
		}
		if strings.Contains(lastText(req), "Changelog finished") {
			return answer("Reported continuation")
		}
		return original(n, req)
	}
	close(ready)
	other := createAssistant(t, s.crumbleRT, "other")
	addAgent(t, s.crumbleRT, s.crumble.ID, other.ID)
	if _, chatErr := s.chat.AssistantChat(ctx, other.ID, "Foreign control", runtime.AgentRunOptions{Model: starter.model()}); chatErr != nil {
		t.Fatal(chatErr)
	}
	if _, chatErr := s.chat.AssistantChat(ctx, s.assistant.ID, "Control work", runtime.AgentRunOptions{Model: starter.model()}); chatErr != nil {
		t.Fatal(chatErr)
	}
	if workErr := <-blocked; workErr == nil || !strings.Contains(workErr.Error(), "cancelled") {
		t.Fatalf("interrupted launch = %v", workErr)
	}
	if _, chatErr := s.chat.AssistantChat(ctx, s.assistant.ID, "Continue work", runtime.AgentRunOptions{Model: starter.model()}); chatErr != nil {
		t.Fatal(chatErr)
	}
	transcript, err := s.crumbleRT.ReadConversation(ctx, work.ConversationID)
	if err != nil || len(transcript.Turns) != 2 || transcript.Turns[0].Outcome != "cancelled" || transcript.Turns[1].Answer != "Changelog finished" {
		t.Fatalf("coding transcript = %+v, %v", transcript, err)
	}
	if got := transcript.Turns[0].Steering; len(got) != 1 || got[0].Content != "Use the Tuesday window" {
		t.Fatalf("recorded steering: %+v", got)
	}
	view, err = s.chat.ReadAssistantChat(ctx, s.assistant.ID)
	if err != nil || view.Turns[len(view.Turns)-1].Answer != "Reported continuation" {
		t.Fatalf("continuation report = %+v, %v", view, err)
	}
}
