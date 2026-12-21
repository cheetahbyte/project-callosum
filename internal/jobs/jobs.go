// Package jobs is the runtime's owner of background jobs: commands a user
// starts explicitly, without a model, that keep running while the caller
// does something else.
//
//	m, err := jobs.Open(ctx, home)
//	defer m.Close() // stops and reaps the jobs this Manager owns
//	h, err := m.Start(ctx, jobs.Request{Workspace: dir, Command: argv, Observe: show})
//	// Start has returned; the command is running.
//	job, err := m.Status(ctx, dir, h.ID)
//	info, err := m.Output(ctx, dir, h.ID, 0, os.Stdout)
//	job, err = m.RequestStop(ctx, dir, h.ID) // or Stop, which waits
//	<-h.Done()
//
// Any client embeds it the same way; nothing here knows about a command
// line or a terminal, and no model starts, lists or stops a job. The Manager that starts a job owns it until it is settled: it holds
// the job's owner lock and the Workspace's writer slot (see
// localtools.OpenNative), supervises the process group, records the ending
// in the history database (see history.Store.AcceptJob) and tells the
// Request's observer. A Manager in another process on the same data
// directory is a second client: it can list, inspect, read output and
// request a stop, which the owner carries out.
//
// A job lives only as long as its owner. There is no daemon and no detached
// worker: Close, or the end of the embedding process, ends the jobs. If the
// owner dies without settling, a guard that leads the process group kills
// the group, and the job is reported as StateUnknown from then on: its exit
// status was never recorded and what it changed is not known. Nothing is
// ever started again, retried or resumed, and a group without an owner is
// never signalled.
//
// A job needs no grant: like an agent run it is trusted by default (ADR
// 0011), and a client chooses nothing about that. What the runtime keeps is
// writer coordination. A job holds its Workspace's writer slot from
// acceptance to settlement, so a job and an agent run never work in one
// workspace at the same time: whichever comes second is refused at once,
// nothing is queued and nothing is retried. Other workspaces stay usable.
//
// The command is an argument vector run without a shell in the Workspace
// directory, with stdin from /dev/null and this process's environment
// except SOMA_TOKEN. It runs as the OS user with that user's access; this
// is not a sandbox, and stopping a command does not undo what it did.
//
// The database holds no command line and no output. Both are managed files
// under home/jobs/ID, in plaintext, until RemoveOutput deletes them. stdout
// and stderr are recorded together in arrival order, in segments of
// SegmentBytes; the first segment and the two latest are kept, so at most
// MaxOutputBytes are stored and the start and the end of long output
// survive. Output writes a marker where segments were dropped.
package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

// State is where a job is in its life.
type State string

const (
	// StateStarting means the job is accepted and its command is not yet
	// known to run.
	StateStarting State = "starting"
	// StateRunning means the command was launched and has not been reaped.
	StateRunning State = "running"
	// StateStopping means a stop was recorded and the owner has not settled yet.
	StateStopping State = "stopping"
	// StateExited means the command ended by itself; ExitCode is set.
	StateExited State = "exited"
	// StateStopped means a stop was sent before the command was reaped.
	StateStopped State = "stopped"
	// StateTimedOut means the job's timeout stopped the command.
	StateTimedOut State = "timed_out"
	// StateLaunchFailed means the job was accepted but no command could start.
	StateLaunchFailed State = "launch_failed"
	// StateUnknown means the job has no recorded ending and no owner. It may
	// have run, finished or changed things; its exit status is unknown.
	StateUnknown State = "unknown"
)

// Settled reports whether the owner recorded how the job ended.
func (s State) Settled() bool {
	return s == StateExited || s == StateStopped || s == StateTimedOut || s == StateLaunchFailed
}

