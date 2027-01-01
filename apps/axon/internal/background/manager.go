// Package background runs the commands of the bash tool, each in its own
// process group, and keeps the ones that move to the background running
// across turns.
package background

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools/bash"
)

// Options configures the command environment and job notifications.
type Options struct {
	Cwd      string
	Bash     core.BashSettings
	Blobs    core.BlobStore
	OnExit   func(text string) // the notice of a detached job that exited or timed out
	OnChange func()            // a job was detached or a detached job ended
}

// exitGrace is how long output may stay quiet after the shell exits before
// the command counts as finished, so a child holding the pipe cannot hide
// the exit.
const exitGrace = 100 * time.Millisecond

const exitTailLines = 40

// Why a job was stopped before it ended on its own.
const (
	stopTimeout = "timeout"
	stopAborted = "aborted" // the context of the foreground caller ended
	stopKilled  = "killed"  // Kill or Close
)

var errClosed = errors.New("the session has ended")

// Manager runs shell jobs and tracks them after they detach.
type Manager struct {
	o Options

	mu     sync.Mutex
	jobs   []*job // detached jobs, and foreground ones whose group is held
	next   int
	closed bool

	wg        sync.WaitGroup
	closeOnce sync.Once
}

type job struct {
	settle  func(core.Outcome)
	info    core.JobInfo
	timeout time.Duration

	detached bool
	settled  bool   // the supervisor stopped waiting; the end is fixed
	reason   string // why it was stopped; "" when it ended on its own
	ended    bool
	end      core.JobEnd
	abort    chan struct{} // closed when reason is set
	done     chan struct{} // closed once the end is recorded and the log closed

	// The group leader is a holder process that is never reaped while this
	// manager may still signal the group, so the group id cannot be reused.
	pgid     int
	holder   *exec.Cmd // nil once released
	holderIn *os.File
	shell    *exec.Cmd
	pipe     *os.File
	log      io.WriteCloser
	activity chan struct{}
	read     chan struct{} // closed when output ended and the log is closed
	exit     chan *os.ProcessState
}

func newJob(spec core.JobSpec) *job {
	return &job{
		info: core.JobInfo{
			Command:     spec.Command,
			Description: spec.Description,
			Cwd:         spec.Dir,
			LogPath:     spec.LogPath,
			Started:     time.Now(),
		},
		timeout:  spec.Timeout,
		log:      spec.Log,
		abort:    make(chan struct{}),
		done:     make(chan struct{}),
		activity: make(chan struct{}, 1),
		read:     make(chan struct{}),
		exit:     make(chan *os.ProcessState, 1),
	}
}

// The methods below are the job's state; callers hold Manager.mu.

func (j *job) snapshot() core.JobInfo {
	info := j.info
	switch {
	case !j.ended:
		info.State = "running"
	case j.reason == "":
		info.State = "exited"
	case j.reason == stopTimeout:
		info.State = "timed_out"
	default:
		info.State = "killed"
	}
	return info
}

func (j *job) detach(id string) bool {
	if j.detached || j.settled || j.ended || j.reason != "" {
		return false
	}
	j.detached, j.info.ID = true, id
	return true
}

// stop asks the supervisor to kill the job; false when its end is already
// fixed or it was stopped before.
func (j *job) stop(reason string) bool {
	if j.settled || j.ended || j.reason != "" {
		return false
	}
	j.reason = reason
	close(j.abort)
	return true
}

// finish records the end once and reports whether to send a notice: only
// for a detached job that exited or hit its timeout.
func (j *job) finish(end core.JobEnd, now time.Time) (recorded, notify bool) {
	if j.ended {
		return false, false
	}
	j.ended, j.settled, j.end = true, true, end
	j.info.Ended, j.info.ExitCode = now, end.ExitCode
	return true, j.detached && (j.reason == "" || j.reason == stopTimeout)
}

// New constructs a job manager with the given options.
func New(o Options) *Manager { return &Manager{o: o} }

var _ core.Jobs = (*Manager)(nil)

// Start launches a command as a detached job.
func (m *Manager) Start(spec core.JobSpec) (core.JobInfo, error) {
	m.mu.Lock()
	j, err := m.launch(spec)
	if err != nil {
		m.mu.Unlock()
		return core.JobInfo{}, err
	}
	m.detach(j)
	info := j.snapshot()
	m.mu.Unlock()
	m.changed()
	return info, nil
}

