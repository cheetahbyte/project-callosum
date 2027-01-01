package hosted

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

type RemoteOptions struct {
	Registry                    *remote.Registry
	QueueSize                   int
	Heartbeat, HeartbeatTimeout time.Duration
}

var (
	errOverloaded = errors.New("subscriber overloaded")
	errHeartbeat  = errors.New("subscriber missed a heartbeat")
	errShutdown   = errors.New("host shutting down")
	errPeer       = errors.New("subscriber left")
)

// ServeRemote serves paired network clients on ln until ctx is done or the
// host shuts down; it may be called once per host. The caller must open ln
// with remote.Listen, which requires TLS except on loopback. With
// Options.Remote, Serve calls ServeRemote itself; do not call it separately.
func (h *Host) ServeRemote(ctx context.Context, ln *remote.Listener, opts RemoteOptions) error {
	if !ln.Valid() {
		return errors.New("hosted: a listener from remote.Listen is required")
	}
	if opts.Registry == nil {
		return errors.New("hosted: a client registry is required")
	}
	if opts.QueueSize < 0 || opts.Heartbeat < 0 || opts.HeartbeatTimeout < 0 {
		return errors.New("hosted: remote limits must not be negative")
	}
	opts.QueueSize = orDefault(opts.QueueSize, 256)
	opts.Heartbeat = orDefault(opts.Heartbeat, 15*time.Second)
	opts.HeartbeatTimeout = orDefault(opts.HeartbeatTimeout, 10*time.Second)
	if !h.registry.CompareAndSwap(nil, opts.Registry) {
		return errors.New("hosted: ServeRemote was already called")
	}

	down := make(chan struct{})
	mux := h.mux()
	mux.HandleFunc("GET /v1/session-machines", h.handleSessionMachines)
	mux.HandleFunc("GET /v1/subscribe", func(w http.ResponseWriter, req *http.Request) {
		h.handleSubscribe(w, req, opts, down)
	})
	srv := &http.Server{
		Handler:           opts.Registry.Handler(mux),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    16 << 10,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	var serveErr error
	select {
	case <-ctx.Done():
	case <-h.base.Done():
	case serveErr = <-errc:
		errc = nil
	}
	close(down) // subscription sockets are hijacked: Shutdown does not see them
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
	}
	cancel()
	if errc != nil {
		serveErr = <-errc
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return serveErr
}

func (h *Host) accept(w http.ResponseWriter, req *http.Request, commit func()) bool {
	if _, ok := remote.PrincipalFrom(req.Context()); !ok {
		commit()
		return true
	}
	err := h.registry.Load().Accept(req.Context(), func() error {
		commit()
		return nil
	})
	if err != nil {
		if !remote.WriteRefusal(w, err) {
			h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the command could not be accepted")
		}
		return false
	}
	return true
}

func scopeCommand(ctx context.Context, req *http.Request) context.Context {
	if p, ok := remote.PrincipalFrom(req.Context()); ok {
		return requestid.WithScope(ctx, p.Actor()+"/"+p.ID)
	}
	return ctx
}

type subscriber struct {
	h      *Host
	conn   *websocket.Conn
	out    chan wire.ServerMessage
	ctx    context.Context
	cancel context.CancelCauseFunc

	// subs are the open subscriptions, by run ID; "" is the run list. Only
	// the reading goroutine uses it.
	subs map[string]subscription
}

type subscription struct {
	stop context.CancelFunc
	done chan struct{}
}

func (h *Host) handleSubscribe(w http.ResponseWriter, req *http.Request, opts RemoteOptions, down <-chan struct{}) {
	conn, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(4 << 10)
	ctx, cancel := context.WithCancelCause(req.Context())
	defer cancel(nil)
	s := &subscriber{
		h: h, conn: conn, out: make(chan wire.ServerMessage, opts.QueueSize),
		ctx: ctx, cancel: cancel, subs: map[string]subscription{},
	}

	info := h.hostInfo()
	s.enqueue(wire.ServerMessage{Type: wire.MessageHello, Host: &info})
	go s.read()
	go s.heartbeat(opts)
	go func() {
		select {
		case <-down:
			cancel(errShutdown)
		case <-ctx.Done():
		}
	}()
	s.write()
	s.close()
}

// enqueue queues msg, waiting while the queue is full. Messages other
// than run frames are few: the run list is resent whole after a change.
func (s *subscriber) enqueue(msg wire.ServerMessage) bool {
	select {
	case s.out <- msg:
		return true
	case <-s.ctx.Done():
		return false
	}
}

func (s *subscriber) enqueueFrame(ctx context.Context, r *run, msg wire.ServerMessage) bool {
	for {
		select {
		case s.out <- msg:
			return true
		case <-ctx.Done():
			return false
		default:
		}
		r.mu.Lock()
		behind := r.log.oldest() > msg.Frame.Cursor+1
		changed := r.changed
		r.mu.Unlock()
		if behind {
			s.cancel(errOverloaded)
			return false
		}
		select {
		case s.out <- msg:
			return true
		case <-ctx.Done():
			return false
		case <-changed:
		}
	}
}

func (s *subscriber) write() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case msg := <-s.out:
			if !s.writeMessage(msg) {
				return
			}
		}
	}
}

