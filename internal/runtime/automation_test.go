package runtime_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/automation"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// These tests drive scheduled commands (spec 0015) through the Runtime API
// only. Time is a virtual clock that a wait advances; dispatch is gated at
// the runtime's named barriers; owners that die are re-executions of this
// test binary killed with SIGKILL. The command is /bin/sh counting its
// launches in the workspace. Every runtime points its model settings at a
// gateway that counts requests, which must stay at zero.

var commandAt = time.Date(2027, 1, 15, 2, 0, 0, 0, time.UTC)

// countLaunch appends one line per launch to the file count in its
// working directory and prints "counted PID". Its first argument is
// written verbatim to argv, so shell metacharacters stay literal.
const countLaunch = `printf '%s\n' "$1" >> argv; echo x >> count; pwd -P > cwd; ` +
	`env > env; if read -r line; then exit 9; fi; echo "counted $$"`

const countScript = countLaunch + `; exit "${2:-0}"`
const holdScript = countLaunch + `; exec /bin/sleep 60`

// literalArg must reach the command unexpanded.
const literalArg = `$(echo expanded) * "q" ; | $HOME`

// vclock is a wall clock that only moves when the runtime sleeps or a test
// sets it. Before each sleep it calls onSleep, if set.
type vclock struct {
	mu      sync.Mutex
	now     time.Time
	onSleep func(now time.Time, d time.Duration)
}

func (c *vclock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *vclock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

func (c *vclock) Sleep(ctx context.Context, d time.Duration) {
	if c.onSleep != nil {
		c.onSleep(c.Now(), d)
	}
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// noModel returns an environment whose model settings name a gateway
// that counts requests, and the counter.
func noModel(t *testing.T) (func(string) string, *atomic.Int64) {
	t.Helper()
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	env := map[string]string{"SOMA_URL": srv.URL, "SOMA_TOKEN": "fixture-token", "SOMA_MODEL": "fixture-model"}
	return func(k string) string { return env[k] }, &n
}

type commandHost struct {
	rt        *runtime.Runtime
	clock     *vclock
	workspace string
	dataDir   string
	requests  *atomic.Int64
}

// commandHarness returns a runtime with a virtual clock one hour before
// commandAt. barrier, if not nil, sees every named barrier.
func commandHarness(t *testing.T, barrier func(string)) *commandHost {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &commandHost{clock: &vclock{now: commandAt.Add(-time.Hour)}, workspace: workspace, dataDir: filepath.Join(t.TempDir(), "data")}
	env, n := noModel(t)
	h.requests = n
	h.rt = runtime.New(runtime.Options{
		DataDir: h.dataDir, Workspace: workspace, Environment: env,
		Seams: runtime.Seams{Barrier: barrier, Now: h.clock.Now, Sleep: h.clock.Sleep},
	})
	t.Cleanup(func() {
		if got := h.requests.Load(); got != 0 {
			t.Errorf("model requests = %d, want 0", got)
		}
	})
	return h
}

func (h *commandHost) request(id string, exit int) runtime.CommandRequest {
	return runtime.CommandRequest{
		RequestID: id, At: commandAt, StartWithin: 30 * time.Second, Timeout: 10 * time.Second, Cwd: h.workspace,
		Argv: []string{"/bin/sh", "-c", countScript, "fixture", literalArg, strconv.Itoa(exit)},
	}
}

// launches counts the command's launches in the workspace.
func (h *commandHost) launches(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.workspace, "count"))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func (h *commandHost) read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.workspace, name)) //nolint:gosec // G304: a fixture file in the test's workspace
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type commandEvents struct {
	mu  sync.Mutex
	all []runtime.CommandEvent
}

func (e *commandEvents) observe(ev runtime.CommandEvent) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, ev)
}

func (e *commandEvents) kinds() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var k []string
	for _, ev := range e.all {
		k = append(k, string(ev.Kind))
	}
	return strings.Join(k, ",")
}

