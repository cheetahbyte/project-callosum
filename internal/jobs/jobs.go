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

type State string

const (
	StateStarting     State = "starting"
	StateRunning      State = "running"
	StateStopping     State = "stopping"
	StateExited       State = "exited"
	StateStopped      State = "stopped"
	StateTimedOut     State = "timed_out"
	StateLaunchFailed State = "launch_failed"
	StateUnknown      State = "unknown"
)

func (s State) Settled() bool {
	return s == StateExited || s == StateStopped || s == StateTimedOut || s == StateLaunchFailed
}

const (
	DefaultTimeout  = 30 * time.Minute
	MaxTimeout      = 24 * time.Hour
	DefaultGrace    = 3 * time.Second
	MaxCommandBytes = 64 << 10
	MaxRecentJobs   = 50
	SegmentBytes    = 256 << 10
	MaxOutputBytes  = 3 * SegmentBytes

	minPrefix = 4

	commandFile = "command.json"
	// stopPoll is how often an owner looks for a stop recorded by another
	// client, and how often Stop looks for the settlement.
	stopPoll = 100 * time.Millisecond
	// pipeDelay bounds the wait for output from descendants that left the
	// process group and still hold the pipe.
	pipeDelay  = 2 * time.Second
	settleWait = 10 * time.Second
)

var (
	ErrInvalid       = errors.New("invalid job request")
	ErrWorkspaceBusy = errors.New("the workspace is in use by an agent run or another job")
	ErrWorkspace     = errors.New("the workspace cannot be opened")
	ErrOwnerLost     = errors.New("the job has no owner")
	ErrActive        = errors.New("the job is still owned; stop it first")
	ErrNotFound      = history.ErrJobNotFound
	ErrAmbiguous     = history.ErrJobAmbiguous
	ErrClosed        = errors.New("the job manager is closed")
	ErrRequestReused = history.ErrJobRequestReused
)

type BusyError struct{ JobID string }

func (e *BusyError) Error() string {
	return fmt.Sprintf("job %s is running in the workspace", e.JobID)
}

func (e *BusyError) Unwrap() error { return ErrWorkspaceBusy }

type Job struct {
	ID               string
	RunID            string
	Workspace        string
	State            State
	Command          []string
	Removed          bool
	Timeout          time.Duration
	AcceptedAt       time.Time
	StartedAt        time.Time
	EndedAt          time.Time
	PID              int
	ExitCode         *int
	OutputBytes      int64
	OutputIncomplete bool
	StopRequested    bool
}

type EventKind int

const (
	EventStarted EventKind = iota + 1
	EventOutput
	EventStopping
	EventSettled
)

type Event struct {
	Kind EventKind
	Job  Job
	Err  error
}

type Request struct {
	Workspace string
	Command   []string
	Timeout   time.Duration
	Grace     time.Duration
	// Observe, if set, receives the job's events one at a time, from the
	// Manager's goroutines. It must return promptly.
	Observe func(Event)
	Agent   *AgentLaunch
}

type AgentLaunch struct {
	RunID, Dir string
	Argv, Env  []string
}

type Manager struct {
	store *history.Store
	files *os.Root

	mu     sync.Mutex
	owned  map[string]*Handle
	closed bool
	wg     sync.WaitGroup
}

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
		_ = store.Close()
		return nil, errors.New("jobs: cannot open the jobs directory")
	}
	return &Manager{store: store, files: files, owned: map[string]*Handle{}}, nil
}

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

