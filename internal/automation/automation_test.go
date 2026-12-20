package automation_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/automation"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

var at = time.Date(2027, 1, 15, 2, 0, 0, 0, time.UTC)

const window = 30 * time.Second

// clock is a controlled wall clock. Sleep runs onSleep, then advances by the
// requested duration unless onSleep moved the clock itself.
type clock struct {
	mu      sync.Mutex
	now     time.Time
	onSleep func(c *clock)
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

func (c *clock) Sleep(_ context.Context, d time.Duration) {
	before := c.Now()
	if c.onSleep != nil {
		c.onSleep(c)
	}
	if c.Now().Equal(before) {
		c.set(before.Add(d))
	}
}

// journal records the calls Run makes and can fail or interfere at each.
type journal struct {
	calls     []string
	onIntent  func()
	intentErr error
	settleErr error
	settled   []automation.Outcome
}

func (j *journal) Intent(context.Context) error {
	j.calls = append(j.calls, "intent")
	if j.onIntent != nil {
		j.onIntent()
	}
	return j.intentErr
}

func (j *journal) Stopping(context.Context) error {
	j.calls = append(j.calls, "stopping")
	return nil
}

func (j *journal) Settle(_ context.Context, o automation.Outcome) error {
	j.calls = append(j.calls, "settle")
	j.settled = append(j.settled, o)
	return j.settleErr
}

// fixture is a temporary workspace with a counting executable.
type fixture struct {
	t       *testing.T
	cwd     string
	exe     string
	counter string
	clock   *clock
	journal *journal
	stdout  bytes.Buffer
	stderr  bytes.Buffer
	observe func(automation.Event)
}

// newFixture writes an executable that records one launch, then runs body.
func newFixture(t *testing.T, body string) *fixture {
	t.Helper()
	bin := t.TempDir()
	f := &fixture{
		t:       t,
		cwd:     t.TempDir(),
		exe:     filepath.Join(bin, "check"),
		counter: filepath.Join(bin, "launches"),
		clock:   &clock{now: at.Add(-2 * time.Hour)},
		journal: &journal{},
	}
	script := fmt.Sprintf("#!/bin/sh\necho launch >> '%s'\n%s\n", f.counter, body)
	if err := os.WriteFile(f.exe, []byte(script), 0o700); err != nil { //nolint:gosec // G306: the test executable must be executable
		t.Fatal(err)
	}
	return f
}

func (f *fixture) request(args ...string) automation.Request {
	return automation.Request{
		RequestID: "nightly-check-001", At: at, StartWithin: window, Timeout: time.Minute,
		Cwd: f.cwd, Argv: append([]string{f.exe}, args...), AllowNative: true,
	}
}

func (f *fixture) bind(req automation.Request) automation.Bound {
	f.t.Helper()
	spec, err := automation.Normalize(req)
	if err != nil {
		f.t.Fatal(err)
	}
	b, err := automation.Bind(spec, f.clock.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func (f *fixture) run(ctx context.Context, b automation.Bound) (automation.Outcome, error) {
	return automation.Run(ctx, b, f.journal, automation.Options{
		Stdout: &f.stdout, Stderr: &f.stderr, Observe: f.observe,
		Now: f.clock.Now, Sleep: f.clock.Sleep,
	})
}

func (f *fixture) launches() int {
	f.t.Helper()
	b, err := os.ReadFile(f.counter)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

// expect checks the outcome, the journal calls in order, the launch count,
// and that the journal settled exactly the outcome Run observed.
func (f *fixture) expect(got automation.Outcome, d automation.Disposition, reason string, launches int, calls ...string) {
	f.t.Helper()
	if got.Disposition != d || got.Reason != reason {
		f.t.Errorf("outcome = %s %q, want %s %q", got.Disposition, got.Reason, d, reason)
	}
	if n := f.launches(); n != launches {
		f.t.Errorf("launches = %d, want %d", n, launches)
	}
	if got.Launched != (launches > 0) && d != automation.Stopped {
		f.t.Errorf("Launched = %v with %d launches", got.Launched, launches)
	}
	if !slices.Equal(f.journal.calls, calls) {
		f.t.Errorf("journal calls = %v, want %v", f.journal.calls, calls)
	}
	if len(f.journal.settled) != 1 {
		f.t.Fatalf("settled %d times, want once", len(f.journal.settled))
	}
}

func TestParseAtRequiresAnExplicitOffsetAndNormalizesToUTC(t *testing.T) {
	got, err := automation.ParseAt("2027-01-15T03:00:00+01:00")
	if err != nil || !got.Equal(at) || got.Location() != time.UTC {
		t.Errorf("ParseAt = %v, %v; want %v in UTC", got, err, at)
	}
	for _, bad := range []string{"", "2027-01-15T02:00:00", "2027-01-15 02:00:00Z", "tomorrow", "2027-01-15"} {
		if _, err := automation.ParseAt(bad); err == nil {
			t.Errorf("ParseAt(%q) succeeded", bad)
		}
	}
}

func TestNormalizeRejectsIncompleteRequests(t *testing.T) {
	f := newFixture(t, "")
	cases := map[string]func(*automation.Request){
		"missing request ID":   func(r *automation.Request) { r.RequestID = " " },
		"control in ID":        func(r *automation.Request) { r.RequestID = "a\nb" },
		"long ID":              func(r *automation.Request) { r.RequestID = strings.Repeat("a", automation.MaxRequestID+1) },
		"no trigger":           func(r *automation.Request) { r.At = time.Time{} },
		"zero window":          func(r *automation.Request) { r.StartWithin = 0 },
		"negative timeout":     func(r *automation.Request) { r.Timeout = -time.Second },
		"no grant":             func(r *automation.Request) { r.AllowNative = false },
		"relative cwd":         func(r *automation.Request) { r.Cwd = "." },
		"no command":           func(r *automation.Request) { r.Argv = nil },
		"bare executable name": func(r *automation.Request) { r.Argv = []string{"git", "status"} },
		"NUL in argument":      func(r *automation.Request) { r.Argv = append(r.Argv, "a\x00b") },
	}
	for name, change := range cases {
		req := f.request()
		change(&req)
		if _, err := automation.Normalize(req); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSpecFingerprintIdentifiesTheExactCommand(t *testing.T) {
	f := newFixture(t, "")
	fp := func(change func(*automation.Request)) string {
		req := f.request("a", "b")
		change(&req)
		spec, err := automation.Normalize(req)
		if err != nil {
			t.Fatal(err)
		}
		return spec.Fingerprint
	}
	base := fp(func(*automation.Request) {})
	if base != fp(func(r *automation.Request) { r.At = at.Add(time.Hour) }) {
		t.Error("the fingerprint depends on the trigger")
	}
	if base == fp(func(r *automation.Request) { r.Argv = []string{f.exe, "a b"} }) {
		t.Error("joined arguments share a fingerprint")
	}
	if base == fp(func(r *automation.Request) { r.Cwd = filepath.Dir(f.exe) }) {
		t.Error("another cwd shares a fingerprint")
	}
	if len(base) != 64 || strings.Contains(base, "check") {
		t.Errorf("fingerprint %q is not a SHA-256 digest", base)
	}
}

func TestSpecNormalizesTheTriggerWithoutTheClockOrFiles(t *testing.T) {
	req := automation.Request{
		RequestID: "r", At: at.In(time.FixedZone("", 3600)), StartWithin: window, Timeout: time.Minute,
		Cwd: "/no/such/workspace", Argv: []string{"/no/such/executable"}, AllowNative: true,
	}
	spec, err := automation.Normalize(req)
	if err != nil {
		t.Fatal(err)
	}
	if spec.At.Location() != time.UTC || !spec.At.Equal(at) || !spec.Deadline.Equal(at.Add(window)) {
		t.Errorf("trigger = %v until %v", spec.At, spec.Deadline)
	}
}

func TestBindRejectsPastTriggersAndUnusablePaths(t *testing.T) {
	f := newFixture(t, "")
	spec, err := automation.Normalize(f.request())
	if err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{at, at.Add(time.Second)} {
		if _, err := automation.Bind(spec, now); err == nil {
			t.Errorf("accepted a trigger that is not after %v", now)
		}
	}
	plain := filepath.Join(f.cwd, "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*automation.Request){
		"missing executable": func(r *automation.Request) { r.Argv = []string{filepath.Join(f.cwd, "absent")} },
		"not executable":     func(r *automation.Request) { r.Argv = []string{plain} },
		"directory":          func(r *automation.Request) { r.Argv = []string{f.cwd} },
		"missing cwd":        func(r *automation.Request) { r.Cwd = filepath.Join(f.cwd, "absent") },
		"cwd is a file":      func(r *automation.Request) { r.Cwd = plain },
	}
	for name, change := range cases {
		req := f.request()
		change(&req)
		spec, err := automation.Normalize(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := automation.Bind(spec, f.clock.Now()); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), f.cwd) {
			t.Errorf("%s: error names the path: %v", name, err)
		}
	}
	if f.launches() != 0 {
		t.Error("validation launched the command")
	}
}

func TestRunLaunchesOnceAtTheTriggerWithTheLiteralCommand(t *testing.T) {
	t.Setenv("CALLOSUM_CANARY", "inherited-secret")
	f := newFixture(t, `printf 'arg=%s\n' "$@"
printf 'cwd=%s\n' "$(pwd -P)"
if read -r line; then echo stdin=open; else echo stdin=eof; fi
/usr/bin/env
echo problem >&2`)
	f.clock.onSleep = func(c *clock) {
		if c.Now().Before(at) && f.launches() != 0 {
			t.Error("launched before the trigger")
		}
	}
	var events []automation.Event
	f.observe = func(e automation.Event) { events = append(events, e) }

	out, err := f.run(t.Context(), f.bind(f.request("$(echo no)", "a b; c", "*")))
	if err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.Exited, "", 1, "intent", "settle")
	if !out.Success() {
		t.Errorf("outcome %+v is not success", out)
	}
	if !f.clock.Now().Equal(at) {
		t.Errorf("dispatched at %v, want %v", f.clock.Now(), at)
	}
	if !slices.Equal(events, []automation.Event{automation.Waiting, automation.Launched}) {
		t.Errorf("events = %v", events)
	}
	resolved, err := filepath.EvalSymlinks(f.cwd)
	if err != nil {
		t.Fatal(err)
	}
	got := f.stdout.String()
	for _, want := range []string{"arg=$(echo no)\narg=a b; c\narg=*\n", "cwd=" + resolved + "\n", "stdin=eof\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("stdout lacks %q:\n%s", want, got)
		}
	}
	for _, leak := range []string{"CALLOSUM_CANARY", "inherited-secret", "HOME=", "PATH="} {
		if strings.Contains(got, leak) {
			t.Errorf("child environment has %s:\n%s", leak, got)
		}
	}
	if f.stderr.String() != "problem\n" {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}

func TestRunMissesAWakeAtTheDeadline(t *testing.T) {
	f := newFixture(t, "")
	f.clock.onSleep = func(c *clock) { c.set(at.Add(window)) }
	out, err := f.run(t.Context(), f.bind(f.request()))
	if err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.Missed, "", 0, "settle")
}

func TestRunLaunchesJustInsideTheWindow(t *testing.T) {
	f := newFixture(t, "")
	f.clock.onSleep = func(c *clock) { c.set(at.Add(window - time.Nanosecond)) }
	out, err := f.run(t.Context(), f.bind(f.request()))
	if err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.Exited, "", 1, "intent", "settle")
}

func TestRunRechecksTheClockAfterIntentCommits(t *testing.T) {
	t.Run("forward past the deadline", func(t *testing.T) {
		f := newFixture(t, "")
		f.journal.onIntent = func() { f.clock.set(at.Add(window)) }
		out, err := f.run(t.Context(), f.bind(f.request()))
		if err != nil {
			t.Fatal(err)
		}
		f.expect(out, automation.Missed, "", 0, "intent", "settle")
	})
	t.Run("back before the trigger", func(t *testing.T) {
		f := newFixture(t, "")
		f.journal.onIntent = func() { f.clock.set(at.Add(-time.Minute)) }
		out, err := f.run(t.Context(), f.bind(f.request()))
		if err != nil {
			t.Fatal(err)
		}
		f.expect(out, automation.NotStarted, automation.ReasonClockChange, 0, "intent", "settle")
	})
}

func TestRunRefusesChangedBindingsAtDispatch(t *testing.T) {
	cases := map[string]func(t *testing.T, f *fixture){
		"executable removed": func(t *testing.T, f *fixture) {
			t.Helper()
			if err := os.Remove(f.exe); err != nil {
				t.Error(err)
			}
		},
		"executable no longer executable": func(t *testing.T, f *fixture) {
			t.Helper()
			if err := os.Chmod(f.exe, 0o600); err != nil {
				t.Error(err)
			}
		},
		"workspace removed": func(t *testing.T, f *fixture) {
			t.Helper()
			if err := os.Remove(f.cwd); err != nil {
				t.Error(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "")
			b := f.bind(f.request())
			change(t, f)
			out, err := f.run(t.Context(), b)
			if err != nil {
				t.Fatal(err)
			}
			f.expect(out, automation.Refused, automation.ReasonBinding, 0, "settle")
		})
	}
}

func TestRunRefusesAnExecutableLinkThatWasRetargeted(t *testing.T) {
	f := newFixture(t, "")
	other := newFixture(t, "")
	link := filepath.Join(t.TempDir(), "tool")
	if err := os.Symlink(f.exe, link); err != nil {
		t.Fatal(err)
	}
	req := f.request()
	req.Argv = []string{link}
	b := f.bind(req)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other.exe, link); err != nil {
		t.Fatal(err)
	}
	out, err := f.run(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.Refused, automation.ReasonBinding, 0, "settle")
	if other.launches() != 0 {
		t.Error("the new link target was launched")
	}
}

func TestRunRefusesABusyWriterSlotWithoutALaterLaunch(t *testing.T) {
	f := newFixture(t, "")
	b := f.bind(f.request())
	writer, err := localtools.OpenWritable(f.cwd)
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.run(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.Refused, automation.ReasonWriterSlot, 0, "settle")
}

func TestRunHoldsTheWriterSlotOnlyFromDispatchToSettlement(t *testing.T) {
	f := newFixture(t, "")
	busy := func() bool {
		w, err := localtools.OpenWritable(f.cwd)
		if err != nil {
			return true
		}
		if err := w.Close(); err != nil {
			t.Error(err)
		}
		return false
	}
	var waiting, running bool
	f.clock.onSleep = func(*clock) { waiting = waiting || busy() }
	f.observe = func(e automation.Event) {
		if e == automation.Launched {
			running = busy()
		}
	}
	out, err := f.run(t.Context(), f.bind(f.request()))
	if err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.Exited, "", 1, "intent", "settle")
	if waiting || !running || busy() {
		t.Errorf("writer slot busy: waiting=%v running=%v after=%v; want false, true, false", waiting, running, busy())
	}
}