// The command launches exactly once, at its trigger and not before, with
// the literal arguments, the bound directory, closed stdin and an empty
// environment, without any grant. Its record holds the outcome and a
// fingerprint, never the command or its output, and survives a reopen.
func TestScheduledCommandRunsOnceAtTheTriggerWithoutAModel(t *testing.T) {
	t.Setenv("CALLOSUM_CANARY", "must-not-inherit")
	var h *commandHost
	var early []int
	h = commandHarness(t, nil)
	h.clock.onSleep = func(now time.Time, _ time.Duration) {
		if now.Before(commandAt) {
			early = append(early, h.launches(t))
		}
	}
	var seen commandEvents
	var stdout strings.Builder
	req := h.request("nightly-001", 0)
	req.Stdout = &stdout
	res, err := h.rt.RunCommand(deadline(t), req, seen.observe)
	if err != nil || res.Resent || !res.Success() || res.Outcome.Disposition != automation.Exited || !res.Outcome.Launched {
		t.Fatalf("RunCommand = %+v, %v", res, err)
	}
	if len(early) == 0 || slices.Max(early) != 0 {
		t.Fatalf("launches observed before the trigger = %v, want only zeros", early)
	}
	if got := h.launches(t); got != 1 {
		t.Fatalf("launches = %d, want 1", got)
	}
	if got := seen.kinds(); got != "accepted,waiting,launched" {
		t.Fatalf("events = %s", got)
	}
	if got := h.read(t, "argv"); got != literalArg+"\n" {
		t.Fatalf("argv = %q, want the literal argument", got)
	}
	if got := strings.TrimSpace(h.read(t, "cwd")); got != h.workspace {
		t.Fatalf("cwd = %q, want %q", got, h.workspace)
	}
	if env := h.read(t, "env"); strings.Contains(env, "CALLOSUM_CANARY") || strings.Contains(env, "SOMA_") {
		t.Fatalf("the command inherited the caller's environment: %q", env)
	}
	if !strings.HasPrefix(stdout.String(), "counted ") {
		t.Fatalf("forwarded stdout = %q", stdout.String())
	}

	// A second client, with a fresh runtime, reads it offline.
	other := runtime.New(runtime.Options{DataDir: h.dataDir})
	rec, err := other.CommandRun(t.Context(), res.RunID[:8])
	if err != nil {
		t.Fatal(err)
	}
	if rec.Outcome != "completed" || rec.Disposition != "exited" || rec.ExitCode == nil || *rec.ExitCode != 0 ||
		!rec.Launched || rec.IntentAt.IsZero() || rec.Live || rec.Recovery != nil || !rec.At.Equal(commandAt) {
		t.Fatalf("record = %+v", rec)
	}
	dump := fmt.Sprintf("%+v", rec)
	for _, secret := range []string{literalArg, "counted", "/bin/sh"} {
		if strings.Contains(dump, secret) {
			t.Fatalf("record holds %q: %s", secret, dump)
		}
	}
}

// A resend of an accepted request reports the original run without
// waiting, launching or taking ownership: while the owner waits, after it
// settled, and after its window passed. Changed input under the same ID is
// refused.
func TestResentCommandReportsTheOriginalRunWithoutLaunching(t *testing.T) {
	waiting := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h := commandHarness(t, nil)
	h.clock.onSleep = func(time.Time, time.Duration) {
		once.Do(func() { close(waiting); <-release })
	}
	type result struct {
		res runtime.CommandResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := h.rt.RunCommand(deadline(t), h.request("nightly-001", 0), nil)
		done <- result{res, err}
	}()
	<-waiting

	var seen commandEvents
	live, err := h.rt.RunCommand(deadline(t), h.request("nightly-001", 0), seen.observe)
	if err != nil || !live.Resent || !live.Record.Live || live.Record.State != "waiting" || live.Record.Outcome != "" {
		t.Fatalf("resend while waiting = %+v, %v", live, err)
	}
	if len(seen.all) != 0 || h.launches(t) != 0 {
		t.Fatalf("a resend emitted %s or launched %d", seen.kinds(), h.launches(t))
	}
	changed := h.request("nightly-001", 0)
	changed.Argv = append(changed.Argv[:len(changed.Argv)-1], "different")
	if _, refused := h.rt.RunCommand(deadline(t), changed, nil); !errors.Is(refused, runtime.ErrRequestReused) {
		t.Fatalf("changed command under the same ID: %v, want ErrRequestReused", refused)
	}
	later := h.request("nightly-001", 0)
	later.At = commandAt.Add(time.Minute)
	if _, refused := h.rt.RunCommand(deadline(t), later, nil); !errors.Is(refused, runtime.ErrRequestReused) {
		t.Fatalf("changed trigger under the same ID: %v, want ErrRequestReused", refused)
	}

	close(release)
	owned := <-done
	if owned.err != nil || !owned.res.Success() || owned.res.RunID != live.RunID {
		t.Fatalf("owner = %+v, %v", owned.res, owned.err)
	}
	// After settlement and long after the window, from another client.
	h.clock.set(commandAt.Add(24 * time.Hour))
	settled, err := h.rt.RunCommand(deadline(t), h.request("nightly-001", 0), nil)
	if err != nil || !settled.Resent || settled.RunID != live.RunID || !settled.Success() || settled.Record.Live {
		t.Fatalf("resend after settlement = %+v, %v", settled, err)
	}
	if got := h.launches(t); got != 1 {
		t.Fatalf("launches = %d, want 1", got)
	}
}