const (
	// DefaultTimeout applies when a Request gives none.
	DefaultTimeout = 30 * time.Minute
	// MaxTimeout is the longest a job may run.
	MaxTimeout = 24 * time.Hour
	// DefaultGrace is how long a stopped command has between SIGTERM and
	// SIGKILL.
	DefaultGrace = 3 * time.Second
	// MaxCommandBytes bounds the argument vector of a job.
	MaxCommandBytes = 64 << 10
	// MaxRecentJobs bounds a discovery read, including the default response.
	MaxRecentJobs = 50
	// SegmentBytes is the size of one output segment.
	SegmentBytes = 256 << 10
	// MaxOutputBytes is the most output kept for one job.
	MaxOutputBytes = 3 * SegmentBytes

	// minPrefix is the shortest prefix that names a job.
	minPrefix = 4

	commandFile = "command.json"
	// stopPoll is how often an owner looks for a stop recorded by another
	// client, and how often Stop looks for the settlement.
	stopPoll = 100 * time.Millisecond
	// pipeDelay bounds the wait for output from descendants that left the
	// process group and still hold the pipe.
	pipeDelay = 2 * time.Second
	// settleWait bounds the commit of a job's ending.
	settleWait = 10 * time.Second
)

var (
	// ErrInvalid refuses a malformed Request.
	ErrInvalid = errors.New("invalid job request")
	// ErrWorkspaceBusy means an agent run or another job holds the
	// Workspace's writer slot; nothing was recorded or started. A
	// *BusyError names the job, if it is one.
	ErrWorkspaceBusy = errors.New("the workspace is in use by an agent run or another job")
	// ErrWorkspace means the Workspace cannot be opened.
	ErrWorkspace = errors.New("the workspace cannot be opened")
	// ErrOwnerLost means the job has no owner, so nothing can stop it.
	ErrOwnerLost = errors.New("the job has no owner")
	// ErrActive means the job is not settled and still has an owner.
	ErrActive = errors.New("the job is still owned; stop it first")
	// ErrNotFound means the workspace has no job with that ID or prefix.
	ErrNotFound = history.ErrJobNotFound
	// ErrAmbiguous means the prefix names more than one job.
	ErrAmbiguous = history.ErrJobAmbiguous
	// ErrClosed means the Manager was closed.
	ErrClosed = errors.New("the job manager is closed")
	// ErrRequestReused means the request ID names different job input.
	ErrRequestReused = history.ErrJobRequestReused
)

// BusyError is ErrWorkspaceBusy for a workspace that the living job JobID
// holds.
type BusyError struct{ JobID string }

func (e *BusyError) Error() string {
	return fmt.Sprintf("job %s is running in the workspace", e.JobID)
}

// Unwrap returns ErrWorkspaceBusy.
func (e *BusyError) Unwrap() error { return ErrWorkspaceBusy }

// Job is one job as a client sees it.
type Job struct {
	ID        string
	Workspace string
	State     State
	// Command is the argument vector, or nil once RemoveOutput deleted the
	// managed files (Removed).
	Command    []string
	Removed    bool
	Timeout    time.Duration
	AcceptedAt time.Time
	StartedAt  time.Time // zero until the command is launched
	EndedAt    time.Time // zero until the job is settled
	// PID is the command's process ID, 0 if it was never launched.
	PID int
	// ExitCode is set for a reaped command, as 128+n after signal n.
	ExitCode *int
	// OutputBytes counts what the command has written, kept or not.
	OutputBytes int64
	// OutputIncomplete means output was lost beyond the documented
	// dropping of middle segments.
	OutputIncomplete bool
	StopRequested    bool
}

// EventKind names what an Event reports.
type EventKind int

const (
	// EventStarted means the command was launched. It is always the first
	// event.
	EventStarted EventKind = iota + 1
	// EventOutput means more output is stored; Job.OutputBytes is the new
	// total.
	EventOutput
	// EventStopping means the owner began stopping the command.
	EventStopping
	// EventSettled means the job ended and its ending was recorded, or Err says
	// why it could not be; the job is then StateUnknown, as every client sees
	// it, and Err names the ending the owner observed. It is always the last
	// event.
	EventSettled
)

