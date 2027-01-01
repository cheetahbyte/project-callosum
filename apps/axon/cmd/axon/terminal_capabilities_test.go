package main

import (
	"context"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// coreSession has no optional capability: embedding the interface promotes
// only its core methods.
type coreSession struct {
	terminalSession
	prompts chan string
}

func (c coreSession) Prompt(_ context.Context, text string, _ []core.Image) error {
	c.prompts <- text
	return nil
}

func (c coreSession) Done() <-chan struct{} { return nil }

func coreUI() (*attachUI, coreSession) {
	a := hostedShortcutUI()
	a.screen.EndStart()
	a.localSettings = config.Settings{ChangeDirectory: true}
	c := coreSession{prompts: make(chan string, 1)}
	a.client = c
	return a, c
}

func TestCoreSessionRefusesOptionalCommandsWithoutPromptingTheHost(t *testing.T) {
	for _, name := range []string{"model", "effort", "scoped", "cd", "compact", "handoff", "btw", "ro", "context", "mcp", "tasks", "agents", "resume"} {
		t.Run(name, func(t *testing.T) {
			a, _ := coreUI()
			for _, it := range a.completionItems(true) {
				if it.Value == "/"+name {
					t.Errorf("completion offers /%s", name)
				}
			}
			before := a.screen.NextSeq()
			a.submit("/"+name+" x", modeSend)
			if a.screen.NextSeq() == before {
				t.Error("no notice")
			}
			if a.tasks != nil || a.agentPanel != nil || a.picker != nil || a.btw != nil || a.task != "" {
				t.Error("the command opened a panel or became a prompt")
			}
		})
	}
}

func TestCoreSessionStillPrompts(t *testing.T) {
	a, c := coreUI()
	a.submit("hello", modeSend)
	if r := nextRPCResult(t, a); r.err != nil || <-c.prompts != "hello" {
		t.Fatalf("prompt failed: %v", r.err)
	}
}

func TestCoreSessionKeepsInputItCannotQueue(t *testing.T) {
	a, _ := coreUI()
	a.running, a.opID = true, "op"
	a.editor.SetText("steer this")
	a.key(tui.Key{Name: "enter"})
	if got := a.editor.Text(); got != "steer this" {
		t.Errorf("draft = %q", got)
	}
	if a.queueBusy || len(a.queued) != 0 {
		t.Error("the input counts as queued")
	}
	if got := a.localHint(80); got != "" {
		t.Errorf("hint offers queueing: %q", got)
	}
}

func TestCoreSessionSkipsOptionalBackgroundReads(t *testing.T) {
	a, _ := coreUI()
	a.loadModelCatalog(false)
	if a.modelCatalogBusy || a.screen.NextSeq() != 0 {
		t.Error("startup waits for or complains about a model catalog")
	}
	a.openResult("call")
	if a.attachHint == "" || a.result != nil {
		t.Error("a click on a tool call gives no answer")
	}
	a.key(tui.Key{Name: "ctrl+p"})
	if a.modelChanging || a.picker != nil || a.screen.NextSeq() == 0 {
		t.Error("Ctrl+P did not say that models cannot be switched")
	}
}

func TestCoreSessionLevelsCannotBeCycled(t *testing.T) {
	a, _ := coreUI()
	a.state.Levels, a.state.Thinking = []string{"low", "high"}, "low"
	a.key(tui.Key{Name: "shift+tab"})
	if a.modelChanging || a.state.Thinking != "low" {
		t.Error("the thinking level changed")
	}
}

func TestCoreSessionDoesNotOpenAQuestionItCannotAnswer(t *testing.T) {
	a, _ := coreUI()
	before := a.screen.NextSeq()
	a.openQuestion(&terminalapi.QuestionEvent{QuestionID: "q"})
	if a.choice != nil || a.question != nil || a.screen.NextSeq() == before {
		t.Error("opened a question, or hid it")
	}
}

type stateSession struct{ coreSession }

func (stateSession) State(context.Context) (terminalapi.StateResult, error) {
	return terminalapi.StateResult{Cwd: "/work"}, nil
}

func TestStateRefreshWorksWithoutAgentControls(t *testing.T) {
	a, c := coreUI()
	a.client = stateSession{c}
	a.refreshHostedRuntime()
	r := nextRPCResult(t, a)
	if r.err != nil {
		t.Fatal(r.err)
	}
	r.fn()
	if a.state.Cwd != "/work" || !a.agentUnsupported || a.agentLoading {
		t.Errorf("state %+v, unsupported %v, loading %v", a.state, a.agentUnsupported, a.agentLoading)
	}
}
