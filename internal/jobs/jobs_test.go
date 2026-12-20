package jobs_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

// TestMain runs a fixture instead of the tests when the binary is started as
// "jobs-helper MODE ARG...". Jobs in these tests run only this binary: no
// shell and no host tools.
//
//   - print OUT ERR CODE: write OUT to stdout and ERR to stderr, exit CODE.
//   - wait GATE: print "ready", wait until the file GATE exists, print
//     "released" and exit 0.
//   - spam N: write N numbered lines of 16 bytes and exit 0.
//   - stubborn MARK: ignore SIGTERM, append this process's ID to the file
//     MARK and block.
//   - parent MARK: start "stubborn MARK" as a child, wait for its mark and
//     exit 0, leaving the child behind.
//   - env NAME: print whether the variable NAME is set.
//   - owner HOME WORKSPACE MARK: act as another runtime process: start the
//     job "stubborn MARK", print its ID and block until killed.
//   - flood HOME: print "first", wait until it is stored under HOME/jobs,
//     make the job's directory read-only, then write more than a segment
//     and "tail".
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "jobs-helper" {
		os.Exit(helper(os.Args[2], os.Args[3:]))
	}
	os.Exit(m.Run())
}

func helperCommand(mode string, args ...string) []string {
	return append([]string{os.Args[0], "jobs-helper", mode}, args...)
}

func helper(mode string, args []string) int {
	switch mode {
	case "print":
		fmt.Print(args[0])
		_, _ = os.Stderr.WriteString(args[1]) // the test reads what arrived
		code, _ := strconv.Atoi(args[2])
		return code
	case "wait":
		fmt.Println("ready")
		awaitFile(args[0])
		fmt.Println("released")
	case "spam":
		n, _ := strconv.Atoi(args[0])
		w := bufio.NewWriter(os.Stdout)
		for i := range n {
			_, _ = fmt.Fprintf(w, "line %010d\n", i) // Flush reports the first error
		}
		if err := w.Flush(); err != nil {
			return 1
		}
	case "stubborn":
		signal.Ignore(syscall.SIGTERM)
		f, err := os.OpenFile(args[0], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G703: a fixture path in the test's temporary directory
		if err != nil {
			return 1
		}
		_, err = fmt.Fprintln(f, os.Getpid())
		if err = errors.Join(err, f.Close()); err != nil {
			return 1
		}
		fmt.Println("stubborn")
		block()
	case "parent":
		child := exec.Command(os.Args[0], "jobs-helper", "stubborn", args[0]) //nolint:gosec,noctx // Re-executes this test binary with fixture arguments only; the test checks that the job's owner ends it.
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			return 1
		}
		awaitFile(args[0])
	case "flood":
		return flood(args[0])
	case "env":
		if _, ok := os.LookupEnv(args[0]); ok {
			fmt.Println("set")
		} else {
			fmt.Println("unset")
		}
	case "owner":
		m, err := jobs.Open(context.Background(), args[0])
		if err != nil {
			return 1
		}
		h, err := m.Start(context.Background(), jobs.Request{Workspace: args[1], Command: helperCommand("stubborn", args[2])})
		if err != nil {
			return 1
		}
		fmt.Println(h.ID)
		block()
	default:
		return 2
	}
	return 0
}

// floodBytes is what the flood fixture writes after "first\n".
const floodBytes = jobs.SegmentBytes + 4096