// The owner checks the window at dispatch and after the intent commits: a
// wake at the deadline, or a forward clock step past it after the intent,
// settles as missed with nothing launched, and is never retried. A new
// request with a past trigger is refused before anything is accepted.
func TestMissedWindowLaunchesNothing(t *testing.T) {
	t.Run("wake at the deadline", func(t *testing.T) {
		h := commandHarness(t, nil)
		// The machine sleeps through the window: the wait wakes exactly at
		// the deadline.
		h.clock.onSleep = func(_ time.Time, d time.Duration) {
			h.clock.set(commandAt.Add(30*time.Second - d)) // the sleep adds d
		}
		res, err := h.rt.RunCommand(deadline(t), h.request("late-001", 0), nil)
		if err != nil || res.Outcome.Disposition != automation.Missed || res.Outcome.Launched || res.Success() {
			t.Fatalf("RunCommand = %+v, %v", res, err)
		}
		rec, err := h.rt.CommandRun(t.Context(), res.RunID)
		if err != nil || rec.Outcome != "failed" || rec.Disposition != "missed" || !rec.IntentAt.IsZero() || h.launches(t) != 0 {
			t.Fatalf("record = %+v, %v; launches %d", rec, err, h.launches(t))
		}
	})
	t.Run("clock step after intent", func(t *testing.T) {
		var h *commandHost
		h = commandHarness(t, func(name string) {
			if name == "automation-intent" {
				h.clock.set(commandAt.Add(time.Hour))
			}
		})
		res, err := h.rt.RunCommand(deadline(t), h.request("late-002", 0), nil)
		if err != nil || res.Outcome.Disposition != automation.Missed || res.Outcome.Launched {
			t.Fatalf("RunCommand = %+v, %v", res, err)
		}
		rec, err := h.rt.CommandRun(t.Context(), res.RunID)
		if err != nil || rec.Disposition != "missed" || rec.IntentAt.IsZero() || rec.Launched || h.launches(t) != 0 {
			t.Fatalf("record = %+v, %v; launches %d", rec, err, h.launches(t))
		}
		// A resend reports the miss; nothing re-arms.
		again, err := h.rt.RunCommand(deadline(t), h.request("late-002", 0), nil)
		if err != nil || !again.Resent || again.Record.Disposition != "missed" || h.launches(t) != 0 {
			t.Fatalf("resend = %+v, %v", again, err)
		}
	})
	t.Run("past trigger", func(t *testing.T) {
		h := commandHarness(t, nil)
		h.clock.set(commandAt)
		_, err := h.rt.RunCommand(deadline(t), h.request("past-001", 0), nil)
		if !errors.Is(err, runtime.ErrCommandInvalid) {
			t.Fatalf("past trigger: %v, want ErrCommandInvalid", err)
		}
		// Nothing was accepted: the ID is still free.
		h.clock.set(commandAt.Add(-time.Minute))
		res, err := h.rt.RunCommand(deadline(t), h.request("past-001", 0), nil)
		if err != nil || res.Resent || !res.Success() {
			t.Fatalf("fresh request after the refusal = %+v, %v", res, err)
		}
	})
}

