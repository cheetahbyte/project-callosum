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
	MaxRequestID     = 256
	MaxOutputBytes   = 64 << 10
	TruncationMarker = "\n[callosum: output truncated]\n"

	// maxPoll bounds one wait, so that a timer stalled by machine sleep
	// cannot hide the wall clock for long.
	maxPoll = time.Second
)

type Request struct {
	RequestID   string
	At          time.Time
	StartWithin time.Duration
	Timeout     time.Duration
	Cwd         string
	Argv        []string
}

type Spec struct {
	RequestID   string
	At          time.Time
	Deadline    time.Time
	Timeout     time.Duration
	Workspace   string
	Fingerprint string

	argv []string
}

type Bound struct {
	Spec
	Computer string
	User     string

	exe, dir string
}

func ParseAt(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, errors.New("--at must be an RFC 3339 timestamp with a UTC offset, such as 2027-01-15T02:00:00Z")
	}
	return t.UTC(), nil
}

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

type Disposition string

const (
	Missed       Disposition = "missed"
	Refused      Disposition = "refused"
	NotStarted   Disposition = "not_started"
	LaunchFailed Disposition = "launch_failed"
	Exited       Disposition = "exited"
	TimedOut     Disposition = "timeout"
	Stopped      Disposition = "stopped"
	Unknown      Disposition = "unknown"
)

const (
	ReasonBinding     = "binding_changed"
	ReasonWriterSlot  = "writer_slot_unavailable"
	ReasonClockChange = "clock_stepped_back"
	ReasonIntent      = "intent_not_committed"
)

type Outcome struct {
	Disposition Disposition
	Reason      string
	Launched    bool
	ExitCode    *int
}

func (o Outcome) Success() bool {
	return o.Disposition == Exited && o.ExitCode != nil && *o.ExitCode == 0
}

type Journal interface {
	Intent(ctx context.Context) error
	Stopping(ctx context.Context) error
	Settle(ctx context.Context, o Outcome) error
}

type Event string

const (
	Waiting  Event = "waiting"
	Launched Event = "launched"
	Stopping Event = "stopping"
)

type Options struct {
	Stdout, Stderr io.Writer
	Observe        func(Event) // called from Run's goroutine
	// Now and Sleep replace the wall clock in tests. Sleep returns after d
	// or when ctx is done.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration)
}

var ErrNotCommitted = errors.New("automation: outcome not committed")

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
	intent bool
}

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

func (r *run) stopped(ctx context.Context, launched bool) Outcome {
	_ = r.j.Stopping(context.WithoutCancel(ctx))
	return Outcome{Disposition: Stopped, Launched: launched}
}
