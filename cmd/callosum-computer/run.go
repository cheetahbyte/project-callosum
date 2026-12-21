package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// remoteHub bridges runtime.ComputerHub to the live Hub without moving any
// selection, tool admission, operation ID or outcome policy out of Runtime
// and computer.Hub. This runtime does not own the Computer connection.
type remoteHub struct{ client controlClient }

func (h remoteHub) Do(ctx context.Context, req computer.Request, _ func(string)) computer.Outcome {
	reply, sent, err := h.client.call(ctx, controlRequest{Op: "operation", Operation: &req})
	if got := reply.Outcome; err == nil && got != nil && got.OperationID == req.OperationID &&
		got.Computer == req.Computer && got.Workspace == req.Workspace && got.Capability == req.Capability {
		return *got
	}
	out := computer.Outcome{OperationID: req.OperationID, Computer: req.Computer, Workspace: req.Workspace, Capability: req.Capability}
	if sent {
		out.Status = computer.StatusInterrupted
		out.Error = "the Computer owner did not confirm the operation; its effect is unknown and it was not replayed"
	} else {
		out.Status = computer.StatusDisconnected
		out.Error = "the Computer owner is unavailable; nothing was sent"
	}
	return out
}

func runtimeRun(c command, args []string) error {
	fs := flags("runtime run")
	state := fs.String("state", "", "")
	id := fs.String("computer", "", "")
	workspace := fs.String("computer-workspace", "", "")
	cwd := fs.String("cwd", ".", "")
	home, _ := os.UserHomeDir()
	data := fs.String("data", runtime.DefaultDataDir(os.Getenv("CALLOSUM_HOME"), home), "")
	timeout := fs.Duration("timeout", 5*time.Minute, "")
	retain := fs.Bool("retain", false, "")
	if err := parse(fs, args, 1, "--state, --computer and --computer-workspace are", state, id, workspace); err != nil {
		return err
	}
	if *timeout <= 0 || strings.TrimSpace(fs.Arg(0)) == "" {
		return fmt.Errorf("%w: a positive --timeout and a non-empty prompt are required", errUsage)
	}
	client, err := controlFor(*state)
	if err != nil {
		return err
	}
	// Check that an owner is serving before admitting a run. Being paired,
	// connected and advertised are still checked by the hub on dispatch.
	ping, cancel := context.WithTimeout(c.ctx, controlTimeout)
	_, _, err = client.call(ping, controlRequest{Op: "computers"})
	cancel()
	if err != nil {
		return err
	}
	local, err := filepath.Abs(*cwd)
	if err != nil {
		return err
	}
	rt := runtime.New(runtime.Options{DataDir: *data, Workspace: local, UserHome: home, Environment: os.Getenv, Computers: remoteHub{client: client}})
	ctx, stop := context.WithTimeout(c.ctx, *timeout)
	defer stop()
	return execute(ctx, c, rt, runtime.Request{Prompt: fs.Arg(0), Computer: *id, ComputerWorkspace: *workspace, Retain: *retain})
}

func execute(ctx context.Context, c command, rt *runtime.Runtime, req runtime.Request) error {
	var runID string
	result, err := rt.Run(ctx, req, func(e runtime.Event) {
		if e.Kind == runtime.EventAccepted {
			runID = e.Accepted.RunID
			_, _ = fmt.Fprintf(c.diag, "run=%s conversation=%s computer=%q computer_workspace=%q\n", runID, e.Accepted.ConversationID, req.Computer, req.ComputerWorkspace)
		}
	})
	if err != nil {
		return err
	}
	if err := showTrace(c, rt, runID); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(c.diag, "run=%s outcome=%s\n", runID, result.Outcome)
	if _, err := io.WriteString(c.out, result.Text); err != nil {
		return err
	}
	if result.Failure != nil {
		return result.Failure
	}
	if result.Outcome != inference.OutcomeCompleted {
		return fmt.Errorf("run %s: %s", runID, result.Outcome)
	}
	return nil
}

// showTrace reads the durable record, not hub logs or model messages. A
// cancelled run still renders its recorded operations, without payloads.
func showTrace(c command, rt *runtime.Runtime, runID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), controlTimeout)
	defer cancel()
	rec, err := rt.RunRecord(ctx, runID)
	if err != nil {
		return fmt.Errorf("could not read operation trace for run %s: %w", runID, err)
	}
	for _, entry := range rec.Entries {
		if op := entry.Operation; op != nil && (op.Tool == "computer_read" || op.Tool == "computer_list") {
			_, _ = fmt.Fprintf(c.diag, "run=%s operation=%s tool=%s outcome=%s effect=%s\n", runID, op.ID, op.Tool, op.Outcome, op.Effect)
		}
	}
	return nil
}