// Event is one notification about a job its Manager owns. It carries no
// output; read that with Output.
type Event struct {
	Kind EventKind
	Job  Job
	// Err is set on EventSettled when the ending could not be recorded.
	// Other clients then see the job as StateUnknown.
	Err error
}

// Request describes a job to start.
type Request struct {
	// Workspace is the absolute directory the command runs in. Jobs are
	// kept under its path free of symlinks, as conversations are.
	Workspace string
	// Command is the argument vector; Command[0] is looked up on PATH
	// unless it contains a slash.
	Command []string
	// Timeout stops the command; 0 means DefaultTimeout.
	Timeout time.Duration
	// Grace separates SIGTERM from SIGKILL; 0 means DefaultGrace.
	Grace time.Duration
	// Observe, if set, receives the job's events one at a time, from the
	// Manager's goroutines. It must return promptly.
	Observe func(Event)
}

// Manager owns the jobs it starts and is a client of every other job in
// its data directory. It is safe for concurrent use.
type Manager struct {
	store *history.Store
	files *os.Root

	mu     sync.Mutex
	owned  map[string]*Handle
	closed bool
	wg     sync.WaitGroup
}

// Open opens the job manager of the data directory home, creating the
// history database and the jobs directory if needed.
func Open(ctx context.Context, home string) (*Manager, error) {
	store, err := history.Open(ctx, home)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "jobs")
	err = os.MkdirAll(dir, 0o700)
	var files *os.Root
	if err == nil {
		files, err = os.OpenRoot(dir)
	}
	if err != nil {
		_ = store.Close() // the directory error is the one to report
		return nil, errors.New("jobs: cannot open the jobs directory")
	}
	return &Manager{store: store, files: files, owned: map[string]*Handle{}}, nil
}

// Close stops the jobs this Manager owns, waits until they are reaped and
// settled, and releases the data directory.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	for _, h := range m.owned {
		h.requestStop()
	}
	m.mu.Unlock()
	m.wg.Wait()
	return errors.Join(m.store.Close(), m.files.Close())
}

// Handle is a job owned by this Manager.
type Handle struct {
	// ID is the job's ID.
	ID string

	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}

	mu  sync.Mutex // serializes events and guards job and err
	job Job
	err error
	obs func(Event)
}

// Done is closed once the job is settled and its EventSettled delivered.
func (h *Handle) Done() <-chan struct{} { return h.done }

// Result returns the job as its owner last knew it, final after Done, and
// the error, if any, that kept its ending from being recorded. Without a
// recorded ending the job is StateUnknown with no exit code.
func (h *Handle) Result() (Job, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.job, h.err
}

func (h *Handle) requestStop() { h.stopOnce.Do(func() { close(h.stop) }) }

// emit applies change to the job and delivers an event of kind.
func (h *Handle) emit(kind EventKind, change func(*Job)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(&h.job)
	if h.obs != nil {
		h.obs(Event{Kind: kind, Job: h.job, Err: h.err})
	}
}

// Start accepts a job and launches its command. It returns as soon as the
// command runs; the job then continues under this Manager, independent of
// ctx, until it exits, is stopped, times out, or the Manager is closed.
//
// A refusal (ErrInvalid, ErrWorkspace, ErrWorkspaceBusy, ErrClosed) records
// and starts nothing. If the command cannot be launched after acceptance,
// the job is settled as StateLaunchFailed and the error names it.
func (m *Manager) Start(ctx context.Context, r Request) (*Handle, error) {
	if err := r.normalize(); err != nil {
		return nil, err
	}
	h, err := m.startNormalized(ctx, r, "", "")
	if err != nil {
		return nil, err
	}
	return h, nil
}

