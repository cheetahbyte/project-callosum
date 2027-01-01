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

var ErrDisconnected = errors.New("events stream disconnected")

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

type View struct {
	RunID          string
	ConversationID string
	Saved          bool
	Cursor         uint64
	Status         wire.Status
	Upstream       string
	Model          string
	State          string
	Text           string
	Result         *wire.Result
}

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