func flood(home string) int {
	fmt.Println("first")
	dir := ""
	for dir == "" {
		segments, _ := filepath.Glob(filepath.Join(home, "jobs", "*", "out-*")) // retried until found
		if len(segments) == 1 {
			if info, err := os.Stat(segments[0]); err == nil && info.Size() > 0 { //nolint:gosec // G703: a segment in the test's temporary data directory
				dir = filepath.Dir(segments[0])
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Read and search stay, so that the stored output can be read back.
	if os.Chmod(dir, 0o500) != nil { //nolint:gosec // G302: only removes write access from a test directory
		return 1
	}
	if _, err := os.Stdout.Write(bytes.Repeat([]byte("x"), floodBytes-len("tail\n"))); err != nil {
		return 1
	}
	fmt.Print("tail\n")
	return 0
}

// block never returns. (An empty select would end a process without other
// goroutines as deadlocked.)
func block() {
	for {
		time.Sleep(time.Hour)
	}
}

// awaitFile blocks until path exists and is not empty.
func awaitFile(path string) {
	for {
		if info, err := os.Stat(path); err == nil && info.Size() > 0 { //nolint:gosec // G703: a fixture path in the test's temporary directory
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// fixture is a disposable data directory and workspace.
type fixture struct {
	t         *testing.T
	home, dir string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return fixture{t: t, home: t.TempDir(), dir: dir}
}

// client opens a job manager on the fixture's data directory, as one more
// runtime client would.
func (f fixture) client() *jobs.Manager {
	f.t.Helper()
	m, err := jobs.Open(f.t.Context(), f.home)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		if err := m.Close(); err != nil {
			f.t.Errorf("Close: %v", err)
		}
	})
	return m
}

func (f fixture) path(name string) string { return filepath.Join(f.t.TempDir(), name) }

func (f fixture) release(gate string) {
	f.t.Helper()
	if err := os.WriteFile(gate, []byte("go"), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// events collects a job's events.
type events struct {
	mu   sync.Mutex
	seen []jobs.Event
}

func (e *events) observe(ev jobs.Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = append(e.seen, ev)
}

func (e *events) kinds() []jobs.EventKind {
	e.mu.Lock()
	defer e.mu.Unlock()
	var kinds []jobs.EventKind
	for _, ev := range e.seen {
		if ev.Kind != jobs.EventOutput || !slices.Contains(kinds, jobs.EventOutput) {
			kinds = append(kinds, ev.Kind)
		}
	}
	return kinds
}

func (e *events) last() jobs.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seen[len(e.seen)-1]
}

func start(t *testing.T, m *jobs.Manager, r jobs.Request) *jobs.Handle {
	t.Helper()
	h, err := m.Start(t.Context(), r)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return h
}

func settled(t *testing.T, h *jobs.Handle) jobs.Job {
	t.Helper()
	select {
	case <-h.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("job did not settle")
	}
	j, err := h.Result()
	if err != nil {
		t.Fatalf("settlement: %v", err)
	}
	return j
}

func status(t *testing.T, m *jobs.Manager, dir, id string) jobs.Job {
	t.Helper()
	j, err := m.Status(t.Context(), dir, id)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	return j
}

func output(t *testing.T, m *jobs.Manager, dir, id string, from int64) (string, jobs.OutputInfo) {
	t.Helper()
	var b bytes.Buffer
	info, err := m.Output(t.Context(), dir, id, from, &b)
	if err != nil {
		t.Fatalf("Output: %v", err)
	}
	return b.String(), info
}

// eventually polls until ok, for conditions another process brings about.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func exitCode(j jobs.Job) int {
	if j.ExitCode == nil {
		return -1
	}
	return *j.ExitCode
}

func writerFree(dir string) bool {
	ws, err := localtools.OpenWritable(dir)
	if err != nil {
		return false
	}
	return ws.Close() == nil
}

func TestStartReturnsWhileTheCommandRuns(t *testing.T) {
	f := newFixture(t)
	owner, other := f.client(), f.client()
	gate := f.path("gate")
	var ev events
	h := start(t, owner, jobs.Request{Workspace: f.dir, Command: helperCommand("wait", gate), Observe: ev.observe})

	// Start is back and the command is still blocked on its gate.
	eventually(t, "the first output", func() bool { out, _ := output(t, other, f.dir, h.ID, 0); return out == "ready\n" })
	j := status(t, other, f.dir, h.ID)
	if j.State != jobs.StateRunning || j.PID == 0 || j.ExitCode != nil || j.StartedAt.IsZero() || !j.EndedAt.IsZero() {
		t.Fatalf("running job seen by a second client = %+v", j)
	}
	if !slices.Equal(j.Command, helperCommand("wait", gate)) {
		t.Fatalf("command = %q", j.Command)
	}
	if writerFree(f.dir) {
		t.Fatal("the job does not hold the workspace writer slot")
	}
	if _, err := owner.RemoveOutput(t.Context(), f.dir, h.ID); !errors.Is(err, jobs.ErrActive) {
		t.Fatalf("RemoveOutput of a running job: %v", err)
	}

	f.release(gate)
	done := settled(t, h)
	if done.State != jobs.StateExited || exitCode(done) != 0 || done.OutputBytes != int64(len("ready\nreleased\n")) {
		t.Fatalf("settled job = %+v", done)
	}
	if got := ev.kinds(); !slices.Equal(got, []jobs.EventKind{jobs.EventStarted, jobs.EventOutput, jobs.EventSettled}) {
		t.Fatalf("events = %v", got)
	}
	if last := ev.last(); last.Job.State != jobs.StateExited || exitCode(last.Job) != 0 || last.Err != nil {
		t.Fatalf("terminal event = %+v", last)
	}
	// The durable record another client reads agrees with the event.
	j = status(t, other, f.dir, h.ID)
	if j.State != jobs.StateExited || exitCode(j) != 0 || j.EndedAt.IsZero() || j.OutputBytes != done.OutputBytes {
		t.Fatalf("recorded job = %+v", j)
	}
	if out, info := output(t, other, f.dir, h.ID, 0); out != "ready\nreleased\n" || info.Next != done.OutputBytes || info.Omitted != 0 {
		t.Fatalf("output = %q, %+v", out, info)
	}
	if out, info := output(t, other, f.dir, h.ID, 6); out != "released\n" || info.From != 6 {
		t.Fatalf("output from 6 = %q, %+v", out, info)
	}
	if !writerFree(f.dir) {
		t.Fatal("the writer slot was not released at settlement")
	}
}

func TestExitStatusAndBothStreamsAreRecorded(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("print", "to stdout\n", "to stderr\n", "3")})
	j := settled(t, h)
	if j.State != jobs.StateExited || exitCode(j) != 3 {
		t.Fatalf("job = %+v", j)
	}
	out, _ := output(t, m, f.dir, h.ID, 0)
	if !strings.Contains(out, "to stdout\n") || !strings.Contains(out, "to stderr\n") {
		t.Fatalf("output = %q", out)
	}
	list, err := m.List(t.Context(), f.dir)
	if err != nil || len(list) != 1 || list[0].ID != h.ID || list[0].State != jobs.StateExited {
		t.Fatalf("List = %+v, %v", list, err)
	}
	// A unique prefix names the job; another workspace does not see it.
	if j := status(t, m, f.dir, h.ID[:8]); j.ID != h.ID {
		t.Fatalf("prefix resolved to %q", j.ID)
	}
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Status(t.Context(), elsewhere, h.ID); !errors.Is(err, history.ErrJobNotFound) {
		t.Fatalf("Status from another workspace: %v", err)
	}
	if list, err := m.List(t.Context(), elsewhere); err != nil || len(list) != 0 {
		t.Fatalf("List in another workspace = %+v, %v", list, err)
	}
}

func TestSecondClientStopsTheJob(t *testing.T) {
	f := newFixture(t)
	owner, other := f.client(), f.client()
	var ev events
	h := start(t, owner, jobs.Request{Workspace: f.dir, Command: helperCommand("wait", f.path("never")), Observe: ev.observe})

	j, err := other.Stop(t.Context(), f.dir, h.ID)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	// SIGTERM ended the command: 128+15.
	if j.State != jobs.StateStopped || exitCode(j) != 128+int(syscall.SIGTERM) || !j.StopRequested {
		t.Fatalf("stopped job = %+v", j)
	}
	if got := settled(t, h); got.State != jobs.StateStopped {
		t.Fatalf("owner's job = %+v", got)
	}
	kinds := ev.kinds()
	if !slices.Contains(kinds, jobs.EventStopping) || kinds[0] != jobs.EventStarted || kinds[len(kinds)-1] != jobs.EventSettled {
		t.Fatalf("events = %v", kinds)
	}
	// Stopping again reports the recorded ending and changes nothing.
	again, err := other.Stop(t.Context(), f.dir, h.ID)
	if err != nil || again.State != jobs.StateStopped || !again.EndedAt.Equal(j.EndedAt) {
		t.Fatalf("second Stop = %+v, %v", again, err)
	}
	if !writerFree(f.dir) {
		t.Fatal("the writer slot was not released")
	}
}

func TestStopKillsACommandThatIgnoresTermination(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	mark := f.path("mark")
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("stubborn", mark), Grace: 50 * time.Millisecond})
	eventually(t, "the command to ignore SIGTERM", func() bool { out, _ := output(t, m, f.dir, h.ID, 0); return out != "" })
	j, err := m.Stop(t.Context(), f.dir, h.ID)
	if err != nil || j.State != jobs.StateStopped || exitCode(j) != 128+int(syscall.SIGKILL) {
		t.Fatalf("Stop = %+v, %v", j, err)
	}
}