// A nonzero exit is an outcome, not a reason to retry.
func TestFailedCommandIsNotRetried(t *testing.T) {
	h := commandHarness(t, nil)
	res, err := h.rt.RunCommand(deadline(t), h.request("fail-001", 3), nil)
	if err != nil || res.Success() || res.Outcome.Disposition != automation.Exited || *res.Outcome.ExitCode != 3 {
		t.Fatalf("RunCommand = %+v, %v", res, err)
	}
	again, err := h.rt.RunCommand(deadline(t), h.request("fail-001", 3), nil)
	if err != nil || !again.Resent || again.Success() || again.Record.Outcome != "failed" || h.launches(t) != 1 {
		t.Fatalf("resend = %+v, %v; launches %d", again, err, h.launches(t))
	}
}

// The owner process environment variable carries a commandOwnerInput.
const commandOwnerEnv = "CALLOSUM_TEST_COMMAND_OWNER"

type commandOwnerInput struct {
	DataDir, Workspace, RequestID string
	// StopAt is the barrier, or "sleep", where the owner blocks forever.
	StopAt string
}

// TestCommandOwnerProcess is the owner a death test kills: it runs a
// scheduled command on a virtual clock, prints each barrier it passes and
// the command's output to stdout, and blocks forever at StopAt. Run alone,
// it does nothing.
func TestCommandOwnerProcess(t *testing.T) {
	payload := os.Getenv(commandOwnerEnv)
	if payload == "" {
		t.Skip("only runs as the owner process of a death test")
	}
	var in commandOwnerInput
	if err := json.Unmarshal([]byte(payload), &in); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	say := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Println(s)
	}
	block := func(name string) {
		say("barrier " + name)
		if name == in.StopAt {
			select {}
		}
	}
	clock := &vclock{now: commandAt.Add(-time.Hour)}
	clock.onSleep = func(time.Time, time.Duration) { block("sleep") }
	rt := runtime.New(runtime.Options{DataDir: in.DataDir, Workspace: in.Workspace, Seams: runtime.Seams{Barrier: block, Now: clock.Now, Sleep: clock.Sleep}})
	req := runtime.CommandRequest{
		RequestID: in.RequestID, At: commandAt, StartWithin: 30 * time.Second, Timeout: time.Minute, Cwd: in.Workspace,
		// After counting, the command waits for its owner's death.
		Argv:   []string{"/bin/sh", "-c", holdScript, "fixture", literalArg},
		Stdout: writerFunc(say),
	}
	res, err := rt.RunCommand(context.Background(), req, nil)
	say(fmt.Sprintf("finished %+v %v", res.Outcome, err))
}

type writerFunc func(string)

func (w writerFunc) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		w(line)
	}
	return len(p), nil
}

// killOwner starts an owner process for h, waits for a stdout line with
// the given prefix, kills the owner with SIGKILL and returns that line.
func killOwner(t *testing.T, h *commandHost, requestID, stopAt, await string) string {
	t.Helper()
	payload, err := json.Marshal(commandOwnerInput{DataDir: h.dataDir, Workspace: h.workspace, RequestID: requestID, StopAt: stopAt})
	if err != nil {
		t.Fatal(err)
	}
	owner := exec.CommandContext(deadline(t), os.Args[0], "-test.run=^TestCommandOwnerProcess$") //nolint:gosec // Re-executes only this test binary.
	owner.Env = append(os.Environ(), commandOwnerEnv+"="+string(payload))
	out, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if owner.ProcessState == nil {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	})
	found := make(chan string, 1)
	var seen strings.Builder
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			seen.WriteString(sc.Text() + "\n")
			if strings.HasPrefix(sc.Text(), await) {
				found <- sc.Text()
				break
			}
		}
		for sc.Scan() { // drain until the owner dies
		}
		close(found)
	}()
	line, ok := <-found
	if !ok {
		_ = owner.Wait()
		t.Fatalf("owner ended before %q: %s", await, seen.String())
	}
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait()
	if status, ok := owner.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGKILL {
		t.Fatalf("owner was not killed: %v", owner.ProcessState)
	}
	return line
}

