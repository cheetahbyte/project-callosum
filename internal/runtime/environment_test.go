package runtime_test

import (
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

const baseMarker = "Callosum runs you as an agent for the user."

func TestAgentRunsReceiveBaseGuidanceAndActualEnvironment(t *testing.T) {
	for name, req := range map[string]runtime.Request{
		"durable":   {Prompt: "go"},
		"read-only": {Prompt: "go", ReadOnly: true},
		"ephemeral": {Prompt: "go", Ephemeral: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newSkillsHost(t)
			cmd := exec.CommandContext(t.Context(), "git", "init", "-q", "-b", "topic/one")
			cmd.Dir = h.workspace
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git init: %v: %s", err, out)
			}
			settingsWrite(t, filepath.Join(h.workspace, "AGENTS.md"), "PROJECT-RULE\n")
			if res, _, err := h.run(req); err != nil || res.Outcome != inference.OutcomeCompleted {
				t.Fatalf("run: %+v, %v", res, err)
			}
			sys := h.gateway.requests()[0].System
			if strings.Contains(sys, "Code Mode") == req.ReadOnly {
				t.Error("Code Mode guidance must match available tools")
			}
			for _, want := range []string{
				"Workspace: " + strconv.Quote(h.workspace) + "\n", "Platform: " + goruntime.GOOS + "\n", `Git branch: "topic/one"`, "PROJECT-RULE",
			} {
				if !strings.Contains(sys, want) {
					t.Errorf("system lacks %q:\n%s", want, sys)
				}
			}
			if !strings.HasPrefix(sys, baseMarker) || strings.Count(sys, baseMarker) != 1 {
				t.Errorf("system does not start with one copy of the base guidance:\n%s", sys)
			}
			if got := strings.Contains(sys, "This turn is read-only"); got != req.ReadOnly {
				t.Errorf("read-only notice = %t, want %t", got, req.ReadOnly)
			}
		})
	}
}

func TestSystemPromptIsStableUntilTheBranchChanges(t *testing.T) {
	h := newSkillsHost(t)
	_, seen, err := h.run(runtime.Request{Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	conv := seen.accepted(t).ConversationID
	if _, _, err = h.run(runtime.Request{Prompt: "two", Conversation: conv}); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "git", "init", "-q", "-b", "later")
	cmd.Dir = h.workspace
	if out, gitErr := cmd.CombinedOutput(); gitErr != nil {
		t.Fatalf("git init: %v: %s", gitErr, out)
	}
	if _, _, err = h.run(runtime.Request{Prompt: "three", Conversation: conv}); err != nil {
		t.Fatal(err)
	}
	reqs := h.gateway.requests()
	if reqs[0].System != reqs[1].System || strings.Contains(reqs[0].System, "Git branch") {
		t.Errorf("unchanged turns sent %q then %q", reqs[0].System, reqs[1].System)
	}
	if !strings.Contains(reqs[2].System, `Git branch: "later"`) {
		t.Errorf("the new branch is missing: %q", reqs[2].System)
	}
}

func TestBaseGuidanceOpensNoNewInstructionSources(t *testing.T) {
	h := newSkillsHost(t)
	settingsWrite(t, filepath.Join(h.home, ".agents", "AGENTS.md"), "HOME-RULE\n")
	h.put(h.home, "review", "REVIEW-RULE")
	h.gateway = newScripted(t, func(_ int, req wire.Request) string {
		if strings.Contains(allText(req), "CHILD-BRIEF") && !strings.Contains(req.System, baseMarker) {
			return answer("child done")
		}
		if len(req.Messages) == 1 {
			return calls(callBlock("d", "delegate", `{"brief":"CHILD-BRIEF"}`))
		}
		return answer("done")
	})
	if res, _, err := h.run(runtime.Request{Prompt: "go"}); err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	var children int
	for _, req := range h.gateway.requests() {
		if strings.Contains(req.System, "HOME-RULE") || strings.Contains(req.System, "available_skills") {
			t.Errorf("an unselected source was sent: %q", req.System)
		}
		if !strings.Contains(req.System, baseMarker) {
			children++
			if req.System != "Your delegation role is worker. You cannot delegate." {
				t.Errorf("child system = %q", req.System)
			}
		}
	}
	if children != 1 {
		t.Errorf("child requests = %d, want 1", children)
	}
}
