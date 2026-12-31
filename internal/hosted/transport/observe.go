package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// ErrDisconnected reports that an events stream broke before the end of
// the run was reported. Resume with After(cursor of the last frame
// received).
var ErrDisconnected = errors.New("events stream disconnected")

// ErrProtocol reports an events stream the client cannot read: a line
// that is too long, is not a frame, or sets neither or both of Event and
// Snapshot. Reconnecting is not expected to help.
var ErrProtocol = errors.New("events stream protocol error")

// Observe opens one events stream and calls fn for each frame in order
// until the run's end is reported (returns nil), fn returns an error
// (returned as is), ctx ends (ctx error), or the stream breaks first (an
// error for which errors.Is(err, ErrDisconnected) is true).
//
// from selects where to begin: Latest() asks for a fresh snapshot;
// After(cursor) resumes after the last frame the caller received. A frame
// counts as received once fn has been called for it. Only ctx bounds the
// stream's duration.
func (c *Client) Observe(ctx context.Context, runID string, from Position, fn func(wire.Frame) error) error {
	path, err := runPath(runID, "/events")
	if err != nil {
		return err
	}
	resp, err := c.Send(ctx, http.MethodGet, path+from.query(), nil, "")
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			return fmt.Errorf("%w: %w", ErrDisconnected, err)
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return DecodeError(resp)
	}

	r := bufio.NewReaderSize(resp.Body, 64<<10)
	var line []byte
	for {
		line, err = readLine(r, line, c.maxLine)
		if err != nil {
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case errors.Is(err, ErrProtocol):
				return err
			default:
				return fmt.Errorf("%w before the run's end: %w", ErrDisconnected, err)
			}
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		f, err := parseFrame(line)
		if err != nil {
			return err
		}
		if err := fn(f); err != nil {
			return err
		}
		if isEnd(f) {
			return nil
		}
	}
}

// readLine reads one newline-terminated line into buf, reusing it. A line
// longer than limit bytes (excluding the newline) is ErrProtocol. A line
// cut short by EOF or a read error returns that error.
func readLine(r *bufio.Reader, buf []byte, limit int) ([]byte, error) {
	buf = buf[:0]
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(bytes.TrimSuffix(buf, []byte{'\n'})) > limit {
			return nil, fmt.Errorf("%w: line longer than %d bytes", ErrProtocol, limit)
		}
		switch {
		case err == nil:
			return buf, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

func parseFrame(line []byte) (wire.Frame, error) {
	var f wire.Frame
	if err := json.Unmarshal(line, &f); err != nil {
		return f, fmt.Errorf("%w: undecodable frame: %w", ErrProtocol, err)
	}
	if (f.Event == nil) == (f.Snapshot == nil) {
		return f, fmt.Errorf("%w: frame %d must set exactly one of event and snapshot", ErrProtocol, f.Cursor)
	}
	return f, nil
}

// isEnd reports whether f reports the end of the run.
func isEnd(f wire.Frame) bool {
	if f.Snapshot != nil {
		return f.Snapshot.Status == wire.StatusEnded
	}
	return f.Event.Kind == wire.EventOutcome
}

// Follow observes a run to its end and returns the View at the end. It
// calls fn for each frame in order, like Observe, and after a disconnect,
// or while the host is unavailable, it reconnects after the last frame fn
// accepted (or from, if none was) with a short backoff. It never starts or
// resends work.
//
// Follow gives up and returns the View so far when fn returns an error
// (returned as is), ctx ends, the stream is unreadable (ErrProtocol), the
// host refuses the request (*Error), or reconnecting fails repeatedly
// without a frame arriving. After an in-memory host restarted, the run is
// unknown (wire.CodeUnknownRun), which is returned at once; a durable host
// sends a snapshot from its work history instead. A run live in another
// process is refused with wire.CodeNotOwner.
func (c *Client) Follow(ctx context.Context, runID string, from Position, fn func(wire.Frame) error) (View, error) {
	var (
		view     View
		pos      = from
		failures int
		delay    = c.backoffMin
		fnErr    error
	)
	accept := func(f wire.Frame) error {
		if err := fn(f); err != nil {
			fnErr = err
			return err
		}
		view.Apply(f)
		pos = After(f.Cursor)
		failures = 0
		delay = c.backoffMin
		return nil
	}
	for {
		err := c.Observe(ctx, runID, pos, accept)
		switch {
		case err == nil:
			return view, nil
		case fnErr != nil:
			return view, fnErr
		case ctx.Err() != nil:
			return view, ctx.Err()
		case !errors.Is(err, ErrDisconnected) && !errors.Is(err, ErrUnavailable):
			return view, err
		}
		failures++
		if failures >= c.maxAttempts {
			return view, fmt.Errorf("gave up following run after %d failed attempts: %w", failures, err)
		}
		timer := time.NewTimer(jitter(delay))
		select {
		case <-ctx.Done():
			timer.Stop()
			return view, ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*2, c.backoffMax)
	}
}

// jitter spreads a reconnect delay over [d/2, d], so that clients cut off
// together do not reconnect together.
func jitter(d time.Duration) time.Duration {
	half := d / 2
	if half <= 0 {
		return d
	}
	return half + rand.N(half+1) //nolint:gosec // G404: timing spread, not a secret
}

// View is the client's picture of a run, folded from frames.
type View struct {
	RunID          string
	ConversationID string // from a snapshot of a durable host's run
	Saved          bool   // the last snapshot was read from the work history
	Cursor         uint64 // cursor of the last frame applied
	Status         wire.Status
	Upstream       string
	Model          string
	State          string
	Text           string
	Result         *wire.Result
}

// Apply folds one frame into v. A snapshot replaces v. A text event
// appends to Text, a state event sets State, and an outcome event sets
// Result and ends the run; any other event marks an unknown status
// active. An event at or before Cursor is a duplicate and is ignored.
func (v *View) Apply(f wire.Frame) {
	if s := f.Snapshot; s != nil {
		*v = View{
			RunID:          s.RunID,
			ConversationID: s.ConversationID,
			Saved:          s.Saved,
			Cursor:         f.Cursor,
			Status:         s.Status,
			Upstream:       s.Upstream,
			Model:          s.Model,
			State:          s.State,
			Text:           s.Text,
			Result:         s.Result,
		}
		return
	}
	e := f.Event
	if e == nil || (v.Cursor > 0 && f.Cursor <= v.Cursor) {
		return
	}
	v.Cursor = f.Cursor
	if v.Status == "" {
		v.Status = wire.StatusActive
	}
	switch e.Kind {
	case wire.EventText:
		v.Text += e.Text
	case wire.EventState:
		v.State = e.State
	case wire.EventOutcome:
		v.Result = e.Result
		v.Status = wire.StatusEnded
	default:
	}
}