func (s *subscriber) writeMessage(msg wire.ServerMessage) bool {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), s.h.opts.WriteTimeout)
	defer cancel()
	if s.ctx.Err() != nil {
		return false
	}
	if err := wsjson.Write(wctx, s.conn, msg); err != nil {
		s.cancel(errOverloaded)
		return false
	}
	return true
}

func (s *subscriber) close() {
	code, reason := websocket.StatusCode(0), ""
	switch cause := context.Cause(s.ctx); {
	case errors.Is(cause, remote.ErrRevoked):
		code, reason = wire.CloseRevoked, "revoked"
	case errors.Is(cause, errOverloaded):
		code, reason = wire.CloseOverloaded, "overloaded"
	case errors.Is(cause, errHeartbeat):
		code, reason = wire.CloseHeartbeat, "heartbeat_timeout"
	case errors.Is(cause, errShutdown):
		code, reason = wire.CloseShuttingDown, "shutting_down"
	}
	if code == 0 {
		_ = s.conn.CloseNow()
		return
	}
	_ = s.conn.Close(code, reason)
}

func (s *subscriber) read() {
	defer func() {
		for key := range s.subs {
			s.unsubscribe(key)
		}
	}()
	// Cancelling a read's context closes the connection at once, which
	// would drop the close frame: reads end when the socket closes.
	rctx := context.WithoutCancel(s.ctx)
	for {
		var msg wire.ClientMessage
		if err := wsjson.Read(rctx, s.conn, &msg); err != nil {
			s.cancel(errPeer)
			return
		}
		s.handle(msg)
	}
}

func (s *subscriber) refuse(runID string, code wire.ErrorCode, message string) {
	s.enqueue(wire.ServerMessage{Type: wire.MessageError, RunID: runID, Error: &wire.Error{Code: code, Message: message}})
}

func (s *subscriber) handle(msg wire.ClientMessage) {
	if msg.Runs == (msg.RunID != "") {
		s.refuse(msg.RunID, wire.CodeInvalidRequest, "name exactly one of run_id and runs")
		return
	}
	key := msg.RunID
	switch msg.Type {
	case wire.MessageUnsubscribe:
		s.unsubscribe(key)
		s.enqueue(wire.ServerMessage{Type: wire.MessageUnsubscribed, RunID: key})
	case wire.MessageSubscribe:
		s.unsubscribe(key)
		if msg.Runs {
			s.open(key, s.followList)
			return
		}
		r, ref := s.h.find(s.ctx, key)
		if ref == nil && r.snapshot().NotOwned {
			ref = refusedNotOwner
		}
		if ref != nil {
			s.refuse(key, ref.code, ref.message)
			return
		}
		var pos uint64
		hasPos, reset := msg.After != nil, ""
		if hasPos {
			pos = *msg.After
			if msg.Instance != s.h.info.InstanceID {
				pos, hasPos, reset = 0, false, wire.ResetRestart
			}
		}
		s.open(key, func(ctx context.Context) { s.followRun(ctx, key, r, pos, hasPos, reset) })
	default:
		s.refuse(msg.RunID, wire.CodeInvalidRequest, "unknown message type")
	}
}

func (s *subscriber) open(key string, follow func(ctx context.Context)) {
	ctx, stop := context.WithCancel(s.ctx)
	sub := subscription{stop: stop, done: make(chan struct{})}
	s.subs[key] = sub
	go func() {
		defer close(sub.done)
		follow(ctx)
	}()
}

func (s *subscriber) unsubscribe(key string) {
	if sub, ok := s.subs[key]; ok {
		sub.stop()
		<-sub.done
		delete(s.subs, key)
	}
}

func (s *subscriber) followRun(ctx context.Context, runID string, r *run, pos uint64, hasPos bool, reset string) {
	for {
		r.mu.Lock()
		frames, end := r.log.next(pos, hasPos, frameBatch)
		changed := r.changed
		r.mu.Unlock()
		publicFrames(frames)
		if len(frames) == 0 {
			select {
			case <-changed:
				continue
			case <-ctx.Done():
				return
			}
		}
		for i := range frames {
			msg := wire.ServerMessage{Type: wire.MessageFrame, RunID: runID, Frame: &frames[i]}
			if frames[i].Snapshot != nil && (hasPos || reset != "") {
				msg.Type, msg.Reason = wire.MessageReset, reset
				if reset == "" {
					msg.Reason = wire.ResetCursor
				}
			}
			reset = ""
			if !s.enqueueFrame(ctx, r, msg) {
				return
			}
		}
		if end {
			return
		}
		pos, hasPos = frames[len(frames)-1].Cursor, true
	}
}

func (s *subscriber) followList(ctx context.Context) {
	for {
		changed := s.h.listChanges()
		if !s.enqueue(wire.ServerMessage{Type: wire.MessageRuns, Runs: s.h.activeRuns(s.ctx)}) {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		case <-s.h.base.Done():
			return
		}
	}
}

func (s *subscriber) heartbeat(opts RemoteOptions) {
	tick := time.NewTicker(opts.Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			// Like a read, a cancelled ping would close the connection.
			pctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), opts.HeartbeatTimeout)
			err := s.conn.Ping(pctx)
			cancel()
			if err != nil {
				s.cancel(errHeartbeat)
				return
			}
		}
	}
}