// StartOnce starts a job or returns the job previously accepted for this
// request ID in the workspace. An accepted launch failure is a job state,
// not a refusal. A duplicate never invokes Observe or launches a command.
func (m *Manager) StartOnce(ctx context.Context, requestID string, r Request) (Job, bool, error) {
	if strings.TrimSpace(requestID) == "" || len(requestID) > 128 || strings.IndexFunc(requestID, unicode.IsControl) >= 0 {
		return Job{}, false, fmt.Errorf("%w: a valid request ID is required", ErrInvalid)
	}
	if err := r.normalize(); err != nil {
		return Job{}, false, err
	}
	for _, arg := range r.Command {
		if !utf8.ValidString(arg) {
			return Job{}, false, fmt.Errorf("%w: request IDs require UTF-8 arguments", ErrInvalid)
		}
	}
	// Use the normalized input so an explicit default and an omitted
	// default identify the same job. Do not retain the arguments here.
	raw, err := json.Marshal(struct {
		Command []string
		Timeout time.Duration
		Grace   time.Duration
	}{Command: r.Command, Timeout: r.Timeout, Grace: r.Grace})
	if err != nil {
		return Job{}, false, fmt.Errorf("%w: the command cannot be recorded", ErrInvalid)
	}
	sum := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(sum[:])
	lookup := func() (Job, bool, error) {
		rec, readErr := m.store.JobByReceipt(ctx, r.Workspace, requestID, fingerprint)
		if readErr != nil || rec.ID == "" {
			return Job{}, false, readErr
		}
		return m.job(rec), true, nil
	}
	if job, duplicate, lookupErr := lookup(); duplicate || lookupErr != nil {
		return job, duplicate, lookupErr
	}
	h, err := m.startNormalized(ctx, r, requestID, fingerprint)
	if h != nil {
		job, _ := h.Result()
		return job, false, nil
	}
	// Another caller could have accepted between lookup and acquisition
	// of the writer slot. Prefer that receipt over a busy refusal.
	if errors.Is(err, ErrWorkspaceBusy) || errors.Is(err, history.ErrJobReceiptExists) {
		if job, duplicate, lookupErr := lookup(); duplicate || lookupErr != nil {
			return job, duplicate, lookupErr
		}
	}
	return Job{}, false, err
}

func (m *Manager) startNormalized(ctx context.Context, r Request, requestID, fingerprint string) (*Handle, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	m.wg.Add(1) // held by Start until supervise takes over
	m.mu.Unlock()
	h, err := m.start(ctx, r, requestID, fingerprint)
	if err != nil {
		m.wg.Done()
	}
	return h, err
}

func (r *Request) normalize() error {
	size := 0
	for _, arg := range r.Command {
		size += len(arg) + 1
		if strings.IndexByte(arg, 0) >= 0 {
			return fmt.Errorf("%w: an argument contains a NUL byte", ErrInvalid)
		}
	}
	switch {
	case len(r.Command) == 0 || r.Command[0] == "":
		return fmt.Errorf("%w: no command", ErrInvalid)
	case size > MaxCommandBytes:
		return fmt.Errorf("%w: the command is longer than %d bytes", ErrInvalid, MaxCommandBytes)
	case r.Timeout < 0 || r.Timeout > MaxTimeout || r.Grace < 0:
		return fmt.Errorf("%w: the timeout must be positive and at most %s", ErrInvalid, MaxTimeout)
	}
	if r.Timeout == 0 {
		r.Timeout = DefaultTimeout
	}
	if r.Grace == 0 {
		r.Grace = DefaultGrace
	}
	var err error
	r.Workspace, err = canonical(r.Workspace)
	return err
}

// canonical is the absolute workspace path free of symlinks: the key jobs
// are kept under, the same one conversations use. Clients pass the
// directory as they know it.
func canonical(workspace string) (string, error) {
	// A relative path would depend on the process's current directory.
	if !filepath.IsAbs(workspace) {
		return "", fmt.Errorf("%w: the workspace must be an absolute directory", ErrInvalid)
	}
	dir, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", ErrWorkspace
	}
	return dir, nil
}