func TestRunReportsCommandFailuresWithoutRetry(t *testing.T) {
	t.Run("nonzero exit", func(t *testing.T) {
		f := newFixture(t, "exit 3")
		out, err := f.run(t.Context(), f.bind(f.request()))
		if err != nil {
			t.Fatal(err)
		}
		f.expect(out, automation.Exited, "", 1, "intent", "settle")
		if out.ExitCode == nil || *out.ExitCode != 3 || out.Success() {
			t.Errorf("outcome = %+v, want exit code 3 and no success", out)
		}
	})
	t.Run("launch failure", func(t *testing.T) {
		f := newFixture(t, "")
		if err := os.WriteFile(f.exe, []byte("#!/no/such/interpreter\n"), 0o700); err != nil { //nolint:gosec // G306: the test executable must be executable
			t.Fatal(err)
		}
		out, err := f.run(t.Context(), f.bind(f.request()))
		if err != nil {
			t.Fatal(err)
		}
		f.expect(out, automation.LaunchFailed, "", 0, "intent", "settle")
	})
	t.Run("timeout", func(t *testing.T) {
		f := newFixture(t, "/bin/sleep 600")
		var events []automation.Event
		f.observe = func(e automation.Event) { events = append(events, e) }
		req := f.request()
		req.Timeout = 300 * time.Millisecond
		out, err := f.run(t.Context(), f.bind(req))
		if err != nil {
			t.Fatal(err)
		}
		f.expect(out, automation.TimedOut, "", 1, "intent", "settle")
		if out.ExitCode != nil || !slices.Contains(events, automation.Stopping) {
			t.Errorf("outcome = %+v, events = %v", out, events)
		}
	})
}