// Run starts a foreground command and detaches it if it is still running
// after the given duration. A zero duration leaves the command in the foreground.
func (m *Manager) Run(ctx context.Context, spec core.JobSpec, after time.Duration) (core.JobInfo, core.JobEnd, bool, error) {
	m.mu.Lock()
	j, err := m.launch(spec)
	m.mu.Unlock()
	if err != nil {
		return core.JobInfo{}, core.JobEnd{}, false, err
	}
	var detachC <-chan time.Time
	if after > 0 {
		t := time.NewTimer(after)
		defer t.Stop()
		detachC = t.C
	}
	select {
	case <-j.done:
	case <-ctx.Done():
		m.mu.Lock()
		j.stop(stopAborted)
		m.mu.Unlock()
		<-j.done
	case <-detachC:
		m.mu.Lock()
		ok := m.detach(j)
		info := j.snapshot()
		m.mu.Unlock()
		if ok {
			m.changed()
			return info, core.JobEnd{}, true, nil
		}
		<-j.done
	}
	m.mu.Lock()
	info, end := j.snapshot(), j.end
	m.mu.Unlock()
	return info, end, false, nil
}

// detach gives j the next id. It runs with m.mu held.
func (m *Manager) detach(j *job) bool {
	if !j.detach(fmt.Sprintf("bg-%d", m.next+1)) {
		return false
	}
	m.next++
	return true
}

// launch starts the holder and the shell. It runs with m.mu held, and closes
// spec.Log when it fails.
func (m *Manager) launch(spec core.JobSpec) (*job, error) {
	if m.closed {
		if spec.Log != nil {
			_ = spec.Log.Close()
		}
		return nil, errClosed
	}
	if spec.Log == nil {
		if m.o.Blobs == nil {
			return nil, errors.New("no blob store")
		}
		name, w, err := m.o.Blobs.Create(".log")
		if err != nil {
			return nil, err
		}
		spec.Log, spec.LogPath = w, m.o.Blobs.Path(name)
	}
	j := newJob(spec)
	fail := func(err error) (*job, error) {
		_ = spec.Log.Close()
		return nil, err
	}

	hr, hw, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	holder := exec.Command("bash", "-c", "read -r _")
	holder.Stdin = hr
	holder.Env = []string{}
	holder.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = holder.Start()
	_ = hr.Close()
	if err != nil {
		_ = hw.Close()
		return fail(err)
	}
	failHeld := func(err error) (*job, error) {
		_ = holder.Process.Kill()
		_ = holder.Wait()
		_ = hw.Close()
		return fail(err)
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		return failHeld(err)
	}
	shell := exec.Command("bash", "-c", bash.Command(spec.Command, m.o.Bash)) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	shell.Dir = spec.Dir
	shell.Env = bash.Environ(m.o.Bash.Env)
	shell.Stdout, shell.Stderr = pw, pw
	shell.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: holder.Process.Pid}
	err = shell.Start()
	_ = pw.Close()
	if err != nil {
		_ = pr.Close()
		return failHeld(err)
	}
	if spec.Started != nil {
		j.settle = spec.Started()
	}
	j.info.Started = time.Now()
	j.holder, j.holderIn, j.pgid = holder, hw, holder.Process.Pid
	j.shell, j.pipe = shell, pr
	m.jobs = append(m.jobs, j)
	m.wg.Add(3)
	go m.wait(j)
	go m.copy(j)
	go m.supervise(j)
	return j, nil
}

func (m *Manager) wait(j *job) {
	defer m.wg.Done()
	_ = j.shell.Wait()
	j.exit <- j.shell.ProcessState
}

func (m *Manager) copy(j *job) {
	defer m.wg.Done()
	buf := make([]byte, 32<<10)
	var logErr error
	for {
		n, err := j.pipe.Read(buf)
		if n > 0 {
			if logErr == nil {
				_, logErr = j.log.Write(buf[:n])
			}
			select {
			case j.activity <- struct{}{}:
			default:
			}
		}
		if err != nil {
			break
		}
	}
	_ = j.log.Close()
	// copy is the only user of j.log. Dropping it here lets a finished job
	// that stays listed for /tasks release the output tail the log holds.
	j.log = nil
	close(j.read)
}

// supervise waits for the job to end, the way the bash tool always has: once
// the shell exited, output may stay quiet for exitGrace before the job
// counts as finished; a timeout or a stop kills the group.
func (m *Manager) supervise(j *job) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	defer m.wg.Done()
	var deadline <-chan time.Time
	if j.timeout > 0 {
		t := time.NewTimer(j.timeout - time.Since(j.info.Started))
		defer t.Stop()
		deadline = t.C
	}
	grace := time.NewTimer(exitGrace)
	grace.Stop()
	defer grace.Stop()

	var (
		state      *os.ProcessState
		exitedAt   time.Duration
		graceC     <-chan time.Time
		exited     = (<-chan *os.ProcessState)(j.exit)
		eof        = (<-chan struct{})(j.read)
		readClosed bool
	)