func (m *Manager) start(ctx context.Context, r Request, requestID, fingerprint string) (*Handle, error) {
	// The writer slot first: a busy workspace is refused with no record.
	ws, err := localtools.OpenNative(r.Workspace)
	switch {
	case errors.Is(err, localtools.ErrBusy):
		return nil, m.busy(ctx, r.Workspace)
	case err != nil:
		return nil, ErrWorkspace
	}
	raw, err := json.Marshal(r.Command)
	if err != nil {
		_ = ws.Close() // nothing ran
		return nil, fmt.Errorf("%w: the command cannot be recorded", ErrInvalid)
	}
	sum := sha256.Sum256(raw)
	owner, err := m.store.AcceptJob(ctx, history.JobRequest{
		Workspace: r.Workspace, CommandSHA256: hex.EncodeToString(sum[:]), Timeout: r.Timeout,
		RequestID: requestID, Fingerprint: fingerprint,
	})
	if err != nil {
		_ = ws.Close() // nothing ran
		return nil, err
	}
	h := &Handle{
		ID: owner.ID, stop: make(chan struct{}), done: make(chan struct{}), obs: r.Observe,
		job: Job{ID: owner.ID, Workspace: r.Workspace, State: StateStarting, Command: r.Command, Timeout: r.Timeout, AcceptedAt: time.Now()},
	}
	run := &running{m: m, h: h, owner: owner, ws: ws, grace: r.Grace, log: &outputLog{root: m.files, id: owner.ID}}

	err = m.files.Mkdir(owner.ID, 0o700)
	if err == nil {
		err = m.files.WriteFile(path.Join(owner.ID, commandFile), raw, 0o600)
	}
	if err == nil {
		run.proc, err = launch(r.Workspace, r.Command, jobEnv())
	}
	if err != nil {
		// Accepted, but no command started: say so durably.
		run.settle(history.JobSettlement{State: history.JobLaunchFailed})
		run.release()
		_, settleErr := h.Result()
		return h, fmt.Errorf("job %s was accepted but its command could not be started: %w", owner.ID, errors.Join(err, settleErr))
	}
	pid := run.proc.pid()
	// Once accepted, finishing startup is the owner's responsibility, not
	// the initiating client's. Keep the write bounded even after disconnect.
	started, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWait)
	defer cancel()
	if err := owner.Started(started, pid); err != nil {
		// The command runs but that cannot be recorded: stop it at once.
		run.proc.kill()
		code := run.proc.wait()
		run.proc.release()
		run.settle(history.JobSettlement{State: history.JobStopped, ExitCode: &code})
		run.release()
		_, settleErr := h.Result()
		return h, fmt.Errorf("job %s was stopped because its start could not be recorded: %w", owner.ID, errors.Join(err, settleErr))
	}
	m.mu.Lock()
	m.owned[h.ID] = h
	closed := m.closed
	m.mu.Unlock()
	if closed {
		h.requestStop() // Close ran while the command was being launched
	}
	h.emit(EventStarted, func(j *Job) { j.State, j.PID, j.StartedAt = StateRunning, pid, time.Now() })
	go run.supervise(r.Timeout)
	return h, nil
}

// busy is the refusal of a workspace whose writer slot is taken: it names
// the living job that holds it, if one does.
func (m *Manager) busy(ctx context.Context, workspace string) error {
	recs, err := m.store.Jobs(ctx, workspace)
	if err != nil {
		return ErrWorkspaceBusy // the refusal stands; only its detail is lost
	}
	for _, rec := range recs {
		if !rec.Settled() && rec.Live {
			return &BusyError{JobID: rec.ID}
		}
	}
	return ErrWorkspaceBusy
}

// jobEnv is this process's environment without the model credential.
func jobEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "SOMA_TOKEN=") {
			env = append(env, kv)
		}
	}
	return env
}

// running is the ownership of one launched job.
type running struct {
	m     *Manager
	h     *Handle
	owner *history.JobOwner
	ws    *localtools.Workspace
	proc  *process
	log   *outputLog
	grace time.Duration
}