func TestRunStartsNothingAfterAcceptedCancellation(t *testing.T) {
	t.Run("while waiting", func(t *testing.T) {
		f := newFixture(t, "")
		ctx, cancel := context.WithCancel(t.Context())
		f.clock.onSleep = func(*clock) { cancel() }
		out, err := f.run(ctx, f.bind(f.request()))
		if err != nil {
			t.Fatal(err)
		}
		f.expect(out, automation.Stopped, "", 0, "stopping", "settle")
		if out.Launched {
			t.Error("reported a launch")
		}
	})
	t.Run("while intent commits", func(t *testing.T) {
		f := newFixture(t, "")
		ctx, cancel := context.WithCancel(t.Context())
		f.journal.onIntent = cancel
		out, err := f.run(ctx, f.bind(f.request()))
		if err != nil {
			t.Fatal(err)
		}
		f.expect(out, automation.Stopped, "", 0, "intent", "stopping", "settle")
		if out.Launched {
			t.Error("reported a launch")
		}
	})
}

func TestRunStopsALaunchedCommandAfterPersistingCancellation(t *testing.T) {
	f := newFixture(t, "/bin/sleep 600")
	ctx, cancel := context.WithCancel(t.Context())
	f.observe = func(e automation.Event) {
		if e == automation.Launched {
			cancel()
		}
	}
	out, err := f.run(ctx, f.bind(f.request()))
	if err != nil {
		t.Fatal(err)
	}
	if out.Disposition != automation.Stopped || !out.Launched || out.ExitCode != nil {
		t.Errorf("outcome = %+v, want stopped after launch", out)
	}
	if want := []string{"intent", "stopping", "settle"}; !slices.Equal(f.journal.calls, want) {
		t.Errorf("journal calls = %v, want %v", f.journal.calls, want)
	}
}

