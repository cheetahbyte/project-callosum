package main

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/host"
	"github.com/cheetahbyte/axon/internal/rpc"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/terminalapi"
)

const leaveTimeout = 2 * time.Second

type axonSession struct {
	*rpc.Client
	farewell func(context.Context) error // sent before closing, or nil
}

var _ interface {
	terminalSession
	queueControls
	questionControls
	asideControls
	compactControls
	contextControls
	handoffControls
	directoryControls
	resultControls
	modelControls
	scopedModelControls
	thinkingControls
	readOnlyControls
	agentControls
	taskControls
	mcpControls
	resumeCatalog
} = axonSession{}

// Leave detaches from a shared host, which keeps serving the session, and
// shuts down a command's runtime, which serves only this terminal. A direct
// session ends with its connection.
func (c axonSession) Leave() {
	defer func() { _ = c.Close() }()
	if c.farewell == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
	defer cancel()
	_ = c.farewell(ctx)
}

func openAxonSession(ctx context.Context, target sessionTarget) openedSession {
	cl, rt, err := target.dial(ctx)
	if err != nil {
		return openedSession{err: err}
	}
	s := axonSession{Client: cl}
	if len(target.command) > 0 {
		s.farewell = cl.Shutdown
		r := openedSession{client: s}
		r.hello, r.err = cl.Hello(ctx)
		return r
	}
	if !target.direct {
		s.farewell = cl.Detach
	}
	r := openedSession{client: s}
	if rt != nil {
		r.owned = axonHost{rt}
	}
	r.hello, r.err = cl.HelloWith(ctx, "tui", "axon")
	return r
}

// axonHost is a runtime this process serves on the session's socket.
type axonHost struct{ *host.Runtime }

func (h axonHost) Reconnect(ctx context.Context) openedSession {
	cl, err := h.Connect()
	if err != nil {
		return openedSession{err: err}
	}
	r := openedSession{client: axonSession{Client: cl, farewell: cl.Detach}, owned: h}
	r.hello, r.err = cl.HelloWith(ctx, "tui", "axon")
	return r
}

func (h axonHost) Peers(self string) int { return peerCount(h.Clients(), self) }

// peerCount counts the attached clients other than self.
func peerCount(clients []terminalapi.ClientInfo, self string) int {
	n := 0
	for _, c := range clients {
		if c.ID != self {
			n++
		}
	}
	return n
}

// sessionID resolves the resume reference to the id that names a host: a
// session with a log, or a live host whose session has none yet.
func (target sessionTarget) sessionID(root string) (string, error) {
	id := target.resume
	if id == "" {
		return "", nil
	}
	path, err := app.ResolveResume(root, target.dir, id)
	if err == nil {
		base := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		return base[strings.LastIndexByte(base, '_')+1:], nil
	}
	if _, ok := host.Lookup(root, id); ok {
		return id, nil
	}
	return "", err
}

// dial connects to the runtime and returns the runtime too when this process
// hosts it.
func (target sessionTarget) dial(ctx context.Context) (*rpc.Client, *host.Runtime, error) {
	if len(target.command) > 0 {
		c, err := rpc.DialCommand(target.command)
		return c, nil, err
	}
	if target.direct {
		c, err := rpc.OpenLocal(ctx, app.Options{Cwd: target.dir, Resume: target.resume, Model: target.model, Thinking: target.effort})
		return c, nil, err
	}
	root := config.Root()
	id, err := target.sessionID(root)
	if err != nil {
		return nil, nil, err
	}
	if id != "" {
		if info, ok := host.Lookup(root, id); ok {
			c, err := rpc.DialUnix(ctx, info.Socket)
			return c, nil, err
		}
	}
	if target.separate {
		info, err := host.Ensure(ctx, host.EnsureOptions{AxonHome: root, Dir: target.dir, Resume: id, Model: target.model, Effort: target.effort})
		if err != nil {
			return nil, nil, err
		}
		c, err := rpc.DialUnix(ctx, info.Socket)
		return c, nil, err
	}
	// The runtime outlives the attempt to open it; Stop ends it.
	rt, err := host.Start(context.WithoutCancel(ctx), host.ServeOptions{
		AxonHome: root,
		App:      app.Options{Cwd: target.dir, Resume: id, Model: target.model, Thinking: target.effort},
	})
	if errors.Is(err, host.ErrAlreadyHosted) && id != "" {
		// Another process started hosting it since the lookup.
		if info, ok := host.Lookup(root, id); ok {
			c, err := rpc.DialUnix(ctx, info.Socket)
			return c, nil, err
		}
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, err
	}
	if ctx.Err() != nil {
		_ = rt.Stop()
		return nil, nil, ctx.Err()
	}
	c, err := rt.Connect()
	if err != nil {
		_ = rt.Stop()
		return nil, nil, err
	}
	return c, rt, nil
}

