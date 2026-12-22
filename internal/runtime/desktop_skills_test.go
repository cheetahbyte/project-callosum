package runtime_test

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestDesktopSkillMainChatIsUserOnlyAndDoesNotReplay(t *testing.T) {
	h := newSkillsHost(t)
	a := createAssistant(t, h.rt, "ada")
	h.put(h.workspace, "checkout-only", "CHECKOUT_BODY")
	h.put(h.home, "review", "MAIN_REVIEW_BODY")
	opt := runtime.AgentRunOptions{Model: h.gateway.model(), Skill: "checkout-only"}
	_, refusalErr := h.rt.AssistantChat(deadline(t), a.ID, "do not send", opt)
	ref := lifeRefusal(t, refusalErr, runtime.RefusedSkill)
	if ref.Skill != "checkout-only" || strings.Contains(ref.Detail, " or ") || len(h.gateway.requests()) != 0 {
		t.Fatalf("main chat did not refuse outside its user scope: %+v", ref)
	}

	opt.Skill = "review"
	if _, err := h.rt.AssistantChat(deadline(t), a.ID, "review this", opt); err != nil {
		t.Fatal(err)
	}
	opt.Skill = ""
	if _, err := h.rt.AssistantChat(deadline(t), a.ID, "then explain", opt); err != nil {
		t.Fatal(err)
	}
	reqs := h.gateway.requests()
	if len(reqs) != 2 || !strings.Contains(reqs[0].System, "<skill name=\"review\" source=\"user\">\nMAIN_REVIEW_BODY\n</skill>") {
		t.Fatalf("selected user skill was not sent as labeled system context: %+v", reqs)
	}
	if strings.Contains(allText(reqs[1]), "MAIN_REVIEW_BODY") {
		t.Fatalf("ordinary turn replayed the skill: %q", allText(reqs[1]))
	}
	view, err := h.rt.ReadAssistantChat(t.Context(), a.ID)
	if err != nil || len(view.Turns) != 2 || view.Turns[0].Prompt != "review this" || view.Turns[1].Prompt != "then explain" {
		t.Fatalf("skill leaked into transcript or refusal saved a turn: %+v, %v", view, err)
	}
}