func TestTimeoutStopsTheCommand(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("wait", f.path("never")), Timeout: 50 * time.Millisecond})
	if j := settled(t, h); j.State != jobs.StateTimedOut || exitCode(j) != 128+int(syscall.SIGTERM) {
		t.Fatalf("job = %+v", j)
	}
	if j := status(t, m, f.dir, h.ID); j.State != jobs.StateTimedOut {
		t.Fatalf("recorded job = %+v", j)
	}
}

func TestProcessGroupIsReapedWithTheCommand(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	mark := f.path("mark")
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("parent", mark)})
	if j := settled(t, h); j.State != jobs.StateExited || exitCode(j) != 0 || j.OutputIncomplete {
		t.Fatalf("job = %+v", j)
	}
	// The child ignored SIGTERM and outlived its parent, but not the job.
	eventually(t, "the left-behind child to be gone", func() bool { return !alive(markedPID(t, mark)) })
}

func markedPID(t *testing.T, mark string) int {
	t.Helper()
	raw, err := os.ReadFile(mark) //nolint:gosec // G304: a fixture file in the test's temporary directory
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(raw))
	if len(lines) != 1 {
		t.Fatalf("the command was started %d times", len(lines))
	}
	pid, err := strconv.Atoi(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestLongOutputKeepsItsStartAndEnd(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	const lines, lineBytes = 100_000, 16
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("spam", strconv.Itoa(lines))})
	j := settled(t, h)
	total := int64(lines * lineBytes)
	if j.State != jobs.StateExited || j.OutputBytes != total || j.OutputIncomplete {
		t.Fatalf("job = %+v", j)
	}
	out, info := output(t, m, f.dir, h.ID, 0)
	kept := total - info.Omitted
	if info.Omitted <= 0 || kept > jobs.MaxOutputBytes || kept < 2*jobs.SegmentBytes || info.Next != total {
		t.Fatalf("output info = %+v, kept %d", info, kept)
	}
	marker := fmt.Sprintf("\n[callosum: %d bytes of output omitted]\n", info.Omitted)
	head, tail, found := strings.Cut(out, marker)
	if !found || !strings.HasPrefix(head, "line 0000000000\n") || !strings.HasSuffix(tail, fmt.Sprintf("line %010d\n", lines-1)) {
		t.Fatalf("output does not keep its start, a marker and its end (%d bytes)", len(out))
	}
	if int64(len(head)+len(tail)) != kept {
		t.Fatalf("kept %d bytes, wrote %d", kept, len(head)+len(tail))
	}
	if stored := storedBytes(t, filepath.Join(f.home, "jobs", h.ID)); stored > jobs.MaxOutputBytes+4096 {
		t.Fatalf("%d bytes stored for one job", stored)
	}
	// A client that polls with the returned offset gets only what is new.
	if rest, at := output(t, m, f.dir, h.ID, info.Next); rest != "" || at.Next != total || at.Omitted != 0 {
		t.Fatalf("output from the end = %q, %+v", rest, at)
	}
	if out, _ := output(t, m, f.dir, h.ID, total-lineBytes); out != fmt.Sprintf("line %010d\n", lines-1) {
		t.Fatalf("last line = %q", out)
	}
}

