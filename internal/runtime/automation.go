package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/automation"
	"github.com/cheetahbyte/project-callosum/internal/history"
)

type (
	CommandRecord   = history.AutomationRecord
	CommandRecovery = history.AutomationRecovery
	CommandOutcome  = automation.Outcome
)

var (
	ErrCommandInvalid      = errors.New("invalid scheduled command")
	ErrCommandNotCommitted = automation.ErrNotCommitted
)

type CommandRequest struct {
	RequestID      string
	At             time.Time
	StartWithin    time.Duration
	Timeout        time.Duration
	Cwd            string
	Argv           []string
	Stdout, Stderr io.Writer
}

func CommandOutcomeName(o CommandOutcome) string {
	return history.AutomationOutcome(string(o.Disposition), o.ExitCode)
}

type CommandEventKind string

const (
	CommandAccepted CommandEventKind = "accepted"
	CommandWaiting  CommandEventKind = "waiting"
	CommandLaunched CommandEventKind = "launched"
	CommandStopping CommandEventKind = "stopping"
)

type CommandEvent struct {
	Kind   CommandEventKind
	RunID  string
	Record *CommandRecord
}

type CommandResult struct {
	RunID   string
	Resent  bool
	Record  CommandRecord
	Outcome CommandOutcome
}

func (r CommandResult) Success() bool {
	if r.Resent {
		return r.Record.Outcome == "completed"
	}
	return r.Outcome.Success()
}

func (rt *Runtime) RunCommand(ctx context.Context, req CommandRequest, emit func(CommandEvent)) (CommandResult, error) {
	if emit == nil {
		emit = func(CommandEvent) {}
	}
	spec, err := automation.Normalize(automation.Request{
		RequestID: req.RequestID, At: req.At, StartWithin: req.StartWithin, Timeout: req.Timeout, Cwd: req.Cwd, Argv: req.Argv,
	})
	if err != nil {
		return CommandResult{}, fmt.Errorf("%w: %w", ErrCommandInvalid, err)
	}
	open, cancel := rt.bounded(ctx)
	store, err := rt.openStore(open)
	cancel()
	if err != nil {
		return CommandResult{}, err
	}
	defer func() { _ = store.Close() }()

	want := history.Automation{
		RequestID: spec.RequestID, Workspace: spec.Workspace, Fingerprint: spec.Fingerprint,
		At: spec.At, Deadline: spec.Deadline, Timeout: spec.Timeout,
	}
	find, cancel := rt.bounded(ctx)
	rec, found, err := store.ResentAutomation(find, want)
	cancel()
	switch {
	case err != nil:
		return CommandResult{}, err
	case found:
		return CommandResult{RunID: rec.RunID, Resent: true, Record: rec}, nil
	}

	now := rt.clock()
	bound, err := automation.Bind(spec, now())
	if err != nil {
		return CommandResult{}, fmt.Errorf("%w: %w", ErrCommandInvalid, err)
	}
	want.Computer, want.User = bound.Computer, bound.User
	rt.hit("automation-accept")
	accept, cancel := rt.bounded(ctx)
	journal, rec, err := store.AcceptAutomation(accept, want)
	cancel()
	switch {
	case err != nil:
		return CommandResult{}, err
	case journal == nil:
		return CommandResult{RunID: rec.RunID, Resent: true, Record: rec}, nil
	}
	defer func() { _ = journal.Close() }()
	rt.hit("automation-accepted")
	emit(CommandEvent{Kind: CommandAccepted, RunID: journal.RunID, Record: &rec})

	out, err := automation.Run(ctx, bound, &commandJournal{rt: rt, run: journal}, automation.Options{
		Stdout: req.Stdout, Stderr: req.Stderr, Now: now, Sleep: rt.opt.Seams.Sleep,
		Observe: func(e automation.Event) {
			emit(CommandEvent{Kind: CommandEventKind(e), RunID: journal.RunID})
			rt.hit("automation-" + string(e))
		},
	})
	return CommandResult{RunID: journal.RunID, Record: rec, Outcome: out}, err
}

func (rt *Runtime) clock() func() time.Time {
	if rt.opt.Seams.Now != nil {
		return rt.opt.Seams.Now
	}
	return func() time.Time { return time.Now().Round(0) }
}

type commandJournal struct {
	rt  *Runtime
	run *history.AutomationRun
}

func (j *commandJournal) Intent(ctx context.Context) error {
	j.rt.hit("automation-before-intent")
	ctx, cancel := j.rt.bounded(ctx)
	defer cancel()
	if err := j.run.Intent(ctx); err != nil {
		return err
	}
	j.rt.hit("automation-intent")
	return nil
}

func (j *commandJournal) Stopping(ctx context.Context) error {
	ctx, cancel := j.rt.bounded(ctx)
	defer cancel()
	if err := j.run.Stopping(ctx); err != nil {
		return err
	}
	j.rt.hit("automation-stop-committed")
	return nil
}

func (j *commandJournal) Settle(ctx context.Context, o automation.Outcome) error {
	j.rt.hit("automation-settle")
	ctx, cancel := j.rt.bounded(ctx)
	defer cancel()
	if err := j.run.Settle(ctx, string(o.Disposition), o.Reason, o.Launched, o.ExitCode); err != nil {
		return err
	}
	j.rt.hit("automation-settled")
	return nil
}

func (rt *Runtime) CommandRun(ctx context.Context, runID string) (CommandRecord, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return CommandRecord{}, err
	}
	defer func() { _ = store.Close() }()
	return store.InspectAutomation(ctx, runID)
}

func recoverCommands(ctx context.Context, store *history.Store, emit func(Event)) error {
	recovered, err := store.RecoverAutomations(ctx)
	for _, r := range recovered {
		emit(Event{Kind: EventCommandRecovered, RunID: r.RunID, CommandRecovery: &r})
	}
	return err
}