// supervise waits for the command, stops it when asked or when its time is
// up, reaps the process group and settles the job.
func (r *running) supervise(timeout time.Duration) {
	defer r.m.wg.Done()
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		// A read error only means the pipe was closed after the drain.
		_, _ = io.Copy(writerFunc(func(p []byte) {
			_, _ = r.log.Write(p) // never fails; see outputLog.Write
			r.h.emit(EventOutput, func(j *Job) { j.OutputBytes = r.log.received })
		}), r.proc.out)
	}()
	exited := make(chan int, 1)
	go func() { exited <- r.proc.wait() }()

	state, code := r.await(exited, timeout)
	// No process of the group outlives the settlement.
	r.proc.release()
	drained := true
	select {
	case <-copied:
	case <-time.After(pipeDelay):
		drained = false
	}
	_ = r.proc.out.Close() // ends the copy if a stray descendant holds the pipe
	<-copied
	incomplete := !drained || r.log.close() != nil || r.log.err != nil
	r.settle(history.JobSettlement{State: state, ExitCode: &code, OutputBytes: r.log.received, OutputIncomplete: incomplete})
	r.release()
}

// await returns how the command ended: by itself, or after a stop or the
// timeout sent SIGTERM and, a grace period later, SIGKILL.
func (r *running) await(exited <-chan int, timeout time.Duration) (string, int) {
	state := history.JobExited
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	poll := time.NewTicker(stopPoll)
	defer poll.Stop()
	var kill <-chan time.Time
	stop, stopping := r.h.stop, false
	terminate := func(s string) {
		if stopping {
			return
		}
		state, stopping, stop = s, true, nil
		r.h.emit(EventStopping, func(j *Job) { j.State, j.StopRequested = StateStopping, true })
		r.proc.terminate()
		kill = time.After(r.grace)
	}
	for {
		select {
		case code := <-exited:
			return state, code
		case <-stop:
			terminate(history.JobStopped)
		case <-deadline.C:
			terminate(history.JobTimedOut)
		case <-poll.C:
			// A failed read is retried at the next tick.
			if asked, err := r.owner.StopRequested(context.Background()); err == nil && asked {
				terminate(history.JobStopped)
			}
		case <-kill:
			r.proc.kill()
		}
	}
}

// settle records the ending and updates the handle's job to match the
// record: an ending that could not be recorded is not reported as one.
func (r *running) settle(st history.JobSettlement) {
	ctx, cancel := context.WithTimeout(context.Background(), settleWait)
	defer cancel()
	err := r.owner.Settle(ctx, st)
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	j := &r.h.job
	j.OutputBytes, j.OutputIncomplete = st.OutputBytes, st.OutputIncomplete
	if err != nil {
		observed := st.State
		if st.ExitCode != nil {
			observed += fmt.Sprintf(" with exit code %d", *st.ExitCode)
		}
		r.h.err = fmt.Errorf("the command ended (%s) but that could not be recorded: %w", observed, err)
		j.State, j.ExitCode, j.EndedAt = StateUnknown, nil, time.Time{}
		return
	}
	r.h.err = nil
	j.State, j.ExitCode, j.EndedAt = State(st.State), st.ExitCode, time.Now()
}

// release gives up the writer slot and the ownership, in that order after
// the settlement, then reports the ending.
func (r *running) release() {
	// Nothing is running in the workspace; a failed close loses nothing.
	_ = r.ws.Close()
	_ = r.owner.Close()
	r.m.mu.Lock()
	delete(r.m.owned, r.h.ID)
	r.m.mu.Unlock()
	r.h.emit(EventSettled, func(*Job) {})
	close(r.h.done)
}

type writerFunc func([]byte)

func (f writerFunc) Write(p []byte) (int, error) {
	f(p)
	return len(p), nil
}

// List returns the jobs of workspace, most recently accepted first.
func (m *Manager) List(ctx context.Context, workspace string) ([]Job, error) {
	workspace, err := canonical(workspace)
	if err != nil {
		return nil, err
	}
	recs, err := m.store.Jobs(ctx, workspace)
	if err != nil {
		return nil, err
	}
	out := make([]Job, len(recs))
	for i, rec := range recs {
		out[i] = m.job(rec)
	}
	return out, nil
}