func storedBytes(t *testing.T, dir string) int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		n += info.Size()
	}
	return n
}

func TestRefusalsStartAndRecordNothing(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	ctx := t.Context()
	mark := f.path("mark")
	cmd := helperCommand("stubborn", mark)

	for name, r := range map[string]jobs.Request{
		"no command":         {Workspace: f.dir},
		"relative workspace": {Workspace: ".", Command: cmd},
		"NUL":                {Workspace: f.dir, Command: []string{cmd[0], "a\x00b"}},
		"timeout":            {Workspace: f.dir, Command: cmd, Timeout: jobs.MaxTimeout + 1},
	} {
		if _, err := m.Start(ctx, r); !errors.Is(err, jobs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Another Callosum writer has the workspace.
	ws, err := localtools.OpenWritable(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Start(ctx, jobs.Request{Workspace: f.dir, Command: cmd})
	if busy, named := errors.AsType[*jobs.BusyError](err); !errors.Is(err, jobs.ErrWorkspaceBusy) || named {
		t.Fatalf("Start in a workspace an agent run holds: %v (job %+v)", err, busy)
	}
	if _, err = m.Start(ctx, jobs.Request{Workspace: filepath.Join(f.dir, "missing"), Command: cmd}); !errors.Is(err, jobs.ErrWorkspace) {
		t.Fatalf("Start in a busy workspace: %v", err)
	}
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	if list, err := m.List(ctx, f.dir); err != nil || len(list) != 0 {
		t.Fatalf("refusals left records: %+v, %v", list, err)
	}
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused command ran: %v", err)
	}
}

func TestLaunchFailureIsRecordedAndReleasesTheWorkspace(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	var ev events
	_, err := m.Start(t.Context(), jobs.Request{
		Workspace: f.dir, Command: []string{filepath.Join(f.dir, "no-such-program")}, Observe: ev.observe,
	})
	if err == nil {
		t.Fatal("Start of a missing program succeeded")
	}
	list, lerr := m.List(t.Context(), f.dir)
	if lerr != nil || len(list) != 1 || list[0].State != jobs.StateLaunchFailed || list[0].ExitCode != nil || list[0].PID != 0 {
		t.Fatalf("List = %+v, %v", list, lerr)
	}
	if !strings.Contains(err.Error(), list[0].ID) {
		t.Fatalf("the error does not name the job: %v", err)
	}
	if got := ev.kinds(); !slices.Equal(got, []jobs.EventKind{jobs.EventSettled}) {
		t.Fatalf("events = %v", got)
	}
	if !writerFree(f.dir) {
		t.Fatal("the writer slot was not released")
	}
}

func TestCloseStopsOwnedJobs(t *testing.T) {
	f := newFixture(t)
	m, err := jobs.Open(t.Context(), f.home)
	if err != nil {
		t.Fatal(err)
	}
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("wait", f.path("never"))})
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-h.Done():
	default:
		t.Fatal("Close returned before the job settled")
	}
	if j := status(t, f.client(), f.dir, h.ID); j.State != jobs.StateStopped {
		t.Fatalf("job after Close = %+v", j)
	}
	if _, err := m.Start(t.Context(), jobs.Request{Workspace: f.dir, Command: helperCommand("env", "HOME")}); !errors.Is(err, jobs.ErrClosed) {
		t.Fatalf("Start after Close: %v", err)
	}
}

