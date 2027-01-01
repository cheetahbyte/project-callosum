package subagent

import (
	"context"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

const leadRole = "You are a lead agent."

// systemCapture records the system prompt of the model request it answers.
func systemCapture(got *string) core.Provider {
	return delegationProvider(func(req core.Request) core.Message {
		*got = req.System
		return core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "done"}}}
	})
}

func leadPromptManager(t *testing.T) *Manager {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return delegationManager(t, 8)
}

func runForSystem(t *testing.T, c *child) {
	t.Helper()
	if err := c.agent.Run(context.Background(), core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "work"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestLeadSystemPromptCarriesLeadRoleInBothPromptModes(t *testing.T) {
	for _, appendMode := range []bool{false, true} {
		name := "replace"
		if appendMode {
			name = "append"
		}
		t.Run(name, func(t *testing.T) {
			m := leadPromptManager(t)
			m.o.ParentSystem = func() string { return "ROOT PROMPT" }
			var system string
			lead := delegationChild(t, m, Definition{Name: "lead", Enabled: true, Append: appendMode, Tools: []string{"read"}, Body: "LEAD BODY"}, systemCapture(&system))
			runForSystem(t, lead)
			if !strings.Contains(system, "LEAD BODY") || !strings.Contains(system, "<lead_agent_context>") || !strings.Contains(system, leadRole) {
				t.Fatalf("lead system lacks base or role:\n%s", system)
			}
		})
	}
}

func TestChildWithoutDelegationGetsNoLeadRole(t *testing.T) {
	m := leadPromptManager(t)
	var system string
	child := delegationChild(t, m, m.o.Definitions[1], systemCapture(&system))
	runForSystem(t, child)
	if system == "" || strings.Contains(system, leadRole) {
		t.Fatalf("ordinary child system:\n%s", system)
	}
}

func TestWorkerInheritsLeadBasePromptWithoutLeadRole(t *testing.T) {
	m := leadPromptManager(t)
	m.o.ParentSystem = func() string { return "ROOT PROMPT" }
	lead := delegationChild(t, m, Definition{Name: "lead", Enabled: true, Append: true, Tools: []string{"read"}, Body: "LEAD BODY"}, nil)
	var system string
	// Named "lead" so the helper marks it canDelegate: a leaf must still get no role.
	worker := delegationChild(t, lead.delegates, Definition{Name: "lead", Enabled: true, Append: true, Tools: []string{"*"}}, systemCapture(&system))
	runForSystem(t, worker)
	if !strings.Contains(system, "LEAD BODY") {
		t.Fatalf("worker did not inherit the lead's prompt through ParentSystem:\n%s", system)
	}
	if strings.Contains(system, leadRole) {
		t.Fatalf("lead role leaked to worker:\n%s", system)
	}
}

func TestDelegationGuidanceIsOfferedOnlyToRoot(t *testing.T) {
	m := leadPromptManager(t)
	lead := delegationChild(t, m, m.o.Definitions[0], nil)
	const guidance = "Enable can_delegate when assigning a coordinating lead."
	if !strings.Contains(m.agentSpec().Description, guidance) {
		t.Fatal("root Agent tool lacks delegation guidance")
	}
	if strings.Contains(lead.delegates.agentSpec().Description, guidance) {
		t.Fatal("lead's worker Agent tool offers delegation guidance")
	}
}
