package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// localAgentChat is a subscription to a turn, not the turn's owner.
func localAgentChat(rt *runtime.Runtime, project, assistant, prompt string, opt runtime.AgentRunOptions, timeout time.Duration, out, diag io.Writer) (runtime.AgentRun, int) {
	var result runtime.AgentRun
	c, workspace, err := chatHost(rt, dataDir())
	if err != nil {
		return result, shown(err, diag)
	}
	defer c.CloseIdleConnections()
	id := opt.ID
	if id == "" {
		id = rand.Text()
	}
	req := wire.LocalChatRequest{RequestID: id, Workspace: workspace, AssistantID: assistant, ProjectID: project, Prompt: prompt, Skill: opt.Skill, Attachments: opt.Attachments, Questions: opt.Questions, Upstream: opt.Model.Upstream, Model: opt.Model.Model, Effort: opt.Model.Effort, TimeoutMS: timeout.Milliseconds()}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			cancel(terminal.ErrInterruptRun)
		case <-ctx.Done():
		}
	}()
	if err = prepareDesktopRuntime(ctx, c, workspace); err != nil {
		_, _ = fmt.Fprintln(diag, "callosum: local runtime unavailable; nothing was sent:", err)
		return result, 1
	}
	h := hostedAssistants{c: c, out: out, errOut: diag}
	err = hostedTurnWithStart(ctx, c, id, func(ctx context.Context) (wire.StartResponse, error) { return c.LocalChat(ctx, req) }, func(start wire.StartResponse) {
		result = runtime.AgentRun{RequestID: id, RunID: start.Run.RunID, ConversationID: start.Run.ConversationID, Live: true}
		_, _ = fmt.Fprintf(diag, "conversation=%s run=%s request=%s\n", result.ConversationID, result.RunID, id)
	}, func(frame wire.Frame) error { return h.localFrame(&result, frame) })
	if err != nil {
		return result, h.failed(err)
	}
	return result, outcomeStatus(result.Outcome)
}

func (h hostedAssistants) localFrame(run *runtime.AgentRun, f wire.Frame) error {
	var result *wire.Result
	var text string
	if s := f.Snapshot; s != nil {
		text, result = s.Text, s.Result
		snapshotDiagnosticLines(h.errOut, s)
	} else {
		e := f.Event
		switch e.Kind {
		case wire.EventDiagnostic:
			diagnosticLine(h.errOut, e.Diagnostic)
		case wire.EventText:
			text = e.Text
		case wire.EventOutcome:
			result = e.Result
		case wire.EventProjectSession:
			h.projectSession(*e.ProjectSession)
		default:
			eventLine(h.errOut, *e)
		}
	}
	if text != "" {
		if _, err := io.WriteString(h.out, text); err != nil {
			return err
		}
	}
	if result != nil {
		run.Live = false
		run.Outcome = result.Outcome
		report(h.errOut, hostedResult(run.RunID, result))
		if result.Outcome == "failed" {
			_, _ = fmt.Fprintln(h.errOut, "callosum: hosted chat failed")
		}
	}
	return nil
}