func TestCommandDoesNotInheritTheModelCredential(t *testing.T) {
	t.Setenv("SOMA_TOKEN", "fixture-secret")
	t.Setenv("JOBS_FIXTURE_VARIABLE", "1")
	f := newFixture(t)
	m := f.client()
	for name, want := range map[string]string{"SOMA_TOKEN": "unset\n", "JOBS_FIXTURE_VARIABLE": "set\n"} {
		h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("env", name)})
		settled(t, h)
		if out, _ := output(t, m, f.dir, h.ID, 0); out != want {
			t.Errorf("%s: %q", name, out)
		}
	}
}

func TestHistoryHoldsNoCommandOrOutput(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	const canary = "CANARY-7f3a"
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("print", canary+"\n", "", "0")})
	settled(t, h)
	for _, name := range []string{"history.db", "history.db-wal"} {
		raw, err := os.ReadFile(filepath.Join(f.home, name)) //nolint:gosec // G304: the fixture's own data directory
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(canary)) {
			t.Errorf("%s holds the command or its output", name)
		}
	}
	// The managed files hold both until they are removed; the record stays.
	if out, _ := output(t, m, f.dir, h.ID, 0); out != canary+"\n" {
		t.Fatalf("output = %q", out)
	}
	if j, err := m.RemoveOutput(t.Context(), f.dir, h.ID); err != nil || !j.Removed {
		t.Fatalf("RemoveOutput = %+v, %v", j, err)
	}
	j := status(t, m, f.dir, h.ID)
	if !j.Removed || j.Command != nil || j.State != jobs.StateExited || exitCode(j) != 0 {
		t.Fatalf("job after removal = %+v", j)
	}
	if out, _ := output(t, m, f.dir, h.ID, 0); out != "" {
		t.Fatalf("output after removal = %q", out)
	}
	if _, err := os.Stat(filepath.Join(f.home, "jobs", h.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed files remain: %v", err)
	}
}