// Recent lists bounded checkout job metadata, newest accepted first. It
// reports whether there are older rows and does not read command arguments.
func (m *Manager) Recent(ctx context.Context, workspace string, limit int) ([]Job, bool, error) {
	if limit < 1 || limit > MaxRecentJobs {
		return nil, false, fmt.Errorf("%w: list limit must be between 1 and %d", ErrInvalid, MaxRecentJobs)
	}
	workspace, err := canonical(workspace)
	if err != nil {
		return nil, false, err
	}
	recs, truncated, err := m.store.RecentJobs(ctx, workspace, limit)
	if err != nil {
		return nil, false, err
	}
	out := make([]Job, len(recs))
	for i, rec := range recs {
		out[i] = m.jobStatus(rec)
	}
	return out, truncated, nil
}

// Status returns the job of workspace named by id or a unique prefix of at
// least four characters.
func (m *Manager) Status(ctx context.Context, workspace, id string) (Job, error) {
	workspace, err := canonical(workspace)
	if err != nil {
		return Job{}, err
	}
	rec, err := m.store.Job(ctx, workspace, id)
	if err != nil {
		return Job{}, err
	}
	return m.job(rec), nil
}

// Owned returns the unsettled jobs this Manager owns, in every workspace,
// most recently accepted first.
func (m *Manager) Owned() []Job {
	m.mu.Lock()
	handles := slices.Collect(maps.Values(m.owned))
	m.mu.Unlock()
	out := make([]Job, 0, len(handles))
	for _, h := range handles {
		j, _ := h.Result()
		out = append(out, j)
	}
	slices.SortFunc(out, func(a, b Job) int {
		if c := b.AcceptedAt.Compare(a.AcceptedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Locate returns the job a client in workspace names by id or a unique
// prefix of at least four characters: a job of that workspace or, if there
// is none, an unsettled job this Manager owns in another one, so that a
// client that moved on to another workspace still reaches the job it
// started. Job.Workspace says where it is; pass that to Output, Stop and
// RemoveOutput.
func (m *Manager) Locate(ctx context.Context, workspace, id string) (Job, error) {
	j, err := m.Status(ctx, workspace, id)
	if !errors.Is(err, ErrNotFound) || len(id) < minPrefix {
		return j, err
	}
	var found []Job
	for _, own := range m.Owned() {
		if strings.HasPrefix(own.ID, strings.ToLower(id)) {
			found = append(found, own)
		}
	}
	switch len(found) {
	case 0:
		return Job{}, err
	case 1:
		// The record, not the owner's copy: one view for every client.
		return m.Status(ctx, found[0].Workspace, found[0].ID)
	}
	return Job{}, fmt.Errorf("jobs: %w", ErrAmbiguous)
}

// OutputInfo describes what Output wrote. Offsets count the bytes the
// command has written since it started.
type OutputInfo struct {
	Job Job
	// From is the requested offset and Next the offset to continue from.
	From, Next int64
	// Omitted counts bytes from From on that are no longer stored.
	Omitted int64
}

// Output writes the stored output of a job, from offset from, to w. Where
// stored segments do not join it writes a line that names the number of
// bytes dropped.
func (m *Manager) Output(ctx context.Context, workspace, id string, from int64, w io.Writer) (OutputInfo, error) {
	if from < 0 {
		return OutputInfo{}, fmt.Errorf("%w: the offset must not be negative", ErrInvalid)
	}
	j, err := m.Status(ctx, workspace, id)
	if err != nil {
		return OutputInfo{}, err
	}
	next, omitted, err := copyOutput(m.files, j.ID, from, w)
	return OutputInfo{Job: j, From: from, Next: next, Omitted: omitted}, err
}

// RequestStop records a stop request for a job and returns the job as it
// then is, without waiting: the owner sends SIGTERM to the process group
// and SIGKILL after the job's grace period, and reports the ending to its
// observer (EventSettled). A settled job is returned as it is. A job
// without an owner is returned with ErrOwnerLost and left alone: no request
// is recorded and nothing is signalled.
func (m *Manager) RequestStop(ctx context.Context, workspace, id string) (Job, error) {
	j, err := m.Status(ctx, workspace, id)
	if err != nil || j.State.Settled() {
		return j, err
	}
	if j.State == StateUnknown {
		return j, ErrOwnerLost
	}
	// Recorded even for a job of this Manager: cancellation is accepted
	// durably before it is acted on.
	if _, err = m.store.RequestJobStop(ctx, j.Workspace, j.ID); err != nil {
		return j, err
	}
	if h := m.handle(j.ID); h != nil {
		h.requestStop()
	}
	j, err = m.Status(ctx, j.Workspace, j.ID)
	if err == nil && j.State == StateUnknown {
		return j, ErrOwnerLost
	}
	return j, err
}

func (m *Manager) handle(id string) *Handle {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.owned[id]
}

// Stop is RequestStop followed by a wait until the owner has settled the
// job or ctx ends.
func (m *Manager) Stop(ctx context.Context, workspace, id string) (Job, error) {
	j, err := m.RequestStop(ctx, workspace, id)
	if err != nil || j.State.Settled() {
		return j, err
	}
	workspace = j.Workspace
	if h := m.handle(j.ID); h != nil {
		// This Manager is the owner: its settlement needs no polling.
		select {
		case <-h.Done():
		case <-ctx.Done():
			return j, ctx.Err()
		}
	}
	for {
		j, err = m.Status(ctx, workspace, j.ID)
		switch {
		case err != nil || j.State.Settled():
			return j, err
		case j.State == StateUnknown:
			return j, ErrOwnerLost
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-time.After(stopPoll):
		}
	}
}

// RemoveOutput deletes the managed files of a job that is settled or has no
// owner: its command line and stored output. The history record stays. It
// stops nothing.
func (m *Manager) RemoveOutput(ctx context.Context, workspace, id string) (Job, error) {
	j, err := m.Status(ctx, workspace, id)
	if err != nil {
		return j, err
	}
	if !j.State.Settled() && j.State != StateUnknown {
		return j, ErrActive
	}
	if err := m.files.RemoveAll(j.ID); err != nil {
		return j, errors.New("jobs: cannot remove the stored output")
	}
	j.Command, j.Removed = nil, true
	return j, nil
}

// jobStatus projects lifecycle and output size without reading the command.
func (m *Manager) jobStatus(rec history.JobRecord) Job {
	j := Job{
		ID: rec.ID, Workspace: rec.Workspace, Timeout: rec.Timeout, AcceptedAt: rec.AcceptedAt, StartedAt: rec.StartedAt,
		EndedAt: rec.EndedAt, PID: rec.PID, ExitCode: rec.ExitCode, OutputBytes: rec.OutputBytes,
		OutputIncomplete: rec.OutputIncomplete, StopRequested: !rec.StopRequestedAt.IsZero(),
	}
	switch {
	case rec.Settled():
		j.State = State(rec.State)
	case !rec.Live:
		j.State = StateUnknown
	case j.StopRequested:
		j.State = StateStopping
	case rec.State == history.JobAccepted:
		j.State = StateStarting
	default:
		j.State = StateRunning
	}
	if !rec.Settled() {
		j.OutputBytes = outputBytes(m.files, rec.ID)
	}
	return j
}

// job also reads the argument vector for manager clients that need it.
func (m *Manager) job(rec history.JobRecord) Job {
	j := m.jobStatus(rec)
	raw, err := m.files.ReadFile(path.Join(rec.ID, commandFile))
	if err != nil || json.Unmarshal(raw, &j.Command) != nil {
		j.Command = nil
		_, statErr := m.files.Stat(rec.ID)
		j.Removed = errors.Is(statErr, fs.ErrNotExist)
	}
	return j
}
