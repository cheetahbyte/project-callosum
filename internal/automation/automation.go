// Package automation runs one explicitly scheduled command without a model.
//
// It is the deterministic core of a foreground one-shot run: validate the
// request, bind it to this computer, wait for the trigger, recheck at
// dispatch, launch at most once and report one outcome. It keeps no durable
// state. Acceptance, deduplication and the ownership lock belong to the
// caller; the launch intent, accepted cancellation and settlement are
// committed through the Journal the caller supplies.
package automation

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

const (
	// MaxRequestID is the longest request ID accepted, in bytes.
	MaxRequestID = 256
	// MaxOutputBytes bounds what is forwarded from each of stdout and stderr.
	MaxOutputBytes = 64 << 10
	// TruncationMarker is written once to a stream whose output was cut.
	TruncationMarker = "\n[callosum: output truncated]\n"

	// maxPoll bounds one wait, so that a timer stalled by machine sleep
	// cannot hide the wall clock for long.
	maxPoll = time.Second
)

// Request is one scheduled command as the caller supplied it.
type Request struct {
	RequestID   string
	At          time.Time // from ParseAt
	StartWithin time.Duration
	Timeout     time.Duration
	Cwd         string
	Argv        []string // Argv[0] is the executable
	AllowNative bool     // the grant given on this invocation
}

// Spec is a syntactically valid request. Its exported fields are what
// acceptance stores; the argument vector is not among them.
type Spec struct {
	RequestID   string
	At          time.Time // UTC
	Deadline    time.Time // At + StartWithin, exclusive
	Timeout     time.Duration
	Workspace   string // the absolute cwd as given
	Fingerprint string // SHA-256 over the executable, arguments and cwd

	argv []string
}

// Bound is a Spec bound to this computer, OS user and the resolved paths at
// acceptance. Run refuses to launch if any of them differs at dispatch.
type Bound struct {
	Spec
	Computer string
	User     string

	exe, dir string // resolved paths
}

// ParseAt parses an RFC 3339 timestamp with an explicit UTC offset and
// returns it in UTC.
func ParseAt(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, errors.New("--at must be an RFC 3339 timestamp with a UTC offset, such as 2027-01-15T02:00:00Z")
	}
	return t.UTC(), nil
}

// Normalize checks everything about req that does not depend on the clock
// or the file system, so that a resend can be matched to its original run
// even after the trigger has passed or the workspace is gone.
func Normalize(req Request) (Spec, error) {
	switch {
	case strings.TrimSpace(req.RequestID) == "" || len(req.RequestID) > MaxRequestID || strings.IndexFunc(req.RequestID, unicode.IsControl) >= 0:
		return Spec{}, errors.New("a request ID is required: non-blank, without control characters, at most " + strconv.Itoa(MaxRequestID) + " bytes")
	case req.At.IsZero():
		return Spec{}, errors.New("a trigger time is required")
	case req.StartWithin <= 0:
		return Spec{}, errors.New("the start window must be positive")
	case req.Timeout <= 0:
		return Spec{}, errors.New("the command timeout must be positive")
	case !req.AllowNative:
		return Spec{}, errors.New("native execution needs --allow-native on this invocation")
	case !filepath.IsAbs(req.Cwd) || strings.IndexByte(req.Cwd, 0) >= 0:
		return Spec{}, errors.New("the workspace directory must be an absolute path")
	case len(req.Argv) == 0 || !filepath.IsAbs(req.Argv[0]):
		return Spec{}, errors.New("the executable must be an absolute path")
	}
	for _, a := range req.Argv {
		if strings.IndexByte(a, 0) >= 0 {
			return Spec{}, errors.New("an argument contains a NUL byte")
		}
	}
	at := req.At.UTC().Round(0)
	return Spec{
		RequestID:   req.RequestID,
		At:          at,
		Deadline:    at.Add(req.StartWithin),
		Timeout:     req.Timeout,
		Workspace:   req.Cwd,
		Fingerprint: fingerprint(req.Cwd, req.Argv),
		argv:        append([]string(nil), req.Argv...),
	}, nil
}

