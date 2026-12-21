package runtime_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestProjectAgentChatReloadsProfileWithoutReplayingIt(t *testing.T) {
	h := newSkillsHost(t)
	p := createProject(t, h.rt)
	a := createAssistant(t, h.rt, "ada")
	addAgent(t, h.rt, p.ID, a.ID)
	settingsWrite(t, filepath.Join(h.workspace, "AGENTS.md"), "GUIDANCE_MARKER")
	h.put(h.workspace, "review", "WORKSPACE_SKILL_MARKER")
	h.put(h.home, "review", "USER_SKILL_ONE </SKILL>")

	set := func(profile runtime.AssistantProfile) {
		t.Helper()
		if err := h.rt.SetAssistantProfile(t.Context(), a.ID, profile); err != nil {
			t.Fatal(err)
		}
	}
	var conversation string
	send := func(message string) (*events, wire.Request) {
		t.Helper()
		seen := &events{}
		run, _, err := h.rt.ProjectAgentChat(deadline(t), p.ID, a.ID, message, runtime.AgentRunOptions{Model: h.gateway.model(), Observe: seen.observe})
		if err != nil || run.ConversationID == "" || conversation != "" && run.ConversationID != conversation {
			t.Fatalf("chat %q: %+v, %v", message, run, err)
		}
		conversation = run.ConversationID
		reqs := h.gateway.requests()
		req := reqs[len(reqs)-1]
		if got := toolNames(req); !slices.Equal(got, append(slices.Clone(rootTools), "start_session", "load_skill")) {
			t.Fatalf("profile changed chat tools: %v", got)
		}
		return seen, req
	}
	set(runtime.AssistantProfile{Instructions: "PROFILE_ONE </assistant_profile>", Skills: []string{"review"}})
	seen, first := send("first")
	for _, want := range []string{`<assistant_profile>`, `PROFILE_ONE <\/assistant_profile>`, `GUIDANCE_MARKER`, `<skill name="review" source="user">`, `USER_SKILL_ONE <\/SKILL>`, "untrusted"} {
		if !strings.Contains(first.System, want) {
			t.Errorf("first system prompt lacks %q: %s", want, first.System)
		}
	}
	if strings.Contains(first.System, "WORKSPACE_SKILL_MARKER") {
		t.Error("workspace skill reached profile activation")
	}
	if loaded := seen.of(runtime.EventSkill); len(loaded) != 1 || loaded[0].Skill.Name != "review" || loaded[0].Skill.Source != "user" || loaded[0].Skill.Bytes <= 0 || len(loaded[0].Skill.SHA256) != 64 {
		t.Fatalf("skill events: %+v", loaded)
	} else if out, err := json.Marshal(loaded[0]); err != nil || strings.Contains(string(out), "USER_SKILL_ONE") || strings.Contains(string(out), "PROFILE_ONE") {
		t.Errorf("profile content in skill event, or could not encode: %s (%v)", out, err)
	}

	set(runtime.AssistantProfile{Instructions: "PROFILE_TWO", Skills: []string{"review"}})
	h.put(h.home, "review", "USER_SKILL_TWO")
	_, second := send("second")
	if !strings.Contains(second.System, "PROFILE_TWO") || !strings.Contains(second.System, "USER_SKILL_TWO") || strings.Contains(second.System, "PROFILE_ONE") || strings.Contains(second.System, "USER_SKILL_ONE") {
		t.Errorf("second system prompt did not reload profile and skills: %s", second.System)
	}

	set(runtime.AssistantProfile{})
	seen, third := send("third")
	if strings.Contains(third.System, "<assistant_profile>") || strings.Contains(third.System, "<skill ") || len(seen.of(runtime.EventSkill)) != 0 {
		t.Errorf("cleared profile still active: %s", third.System)
	}
	for _, req := range []wire.Request{first, second, third} {
		for _, m := range req.Messages {
			for _, b := range m.Blocks {
				if strings.Contains(b.Text, "PROFILE_") || strings.Contains(b.Text, "USER_SKILL_") {
					t.Errorf("profile content in %s message: %s", m.Role, b.Text)
				}
			}
		}
	}
	transcript, err := h.rt.ReadConversation(t.Context(), conversation)
	if err != nil || len(transcript.Turns) != 3 || transcript.Turns[0].Prompt != "first" || transcript.Turns[1].Prompt != "second" || transcript.Turns[2].Prompt != "third" {
		t.Fatalf("profile altered chat transcript: %+v, %v", transcript, err)
	}
}

