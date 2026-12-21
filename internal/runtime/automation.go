package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/automation"
	"github.com/cheetahbyte/project-callosum/internal/history"
)

// A scheduled command (spec 0015) is a deterministic run: one exact
// command, launched at most once inside its start window, by the client
// call that owns it. It has no agent, conversation, model configuration,
// model request, usage or grant, and nothing here reads model settings or
// creates a provider. The call to RunCommand is the owner: it holds the
// run's OS-backed lock from before acceptance until it returns or its
// process dies, and nothing else ever fires the run.

type (
	// CommandRecord is a stored scheduled command run. It holds a
	// fingerprint of the command, never the command or its output.
	CommandRecord = history.AutomationRecord
	// CommandRecovery is the recorded decision for a scheduled command run
	// whose owner ended before settlement.
	CommandRecovery = history.AutomationRecovery
	// CommandOutcome is what the owner observed. A known exit status does
	// not establish which external effects happened.
	CommandOutcome = automation.Outcome
)

// Errors of RunCommand.
var (
	// ErrCommandInvalid refuses a request before anything was accepted:
	// its message says what is wrong without repeating the command.
	ErrCommandInvalid = errors.New("invalid scheduled command")
	// ErrCommandNotCommitted means the outcome of an owned run could not
	// be saved: the run stays unfinished until recovery records it, as
	// unknown if its launch intent had committed.
	ErrCommandNotCommitted = automation.ErrNotCommitted
)

// CommandRequest is one scheduled command a client submits.
type CommandRequest struct {
	// RequestID is the caller's dedupe key, required.
	RequestID string
	// At is the trigger. It must be in the future at acceptance; it is
	// stored in UTC.
	At time.Time
	// StartWithin is the positive launch window: the command may start
	// from At (inclusive) to At+StartWithin (exclusive), or never.
	StartWithin time.Duration
	// Timeout is the positive command limit, counted from launch.
	Timeout time.Duration
	// Cwd is the absolute directory the command runs in.
	Cwd string
	// Argv is the literal argument vector; Argv[0] is the absolute path of
	// the executable. Nothing is looked up, parsed or expanded.
	Argv []string
	// Stdout and Stderr receive the command's live output, at most
	// automation.MaxOutputBytes each followed by a truncation marker; nil
	// discards it. Output is never stored.
	Stdout, Stderr io.Writer
}

// CommandOutcomeName is the run outcome history records for o: completed
// for exit zero, cancelled for stopped, incomplete for unknown, and failed
// for every other disposition.
func CommandOutcomeName(o CommandOutcome) string {
	return history.AutomationOutcome(string(o.Disposition), o.ExitCode)
}

// CommandEventKind names what a CommandEvent reports.
type CommandEventKind string

// Command event kinds, in the order they can occur.
const (
	// CommandAccepted reports the durable acceptance (Record): the caller
	// must stay alive until the outcome, or nothing launches.
	CommandAccepted CommandEventKind = "accepted"
	// CommandWaiting reports that the owner waits for the trigger.
	CommandWaiting CommandEventKind = "waiting"
	// CommandLaunched reports that the command was started.
	CommandLaunched CommandEventKind = "launched"
	// CommandStopping reports that cancellation or the timeout is killing
	// the command's process group.
	CommandStopping CommandEventKind = "stopping"
)

// CommandEvent is one typed notice of RunCommand.
type CommandEvent struct {
	Kind   CommandEventKind
	RunID  string
	Record *CommandRecord // set for CommandAccepted
}

// CommandResult is what RunCommand returns.
type CommandResult struct {
	RunID string
	// Resent marks an exact resend of an accepted request: Record is the
	// original run, as stored now. Nothing waited, launched, took
	// ownership or was written.
	Resent bool
	Record CommandRecord
	// Outcome is the outcome of the run this call owned; zero for a
	// resend.
	Outcome CommandOutcome
}

// Success reports a command that exited zero with a committed outcome: the
// one this call owned, or the original run of a resend.
func (r CommandResult) Success() bool {
	if r.Resent {
		return r.Record.Outcome == "completed"
	}
	return r.Outcome.Success()
}

// RunCommand accepts req and owns its run until settlement, or reports the
// original run of an exact resend at once. It waits for the trigger,
// rechecks the bindings, the writer slot of Cwd and the window at
// dispatch, commits one launch intent before starting anything, launches
// at most once and settles exactly once. It never retries, queues or
// re-arms: a missed window, a refusal, a launch failure and a nonzero exit
// are outcomes. Cancelling ctx is the request to stop: before launch
// nothing starts; after launch the command's process group is killed and
// reaped. The command runs as this OS user with its native access, an
// empty environment and closed stdin; Cwd is not a sandbox.
//
// An invalid request is ErrCommandInvalid; a reused request ID is
// ErrRequestReused; in both nothing was accepted. A non-nil error with a
// RunID means an outcome that could not be saved (ErrCommandNotCommitted).
// emit may be nil.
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
	// A resend is matched before the clock and the file system are
	// consulted: it reports the original run even after its window passed
	// or its workspace is gone.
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
	case journal == nil: // accepted concurrently by another owner
		return CommandResult{RunID: rec.RunID, Resent: true, Record: rec}, nil
	}
	defer func() { _ = journal.Close() }() // releasing the lock cannot lose data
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

// clock is the wall clock of scheduled commands, without a monotonic
// reading: the trigger is wall time.
func (rt *Runtime) clock() func() time.Time {
	if rt.opt.Seams.Now != nil {
		return rt.opt.Seams.Now
	}
	return func() time.Time { return time.Now().Round(0) }
}

// openStore opens the history of the data directory. Unlike openHistory
// it needs no workspace: a scheduled command names its own directory.
func (rt *Runtime) openStore(ctx context.Context) (*history.Store, error) {
	switch {
	case rt.opt.DataDir == "":
		return nil, ErrNoDataDir
	case !filepath.IsAbs(rt.opt.DataDir):
		return nil, ErrDataDirRelative
	}
	return history.Open(ctx, rt.opt.DataDir)
}

// commandJournal commits the run's launch intent, accepted cancellation
// and settlement, each bounded by the store wait whether or not the run
// was cancelled.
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

// CommandRun returns the scheduled command run named by a full ID or a
// unique prefix, with its owner's liveness. It reads the store only: it
// never records recovery, launches or kills anything. No such run is
// ErrRunNotFound.
func (rt *Runtime) CommandRun(ctx context.Context, runID string) (CommandRecord, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return CommandRecord{}, err
	}
	defer func() { _ = store.Close() }()
	return store.InspectAutomation(ctx, runID)
}

// recoverCommands records a recovery decision for every scheduled command
// run whose owner ended before settlement and emits each one. It never
// re-arms, launches, kills or retries anything.
func recoverCommands(ctx context.Context, store *history.Store, emit func(Event)) error {
	recovered, err := store.RecoverAutomations(ctx)
	for _, r := range recovered {
		emit(Event{Kind: EventCommandRecovered, RunID: r.RunID, CommandRecovery: &r})
	}
	return err
}