loop:
	for {
		select {
		case <-j.abort:
			break loop
		case <-deadline:
			m.mu.Lock()
			j.stop(stopTimeout)
			m.mu.Unlock()
			break loop
		case state = <-exited:
			exited, exitedAt = nil, time.Since(j.info.Started)
			if readClosed {
				break loop
			}
			grace.Reset(exitGrace)
			graceC = grace.C
		case <-eof:
			eof, readClosed = nil, true
			if state != nil {
				break loop
			}
		case <-j.activity:
			if state != nil {
				grace.Reset(exitGrace)
			}
		case <-graceC:
			break loop
		}
	}
	m.mu.Lock()
	j.settled = true
	reason := j.reason
	m.mu.Unlock()

	shellExitedFirst := state != nil
	if reason != "" {
		// The group is held until release, which runs after done.
		bash.KillGroup(j.pgid)
		if state == nil {
			select {
			case state = <-j.exit:
			case <-time.After(2 * time.Second):
			}
		}
		if !readClosed {
			select {
			case <-j.read:
			case <-time.After(exitGrace):
			}
		}
	}
	_ = j.pipe.Close()
	<-j.read

	end := core.JobEnd{
		Outcome:   bash.Settle(state, reason == stopTimeout, reason == stopAborted || reason == stopKilled),
		ExitCode:  exitCode(state),
		TimedOut:  reason == stopTimeout,
		Cancelled: reason == stopAborted || reason == stopKilled,
		Elapsed:   time.Since(j.info.Started),
	}
	if end.TimedOut && shellExitedFirst {
		end.ShellExited = exitedAt
	}
	m.mu.Lock()
	recorded, notify := j.finish(end, time.Now())
	info, detached := j.snapshot(), j.detached
	m.mu.Unlock()
	if recorded && j.settle != nil {
		j.settle(end.Outcome)
	}
	close(j.done)
	m.release(j)
	if detached {
		m.changed()
	}
	if notify && m.o.OnExit != nil {
		m.o.OnExit(notice(info, j.timeout, LogTail(info.LogPath)))
	}
}

// release gives up the holder of a finished job when no other process is
// left in its group to be killed at Close, and forgets a foreground job then.
// The group is checked and the holder taken under m.mu, so no signal can
// reach the group after its id is given up.
func (m *Manager) release(j *job) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	var holder *exec.Cmd
	var holderIn *os.File
	if others, ok := othersInGroup(j.pgid, j.holder.Process.Pid); ok && !others {
		holder, holderIn = j.holder, j.holderIn
		j.holder, j.holderIn = nil, nil
		if !j.detached {
			m.jobs = slices.DeleteFunc(m.jobs, func(x *job) bool { return x == j })
		}
	}
	m.mu.Unlock()
	if holder != nil {
		_ = holderIn.Close()
		_ = holder.Wait()
	}
}

func (m *Manager) changed() {
	if m.o.OnChange != nil {
		m.o.OnChange()
	}
}

// Kill requests termination of the running detached job with the given ID.
func (m *Manager) Kill(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.detached && j.info.ID == id {
			return j.stop(stopKilled)
		}
	}
	return false
}

// List returns detached jobs in detach order.
func (m *Manager) List() []core.JobInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []core.JobInfo
	for _, j := range m.jobs {
		if j.detached {
			out = append(out, j.snapshot())
		}
	}
	return out
}

// Running returns the number of detached jobs that have not ended.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, j := range m.jobs {
		if j.detached && !j.ended {
			n++
		}
	}
	return n
}

// Close kills the process group of every job whose group is still held,
// whatever its state, and waits for them. A foreground Run returns
// cancelled. It is safe to call twice.
func (m *Manager) Close() {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		jobs := slices.Clone(m.jobs)
		for _, j := range jobs {
			j.stop(stopKilled)
			if j.holder != nil {
				bash.KillGroup(j.pgid)
			}
		}
		m.mu.Unlock()
		m.wg.Wait()
		// release takes no holder once closed is set, so these are not raced.
		for _, j := range jobs {
			if j.holder != nil {
				_ = j.holderIn.Close()
				_ = j.holder.Wait()
			}
		}
	})
}

func exitCode(state *os.ProcessState) int {
	if state == nil {
		return 1
	}
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return state.ExitCode()
}

// notice is the message of a detached job that exited or hit its timeout.
func notice(info core.JobInfo, timeout time.Duration, tail string) string {
	took := formatDuration(info.Ended.Sub(info.Started))
	head := fmt.Sprintf("Background command %s (`%s`) exited with code %d after %s.", info.ID, info.Command, info.ExitCode, took)
	if info.State == "timed_out" {
		head = fmt.Sprintf("Background command %s (`%s`) was stopped at its %s-second timeout after %s.", info.ID, info.Command, strconv.FormatFloat(timeout.Seconds(), 'f', -1, 64), took)
	}
	output := "It printed no output."
	if t := tailOf(tail, exitTailLines); t != "" {
		output = "Last output:\n```\n" + t + "\n```"
	}
	full := "Full output: " + info.LogPath + ". Read it with bash."
	if info.LogPath == "" {
		full = "Its full output could not be saved."
	}
	return strings.Join([]string{head, output, full}, "\n\n")
}