type Handle struct {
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

func (h *Handle) Result() (Job, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.job, h.err
}

func (h *Handle) requestStop() { h.stopOnce.Do(func() { close(h.stop) }) }

func (h *Handle) emit(kind EventKind, change func(*Job)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(&h.job)
	if h.obs != nil {
		h.obs(Event{Kind: kind, Job: h.job, Err: h.err})
	}
}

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

func canonical(workspace string) (string, error) {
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
	closeSlot, runID := func() {}, ""
	argv, dir, env := r.Command, r.Workspace, jobEnv()
	if a := r.Agent; a != nil {
		runID, argv, dir, env = a.RunID, a.Argv, a.Dir, a.Env
	} else {
		ws, err := localtools.OpenNative(r.Workspace)
		switch {
		case errors.Is(err, localtools.ErrBusy):
			return nil, m.busy(ctx, r.Workspace)
		case err != nil:
			return nil, ErrWorkspace
		}
		closeSlot = func() { _ = ws.Close() }
	}
	raw, err := json.Marshal(r.Command)
	if err != nil {
		closeSlot()
		return nil, fmt.Errorf("%w: the command cannot be recorded", ErrInvalid)
	}
	sum := sha256.Sum256(raw)
	owner, err := m.store.AcceptJob(ctx, history.JobRequest{
		Workspace: r.Workspace, CommandSHA256: hex.EncodeToString(sum[:]), Timeout: r.Timeout,
		RequestID: requestID, Fingerprint: fingerprint, RunID: runID,
	})
	if err != nil {
		closeSlot()
		return nil, err
	}
	h := &Handle{
		ID: owner.ID, stop: make(chan struct{}), done: make(chan struct{}), obs: r.Observe,
		job: Job{ID: owner.ID, RunID: runID, Workspace: r.Workspace, State: StateStarting, Command: r.Command, Timeout: r.Timeout, AcceptedAt: time.Now()},
	}
	run := &running{m: m, h: h, owner: owner, closeSlot: closeSlot, grace: r.Grace, log: &outputLog{root: m.files, id: owner.ID}}

	err = m.files.Mkdir(owner.ID, 0o700)
	if err == nil {
		err = m.files.WriteFile(path.Join(owner.ID, commandFile), raw, 0o600)
	}
	if err == nil {
		run.proc, err = launch(dir, argv, env)
	}
	if err != nil {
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
		h.requestStop()
	}
	h.emit(EventStarted, func(j *Job) { j.State, j.PID, j.StartedAt = StateRunning, pid, time.Now() })
	go run.supervise(r.Timeout)
	return h, nil
}

func (m *Manager) busy(ctx context.Context, workspace string) error {
	recs, err := m.store.Jobs(ctx, workspace)
	if err != nil {
		return ErrWorkspaceBusy // the refusal stands; only its detail is lost
	}
	for _, rec := range recs {
		if !rec.Settled() && rec.Live && rec.RunID == "" {
			return &BusyError{JobID: rec.ID}
		}
	}
	return ErrWorkspaceBusy
}

func jobEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "SOMA_TOKEN=") && !strings.HasPrefix(kv, "CALLOSUM_") {
			env = append(env, kv)
		}
	}
	return env
}

type running struct {
	m         *Manager
	h         *Handle
	owner     *history.JobOwner
	closeSlot func()
	proc      *process
	log       *outputLog
	grace     time.Duration
}

func (r *running) supervise(timeout time.Duration) {
	defer r.m.wg.Done()
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		_, _ = io.Copy(writerFunc(func(p []byte) {
			_, _ = r.log.Write(p)
			r.h.emit(EventOutput, func(j *Job) { j.OutputBytes = r.log.received })
		}), r.proc.out)
	}()
	exited := make(chan int, 1)
	go func() { exited <- r.proc.wait() }()

	state, code := r.await(exited, timeout)
	r.proc.release()
	drained := true
	select {
	case <-copied:
	case <-time.After(pipeDelay):
		drained = false
	}
	_ = r.proc.out.Close()
	<-copied
	incomplete := !drained || r.log.close() != nil || r.log.err != nil
	r.settle(history.JobSettlement{State: state, ExitCode: &code, OutputBytes: r.log.received, OutputIncomplete: incomplete})
	r.release()
}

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
			if asked, err := r.owner.StopRequested(context.Background()); err == nil && asked {
				terminate(history.JobStopped)
			}
		case <-kill:
			r.proc.kill()
		}
	}
}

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

func (r *running) release() {
	r.closeSlot()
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
		return m.Status(ctx, found[0].Workspace, found[0].ID)
	}
	return Job{}, fmt.Errorf("jobs: %w", ErrAmbiguous)
}

type OutputInfo struct {
	Job        Job
	From, Next int64
	Omitted    int64
}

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

func (m *Manager) RequestStop(ctx context.Context, workspace, id string) (Job, error) {
	j, err := m.Status(ctx, workspace, id)
	if err != nil || j.State.Settled() {
		return j, err
	}
	if j.State == StateUnknown {
		return j, ErrOwnerLost
	}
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

func (m *Manager) jobStatus(rec history.JobRecord) Job {
	j := Job{
		ID: rec.ID, RunID: rec.RunID, Workspace: rec.Workspace, Timeout: rec.Timeout, AcceptedAt: rec.AcceptedAt, StartedAt: rec.StartedAt,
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