// TestOwnerDeath kills the runtime process that owns a job. The job's
// process group dies with it, the job is reported as unknown rather than
// with an invented ending, and nothing starts it again.
func TestOwnerDeath(t *testing.T) {
	f := newFixture(t)
	mark := f.path("mark")
	owner := exec.CommandContext(t.Context(), os.Args[0], "jobs-helper", "owner", f.home, f.dir, mark) //nolint:gosec // Re-executes this test binary with fixture arguments only.
	owner.Env = append(os.Environ(), "GORACE=atexit_sleep_ms=0")
	stdout, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(stdout).ReadString('\n')
	id := strings.TrimSpace(line)
	m := f.client()
	if j := status(t, m, f.dir, id); j.State != jobs.StateRunning {
		t.Fatalf("job of a living owner = %+v", j)
	}
	eventually(t, "the command to start", func() bool { out, _ := output(t, m, f.dir, id, 0); return out != "" })
	pid := markedPID(t, mark)

	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait() // killed above

	eventually(t, "the job to lose its owner", func() bool { return status(t, m, f.dir, id).State == jobs.StateUnknown })
	j := status(t, m, f.dir, id)
	if j.ExitCode != nil || !j.EndedAt.IsZero() || j.PID != pid {
		t.Fatalf("job without an owner = %+v", j)
	}
	eventually(t, "the guard to kill the command", func() bool { return !alive(pid) })
	if !writerFree(f.dir) {
		t.Fatal("the dead owner still holds the writer slot")
	}
	if j, err := m.Stop(t.Context(), f.dir, id); !errors.Is(err, jobs.ErrOwnerLost) || j.State != jobs.StateUnknown || j.StopRequested {
		t.Fatalf("Stop of a job without an owner = %+v, %v", j, err)
	}
	// Reopening the runtime inspects; it never starts the command again.
	again := f.client()
	if list, err := again.List(t.Context(), f.dir); err != nil || len(list) != 1 || list[0].State != jobs.StateUnknown {
		t.Fatalf("List after reopening = %+v, %v", list, err)
	}
	markedPID(t, mark) // fails if the command was started a second time
	if out, _ := output(t, again, f.dir, id, 0); out != "stubborn\n" {
		t.Fatalf("output kept from before the owner died = %q", out)
	}
	if _, err := again.RemoveOutput(t.Context(), f.dir, id); err != nil {
		t.Fatalf("RemoveOutput of a job without an owner: %v", err)
	}
}

// injectFault makes the history database refuse writes that match a
// trigger, as a full disk or a broken database would. The store fails
// closed after its first failed write.
func (f fixture) injectFault(trigger string) {
	f.t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.home, "history.db"))
	if err != nil {
		f.t.Fatal(err)
	}
	_, err = db.ExecContext(f.t.Context(), trigger)
	if err = errors.Join(err, db.Close()); err != nil {
		f.t.Fatal(err)
	}
}

const failSettlement = `CREATE TRIGGER fail_settlement BEFORE UPDATE OF state ON jobs
	WHEN NEW.state IN ('exited', 'stopped', 'timed_out', 'launch_failed')
	BEGIN SELECT RAISE(ABORT, 'injected fault'); END`

// jobCanary is an argument no diagnostic may repeat.
const jobCanary = "CANARY-ARG-91c2"

func TestAcceptanceThatCannotBeRecordedRunsNothing(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	f.injectFault(`CREATE TRIGGER fail_accept BEFORE INSERT ON jobs BEGIN SELECT RAISE(ABORT, 'injected fault'); END`)
	mark := f.path("mark")
	var ev events
	_, err := m.Start(t.Context(), jobs.Request{
		Workspace: f.dir, Command: append(helperCommand("stubborn", mark), jobCanary), Observe: ev.observe,
	})
	if !errors.Is(err, history.ErrStorage) {
		t.Fatalf("Start with a failing history: %v", err)
	}
	if strings.Contains(err.Error(), jobCanary) {
		t.Fatalf("the error repeats the command: %v", err)
	}
	if got := ev.kinds(); len(got) != 0 {
		t.Fatalf("events = %v", got)
	}
	if !writerFree(f.dir) {
		t.Fatal("the writer slot was not released")
	}
	list, err := f.client().List(t.Context(), f.dir)
	if err != nil || len(list) != 0 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if dirs, _ := filepath.Glob(filepath.Join(f.home, "jobs", "*", commandFileName)); len(dirs) != 0 {
		t.Fatalf("managed files were written: %q", dirs)
	}
	// Had the command been dispatched, it would have marked its start by now.
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the command ran: %v", err)
	}
}