// rpcHistory reads the session log through history_page, for one page
// loaded off the loop's goroutine. It learns where the log starts and ends
// from the replies; until then the end is unbounded and the host clamps it.
type rpcHistory struct {
	ctx        context.Context
	client     *rpc.Client
	start, end int64
}

func (c axonSession) History(ctx context.Context) historySource {
	return &rpcHistory{ctx: ctx, client: c.Client, end: math.MaxInt64}
}

func (h *rpcHistory) Start() int64 { return h.start }
func (h *rpcHistory) End() int64   { return h.end }

func (h *rpcHistory) Before(end int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error) {
	p, err := h.client.HistoryPage(h.ctx, end, maxBytes)
	if err != nil {
		return nil, end, err
	}
	if !p.HasMore {
		h.start = p.Start
	}
	if p.End > 0 && p.End < h.end {
		h.end = p.End
	}
	return historyRecords(p.Entries), p.Start, nil
}

func (h *rpcHistory) From(start, limit int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error) {
	if start >= limit {
		return nil, start, nil
	}
	p, err := h.client.HistoryFrom(h.ctx, start, maxBytes)
	if err != nil || p.End <= start {
		return nil, start, err // a host without byte cursors reads no further
	}
	es := p.Entries
	for i := range es {
		if es[i].Off >= limit {
			es = es[:i]
			break
		}
	}
	return historyRecords(es), min(p.End, limit), nil
}

// historyRecords translates log entries; a record's position is the offset of
// its entry in the log.
func historyRecords(entries []session.HistoryEntry) []terminalapi.HistoryRecord {
	records := make([]terminalapi.HistoryRecord, len(entries))
	for i := range entries {
		e := &entries[i].Entry
		r := terminalapi.HistoryRecord{Pos: entries[i].Off, Boundary: session.PageBoundary(e)}
		switch e.Kind {
		case session.KindMessage:
			r.Message = e.Message
		case session.KindCompaction:
			r.Compacted = true
		case session.KindCheck:
			r.Check = checkOf(e)
		}
		records[i] = r
	}
	return records
}

func checkOf(e *session.Entry) *core.CheckResult {
	r := &core.CheckResult{Command: e.Text, File: e.Path, OpenSteps: e.Paths, Elapsed: time.Duration(e.ElapsedMS) * time.Millisecond}
	if e.Passed != nil {
		r.Passed = *e.Passed
	}
	if e.ExitCode != nil {
		r.ExitCode = *e.ExitCode
	}
	return r
}

func (c axonSession) Prompt(ctx context.Context, text string, images []core.Image) error {
	_, err := c.Client.Prompt(ctx, text, promptImages(images))
	return err
}

func (c axonSession) QueueInput(ctx context.Context, opID string, q core.QueuedMessage, done func(int64, error)) error {
	return c.Client.QueueInput(ctx, opID, q.Text, promptImages(q.DisplayImages), q.FollowUp, done)
}

func promptImages(images []core.Image) []rpc.ImageParam {
	var wireImgs []rpc.ImageParam
	for _, img := range images {
		wireImgs = append(wireImgs, rpc.ImageParam{
			Name: img.Name,
			Data: base64.StdEncoding.EncodeToString(img.Data),
		})
	}
	return wireImgs
}