func TestRunDoesNotLaunchWhenIntentCannotCommit(t *testing.T) {
	f := newFixture(t, "")
	f.journal.intentErr = errors.New("disk full")
	out, err := f.run(t.Context(), f.bind(f.request()))
	if err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.NotStarted, automation.ReasonIntent, 0, "intent", "settle")
}

func TestRunReportsUnknownWhenSettlementCannotCommitAfterLaunch(t *testing.T) {
	f := newFixture(t, "")
	f.journal.settleErr = errors.New("disk full")
	out, err := f.run(t.Context(), f.bind(f.request()))
	if !errors.Is(err, automation.ErrNotCommitted) {
		t.Fatalf("err = %v, want ErrNotCommitted", err)
	}
	if out.Disposition != automation.Unknown || !out.Launched || out.Success() {
		t.Errorf("outcome = %+v, want unknown after launch", out)
	}
	if n := f.launches(); n != 1 {
		t.Errorf("launches = %d, want 1 without retry", n)
	}
	if want := []string{"intent", "settle"}; !slices.Equal(f.journal.calls, want) {
		t.Errorf("journal calls = %v, want %v", f.journal.calls, want)
	}
}

func TestRunReportsAnUncommittedOutcomeBeforeIntentAsObserved(t *testing.T) {
	f := newFixture(t, "")
	f.clock.onSleep = func(c *clock) { c.set(at.Add(window)) }
	f.journal.settleErr = errors.New("disk full")
	out, err := f.run(t.Context(), f.bind(f.request()))
	if !errors.Is(err, automation.ErrNotCommitted) {
		t.Fatalf("err = %v, want ErrNotCommitted", err)
	}
	if out.Disposition != automation.Missed || f.launches() != 0 {
		t.Errorf("outcome = %+v with %d launches", out, f.launches())
	}
}

func TestRunForwardsBoundedOutputWithATruncationMarker(t *testing.T) {
	f := newFixture(t, `/usr/bin/yes abcdefg | /usr/bin/head -c 200000
echo short >&2`)
	out, err := f.run(t.Context(), f.bind(f.request()))
	if err != nil {
		t.Fatal(err)
	}
	f.expect(out, automation.Exited, "", 1, "intent", "settle")
	got := f.stdout.String()
	if len(got) != automation.MaxOutputBytes+len(automation.TruncationMarker) || !strings.HasSuffix(got, automation.TruncationMarker) {
		t.Errorf("stdout is %d bytes ending %q", len(got), got[max(0, len(got)-40):])
	}
	if f.stderr.String() != "short\n" {
		t.Errorf("stderr = %q", f.stderr.String())
	}
}