// fingerprint hashes the length-prefixed cwd and arguments, so that distinct
// commands cannot collide by moving bytes between arguments.
func fingerprint(cwd string, argv []string) string {
	h := sha256.New()
	var n [8]byte
	for _, s := range append([]string{cwd}, argv...) {
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		io.WriteString(h, s) //nolint:errcheck,gosec // G104: hash.Hash never returns an error
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Bind accepts a new spec at wall time now: the trigger must be in the
// future, and the executable and workspace must be usable. It records the
// computer, OS user and resolved paths that dispatch rechecks.
func Bind(spec Spec, now time.Time) (Bound, error) {
	if !now.Before(spec.At) {
		return Bound{}, errors.New("the trigger time must be in the future")
	}
	b := Bound{Spec: spec}
	var err error
	if b.exe, b.dir, err = resolve(spec); err != nil {
		return Bound{}, err
	}
	if b.Computer, b.User, err = identity(); err != nil {
		return Bound{}, err
	}
	return b, nil
}

// resolve returns the real paths of the executable and the workspace, or why
// one of them cannot be used. Errors name the role, not the path.
func resolve(spec Spec) (exe, dir string, err error) {
	if exe, err = filepath.EvalSymlinks(spec.argv[0]); err != nil {
		return "", "", errors.New("the executable is not available")
	}
	fi, err := os.Stat(exe)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return "", "", errors.New("the executable is not an executable file")
	}
	if dir, err = filepath.EvalSymlinks(spec.Workspace); err != nil {
		return "", "", errors.New("the workspace directory is not available")
	}
	if fi, err = os.Stat(dir); err != nil || !fi.IsDir() {
		return "", "", errors.New("the workspace is not a directory")
	}
	return exe, dir, nil
}

func identity() (computer, user string, err error) {
	if computer, err = os.Hostname(); err != nil {
		return "", "", errors.New("cannot identify this computer")
	}
	return computer, strconv.Itoa(os.Getuid()), nil
}

// Disposition is the terminal state of a run.
type Disposition string

// Dispositions. Only Exited with exit code zero is success.
const (
	Missed       Disposition = "missed"        // the deadline passed; nothing launched
	Refused      Disposition = "refused"       // a dispatch check failed; nothing launched
	NotStarted   Disposition = "not_started"   // abandoned before launch for the given reason
	LaunchFailed Disposition = "launch_failed" // the OS did not start the command
	Exited       Disposition = "exited"        // the command ended; see ExitCode
	TimedOut     Disposition = "timeout"       // the command was stopped at its timeout
	Stopped      Disposition = "stopped"       // cancellation was accepted; see Launched
	Unknown      Disposition = "unknown"       // a launch may have occurred but settlement did not commit
)

// Reasons given with Refused and NotStarted.
const (
	ReasonBinding     = "binding_changed"         // computer, user, executable or workspace no longer match
	ReasonWriterSlot  = "writer_slot_unavailable" // the workspace writer slot could not be taken
	ReasonClockChange = "clock_stepped_back"      // wall time was before the trigger after intent committed
	ReasonIntent      = "intent_not_committed"    // the launch intent could not be committed
)

// Outcome is what Run observed. A known exit status does not establish which
// external effects happened.
type Outcome struct {
	Disposition Disposition
	Reason      string // set for Refused and NotStarted
	Launched    bool   // the command was started, so native effects are possible
	ExitCode    *int   // set for Exited
}

// Success reports a command that ran and exited zero.
func (o Outcome) Success() bool {
	return o.Disposition == Exited && o.ExitCode != nil && *o.ExitCode == 0
}

// Journal is the durable record of one accepted run. Each method commits
// before it returns nil. The caller creates it at acceptance, while holding
// the run's ownership lock.
type Journal interface {
	// Intent commits the single launch intent. Nothing is launched unless
	// it returns nil.
	Intent(ctx context.Context) error
	// Stopping commits an accepted cancellation. It is called at most once,
	// before the command is signalled.
	Stopping(ctx context.Context) error
	// Settle commits the settlement and terminal outcome together. It is
	// called exactly once per Run.
	Settle(ctx context.Context, o Outcome) error
}

// Event is a progress report from Run.
type Event string

// Events, in the order they can occur.
const (
	Waiting  Event = "waiting"  // before the trigger
	Launched Event = "launched" // the command was started
	Stopping Event = "stopping" // cancellation or timeout is stopping the command
)

// Options adjusts Run. The zero value uses the wall clock and discards
// output.
type Options struct {
	Stdout, Stderr io.Writer   // receive at most MaxOutputBytes each, live
	Observe        func(Event) // called from Run's goroutine
	// Now and Sleep replace the wall clock in tests. Sleep returns after d
	// or when ctx is done.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration)
}

// ErrNotCommitted wraps the error Run returns when settlement was not
// committed. The durable record then stays unfinished for recovery.
var ErrNotCommitted = errors.New("automation: outcome not committed")

// Run owns b from acceptance to settlement. It waits for the trigger,
// rechecks time, bindings and cancellation at dispatch, commits one launch
// intent, starts the command at most once and settles exactly once. It never
// retries. Cancelling ctx requests a stop: before launch nothing starts;
// after launch the command's process group is killed and reaped.
//
// The error is non-nil only when settlement did not commit. The outcome is
// then Unknown if the intent had committed, and otherwise what was observed.
func Run(ctx context.Context, b Bound, j Journal, o Options) (Outcome, error) {
	r := run{b: b, j: j, o: o.withDefaults()}
	out := r.dispatch(ctx)
	// Settlement must commit even though the invocation was cancelled.
	if err := j.Settle(context.WithoutCancel(ctx), out); err != nil {
		if r.intent {
			out = Outcome{Disposition: Unknown, Launched: out.Launched}
		}
		return out, fmt.Errorf("%w: %w", ErrNotCommitted, err)
	}
	return out, nil
}

func (o Options) withDefaults() Options {
	if o.Now == nil {
		// Round drops the monotonic reading: the trigger is wall time.
		o.Now = func() time.Time { return time.Now().Round(0) }
	}
	if o.Sleep == nil {
		o.Sleep = sleep
	}
	if o.Observe == nil {
		o.Observe = func(Event) {}
	}
	return o
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

type run struct {
	b      Bound
	j      Journal
	o      Options
	intent bool // the launch intent committed
}

// dispatch returns the outcome to settle. It is the only place that decides
// whether to launch, so cancellation and launch are ordered by this
// goroutine: a cancellation seen at the last check wins, a later one stops
// the started command.
func (r *run) dispatch(ctx context.Context) Outcome {
	r.o.Observe(Waiting)
	for {
		if ctx.Err() != nil {
			return r.stopped(ctx, false)
		}
		now := r.o.Now()
		if !now.Before(r.b.Deadline) {
			return Outcome{Disposition: Missed}
		}
		if !now.Before(r.b.At) {
			break
		}
		r.o.Sleep(ctx, min(r.b.At.Sub(now), maxPoll))
	}

	if reason := r.b.changed(); reason != "" {
		return Outcome{Disposition: Refused, Reason: reason}
	}
	// The writer slot is held from admission through settlement of the
	// command, not while waiting for the trigger.
	slot, err := localtools.OpenNative(r.b.Workspace)
	if err != nil {
		return Outcome{Disposition: Refused, Reason: ReasonWriterSlot}
	}
	// Nothing was written through the slot, so a failed release loses nothing.
	defer func() { _ = slot.Close() }()

	if err := r.j.Intent(ctx); err != nil {
		if ctx.Err() != nil {
			return r.stopped(ctx, false)
		}
		return Outcome{Disposition: NotStarted, Reason: ReasonIntent}
	}
	r.intent = true

	// The commit took time: decide again whether this is still the launch
	// that was accepted.
	now := r.o.Now()
	switch {
	case ctx.Err() != nil:
		return r.stopped(ctx, false)
	case !now.Before(r.b.Deadline):
		return Outcome{Disposition: Missed}
	case now.Before(r.b.At):
		return Outcome{Disposition: NotStarted, Reason: ReasonClockChange}
	}
	return r.launch(ctx)
}

// changed reports why the bindings made at acceptance no longer hold.
func (b Bound) changed() string {
	exe, dir, err := resolve(b.Spec)
	if err != nil || exe != b.exe || dir != b.dir {
		return ReasonBinding
	}
	if computer, user, err := identity(); err != nil || computer != b.Computer || user != b.User {
		return ReasonBinding
	}
	return ""
}

// stopped commits the accepted cancellation and returns its outcome. A
// failed commit is left to settlement, which reports it.
func (r *run) stopped(ctx context.Context, launched bool) Outcome {
	_ = r.j.Stopping(context.WithoutCancel(ctx))
	return Outcome{Disposition: Stopped, Launched: launched}
}