// An owner that dies leaves nothing to fire the run. Inspection shows it
// ownerless and changes nothing; recovery records it once, as not started
// without a launch intent and as unknown with one, whether or not the
// command ran; a resend reports it. Nothing ever relaunches it.
func TestOwnerDeathIsRecoveredWithoutReplay(t *testing.T) {
	cases := []struct {
		name, stopAt, await, launch string
		launches                    int
	}{
		{"while waiting", "sleep", "barrier sleep", "not_started", 0},
		{"after intent before spawn", "automation-intent", "barrier automation-intent", "unknown", 0},
		{"after launch before settlement", "", "counted ", "unknown", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := commandHarness(t, nil)
			req := "owner-" + strings.ReplaceAll(c.name, " ", "-")
			line := killOwner(t, h, req, c.stopAt, c.await)
			if pid, ok := strings.CutPrefix(line, "counted "); ok {
				// The command outlived its owner in its own process group.
				if n, err := strconv.Atoi(pid); err == nil {
					_ = syscall.Kill(-n, syscall.SIGKILL)
				}
			}

			rec, found := findCommand(t, h, req)
			if !found || rec.Live || rec.Outcome != "" || rec.Recovery != nil {
				t.Fatalf("after owner death = %+v", rec)
			}
			// Inspection is repeatable and records nothing.
			again, err := h.rt.CommandRun(t.Context(), rec.RunID)
			if err != nil || again.Recovery != nil || again.Live {
				t.Fatalf("inspect = %+v, %v", again, err)
			}

			for i := range 2 {
				var seen events
				if recErr := h.rt.Recover(t.Context(), seen.observe); recErr != nil {
					t.Fatal(recErr)
				}
				got := seen.of(runtime.EventCommandRecovered)
				switch {
				case i == 0 && (len(got) != 1 || got[0].RunID != rec.RunID || got[0].CommandRecovery.Disposition != "interrupted" ||
					got[0].CommandRecovery.Launch != c.launch):
					t.Fatalf("first recovery = %+v", got)
				case i == 1 && len(got) != 0:
					t.Fatalf("second recovery = %+v", got)
				}
			}
			res, err := h.rt.RunCommand(deadline(t), ownerRequest(h, req), nil)
			if err != nil || !res.Resent || res.Record.Recovery == nil || res.Record.Recovery.Launch != c.launch || res.Record.Outcome != "" {
				t.Fatalf("resend after recovery = %+v, %v", res, err)
			}
			if got := h.launches(t); got != c.launches {
				t.Fatalf("launches = %d, want %d", got, c.launches)
			}
		})
	}
}

// ownerRequest repeats the request TestCommandOwnerProcess submits.
func ownerRequest(h *commandHost, requestID string) runtime.CommandRequest {
	return runtime.CommandRequest{
		RequestID: requestID, At: commandAt, StartWithin: 30 * time.Second, Timeout: time.Minute, Cwd: h.workspace,
		Argv: []string{"/bin/sh", "-c", holdScript, "fixture", literalArg},
	}
}

// findCommand reads the run of an owner that died by resending its exact
// request, which reports the original run without writing.
func findCommand(t *testing.T, h *commandHost, requestID string) (runtime.CommandRecord, bool) {
	t.Helper()
	res, err := h.rt.RunCommand(deadline(t), ownerRequest(h, requestID), nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Record, res.Resent
}

// A turn whose request ID a scheduled command already uses is refused as
// reused before anything is accepted or sent, and the runtime keeps
// recording afterwards.
func TestTurnReusingACommandRequestIDIsRefused(t *testing.T) {
	h := commandHarness(t, nil)
	if res, err := h.rt.RunCommand(deadline(t), h.request("shared-001", 0), nil); err != nil || !res.Success() {
		t.Fatalf("RunCommand = %+v, %v", res, err)
	}
	gateway := newScripted(t, func(int, wire.Request) string { return answer("hi") })
	var seen events
	_, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "say hi", Model: gateway.model(), RequestID: "shared-001"}, seen.observe)
	if !errors.Is(err, runtime.ErrRequestReused) {
		t.Fatalf("turn reusing a command request ID = %v, want %v", err, runtime.ErrRequestReused)
	}
	if got := len(gateway.requests()); got != 0 {
		t.Errorf("model requests = %d, want 0", got)
	}
	if got := seen.of(runtime.EventAccepted); len(got) != 0 {
		t.Errorf("a reused request ID was accepted: %+v", got)
	}
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "say hi", Model: gateway.model(), RequestID: "fresh-001"}, nil); err != nil {
		t.Fatalf("a fresh request after the refusal: %v", err)
	}
}