// commandFileName is the managed file that holds a job's command line.
const commandFileName = "command.json"

func TestEndingThatCannotBeRecordedIsNotReportedAsSuccess(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	f.injectFault(failSettlement)
	var ev events
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("print", "done\n", "", "0"), Observe: ev.observe})
	select {
	case <-h.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("job did not settle")
	}
	j, err := h.Result()
	if !errors.Is(err, history.ErrStorage) {
		t.Fatalf("Result error = %v", err)
	}
	if j.State != jobs.StateUnknown || j.ExitCode != nil || !j.EndedAt.IsZero() {
		t.Fatalf("owner's result after a failed settlement = %+v", j)
	}
	last := ev.last()
	if last.Kind != jobs.EventSettled || !errors.Is(last.Err, history.ErrStorage) || last.Job.State != jobs.StateUnknown || last.Job.ExitCode != nil {
		t.Fatalf("terminal event = %+v", last)
	}
	// Every client agrees: no ending is recorded and none is invented.
	rec := status(t, f.client(), f.dir, h.ID)
	if rec.State != jobs.StateUnknown || rec.ExitCode != nil || !rec.EndedAt.IsZero() {
		t.Fatalf("recorded job = %+v", rec)
	}
	if !writerFree(f.dir) {
		t.Fatal("the writer slot was not released")
	}
}

func TestLaunchFailureThatCannotBeRecordedSaysSo(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	f.injectFault(failSettlement)
	_, err := m.Start(t.Context(), jobs.Request{
		Workspace: f.dir, Command: []string{filepath.Join(f.dir, "no-such-program"), jobCanary},
	})
	if !errors.Is(err, history.ErrStorage) || strings.Contains(err.Error(), jobCanary) {
		t.Fatalf("Start of a missing program with a failing history: %v", err)
	}
	list, lerr := f.client().List(t.Context(), f.dir)
	if lerr != nil || len(list) != 1 || list[0].State != jobs.StateUnknown || list[0].PID != 0 {
		t.Fatalf("List = %+v, %v", list, lerr)
	}
	if !writerFree(f.dir) {
		t.Fatal("the writer slot was not released")
	}
}

func TestOutputThatCannotBeStoredNeitherBlocksNorFailsTheCommand(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the read-only directory this test relies on")
	}
	f := newFixture(t)
	t.Cleanup(func() {
		// Let the fixture's data directory be removed again.
		dirs, _ := filepath.Glob(filepath.Join(f.home, "jobs", "*"))
		for _, dir := range dirs {
			_ = os.Chmod(dir, 0o700) //nolint:gosec // G302: restores the owner's access to a test directory so that it can be deleted
		}
	})
	m := f.client()
	h := start(t, m, jobs.Request{Workspace: f.dir, Command: helperCommand("flood", f.home)})
	j := settled(t, h)
	written := int64(len("first\n") + floodBytes)
	if j.State != jobs.StateExited || exitCode(j) != 0 || !j.OutputIncomplete || j.OutputBytes != written {
		t.Fatalf("job = %+v, want exited 0 with %d bytes written and incomplete output", j, written)
	}
	rec := status(t, f.client(), f.dir, h.ID)
	if rec.State != jobs.StateExited || !rec.OutputIncomplete || rec.OutputBytes != written {
		t.Fatalf("recorded job = %+v", rec)
	}
	// What was stored before the failure stays readable.
	out, info := output(t, m, f.dir, h.ID, 0)
	if !strings.HasPrefix(out, "first\n") || strings.Contains(out, "tail") || int64(len(out)) != jobs.SegmentBytes || info.Next != jobs.SegmentBytes {
		t.Fatalf("stored output: %d bytes, next %d", len(out), info.Next)
	}
}