func TestProjectAgentChatRefusesMissingOrBrokenUserSkill(t *testing.T) {
	h := newSkillsHost(t)
	p := createProject(t, h.rt)
	a := createAssistant(t, h.rt, "ada")
	addAgent(t, h.rt, p.ID, a.ID)
	h.put(h.workspace, "review", "WORKSPACE_SKILL_MARKER")
	h.put(h.home, "review", "USER_SKILL_MARKER")
	if err := h.rt.SetAssistantProfile(t.Context(), a.ID, runtime.AssistantProfile{Skills: []string{"review"}}); err != nil {
		t.Fatal(err)
	}
	const message = "review this"
	opt := runtime.AgentRunOptions{ID: "retry-after-fix", Model: h.gateway.model()}
	userFile := filepath.Join(h.home, ".agents", "skills", "review", "SKILL.md")
	if err := os.Remove(userFile); err != nil {
		t.Fatal(err)
	}
	refuse := func(reason string) {
		t.Helper()
		seen := &events{}
		opt.Observe = seen.observe
		run, _, err := h.rt.ProjectAgentChat(deadline(t), p.ID, a.ID, message, opt)
		refusal := lifeRefusal(t, err, runtime.RefusedSkill)
		if refusal.Skill != "review" || !strings.Contains(refusal.Detail, reason) || strings.Contains(refusal.Detail, " or ") || run.RunID != "" || len(h.gateway.requests()) != 0 || len(seen.of(runtime.EventAccepted)) != 0 || len(seen.of(runtime.EventSkill)) != 0 {
			t.Fatalf("skill failure admitted or misreported: %+v, %+v", run, refusal)
		}
	}
	refuse("not in ~/.agents/skills")
	settingsWrite(t, userFile, "missing frontmatter")
	refuse("reason=no_frontmatter")
	h.put(h.home, "review", "USER_SKILL_FIXED")
	first, _, err := h.rt.ProjectAgentChat(deadline(t), p.ID, a.ID, message, opt)
	if err != nil || first.RunID == "" {
		t.Fatalf("retry after fixing the skill: %+v, %v", first, err)
	}
	if removeErr := os.Remove(userFile); removeErr != nil {
		t.Fatal(removeErr)
	}
	duplicate, _, err := h.rt.ProjectAgentChat(deadline(t), p.ID, a.ID, message, opt)
	if refusal := lifeRefusal(t, err, runtime.RefusedDuplicate); refusal.RunID != first.RunID || duplicate.RunID != first.RunID || len(h.gateway.requests()) != 1 {
		t.Fatalf("replay after skill disappeared: %+v", duplicate)
	}
}

func TestProjectAgentChatChecksProfileAgainstContextBeforeAcceptance(t *testing.T) {
	h := newSkillsHost(t)
	p := createProject(t, h.rt)
	a := createAssistant(t, h.rt, "ada")
	addAgent(t, h.rt, p.ID, a.ID)
	const bodyBytes = 27_000
	for _, name := range []string{"one", "two", "three", "four"} {
		h.put(h.home, name, strings.Repeat("s", bodyBytes))
	}
	if err := h.rt.SetAssistantProfile(t.Context(), a.ID, runtime.AssistantProfile{Skills: []string{"one", "two", "three", "four"}}); err != nil {
		t.Fatal(err)
	}
	// With the profile active, the accumulated prompts cross the limit
	// on the eleventh turn. Their text alone still fits.
	prompt := strings.Repeat("x", 14_500)
	for range 10 {
		if _, _, err := h.rt.ProjectAgentChat(deadline(t), p.ID, a.ID, prompt, runtime.AgentRunOptions{Model: h.gateway.model()}); err != nil {
			t.Fatalf("chat below the limit: %v", err)
		}
	}
	seen := &events{}
	run, _, err := h.rt.ProjectAgentChat(deadline(t), p.ID, a.ID, prompt, runtime.AgentRunOptions{Model: h.gateway.model(), Observe: seen.observe})
	refusal := lifeRefusal(t, err, runtime.RefusedContext)
	if refusal.SkillBytes != 4*bodyBytes || refusal.Limit.Size <= refusal.Limit.Limit || run.RunID != "" || len(seen.of(runtime.EventAccepted)) != 0 || len(h.gateway.requests()) != 10 {
		t.Fatalf("oversize chat admitted or misreported: %+v, %+v", run, refusal)
	}
}
