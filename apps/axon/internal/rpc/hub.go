package rpc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

const defaultGracePeriod = 30 * time.Second

// HubStatus is a snapshot of a running multi-client Hub, delivered to OnStatus.
type HubStatus struct {
	SessionID string
	Cwd       string
	Running   bool
	Clients   []ClientInfo
}

// HubOptions configures NewHub.
type HubOptions struct {
	DiscoverMCP bool // Connect configured servers in the background on startup.
	App         app.Options
	GracePeriod time.Duration // idle time with 0 clients before exiting; <= 0 uses 30s
	OnStatus    func(HubStatus)

	open openSession // test seam; nil uses startSession
}

// Hub owns one live app.Session and multiplexes multiple RPC clients over a
// net.Listener (typically a Unix domain socket).
type Hub struct {
	discoverMCP   bool
	stopDiscovery context.CancelFunc
	discoveryDone chan struct{}
	d             *driver
	grace         time.Duration
	onStatus      func(HubStatus)

	events      chan hubEvent
	local       chan net.Conn // in-process connections, accepted next to the listener's
	release     chan struct{} // closed by Release
	releaseOnce sync.Once
	wg          sync.WaitGroup
}

type hubEventKind int

const (
	hubJoin hubEventKind = iota
	hubFrame
	hubLeave
)

type hubEvent struct {
	kind  hubEventKind
	conn  *clientConn
	frame inputFrame
	ready chan error // for hubJoin: nil on success, non-nil on handshake error
}

// NewHub starts the session and returns a Hub ready to Serve a net.Listener.
func NewHub(ctx context.Context, opts HubOptions) (*Hub, error) {
	open := opts.open
	if open == nil {
		open = startSession
	}
	grace := opts.GracePeriod
	if grace <= 0 {
		grace = defaultGracePeriod
	}
	hctx, cancel := context.WithCancel(ctx)
	d := &driver{
		ctx:         hctx,
		cancel:      cancel,
		multi:       true,
		jobs:        make(chan struct{}, 1),
		child:       make(chan struct{}, 1),
		wakeRuntime: make(chan struct{}, 1),
		clients:     make(map[string]*clientConn),
		queuedMeta:  make(map[int64]queuedRef),
		pending:     make(map[int64]struct{}),
		questions:   make(map[string]*question),
		previews:    make(map[string]*previewReq),
	}
	h := &Hub{discoverMCP: opts.DiscoverMCP,
		d:        d,
		grace:    grace,
		onStatus: opts.OnStatus,
		events:   make(chan hubEvent, 64),
		local:    make(chan net.Conn),
		release:  make(chan struct{}),
	}
	d.onState = h.notifyStatus

	appOpts := opts.App
	appOpts.Sink = sinkFunc(func(e core.Event) { d.emit("", e) })
	appOpts.SubagentEvent = d.emit
	appOpts.User = d
	appOpts.HostTools = d.hostTools
	appOpts.OnJobExit = func() { wake(d.jobs) }
	appOpts.OnSubagent = func() { wake(d.child) }
	d.mcpStale.Store(true)
	onJobChange, onMCP := appOpts.OnJobChange, appOpts.OnMCP
	appOpts.OnJobChange = func() {
		if onJobChange != nil {
			onJobChange()
		}
		wake(d.wakeRuntime)
	}
	appOpts.OnMCP = func() {
		if onMCP != nil {
			onMCP()
		}
		d.mcpStale.Store(true)
		wake(d.wakeRuntime)
	}

	sess, err := open(hctx, appOpts)
	if err != nil {
		cancel()
		if sess != nil {
			sess.close(context.WithoutCancel(ctx), "other")
		}
		return nil, fmt.Errorf("hub startup: %w", err)
	}
	d.sess = sess
	return h, nil
}

// SessionID returns the session's unique ID.
func (h *Hub) SessionID() string { return h.d.sess.Log.ID() }

// Status returns the current HubStatus snapshot.
func (h *Hub) Status() HubStatus {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	return HubStatus{
		SessionID: h.d.sess.Log.ID(),
		Cwd:       h.d.sess.Dir(),
		Running:   h.d.active != nil,
		Clients:   h.d.clientInfosLocked(),
	}
}

// Work returns the session's current work. It is safe from any goroutine.
func (h *Hub) Work() Work {
	h.d.mu.Lock()
	w := Work{Running: h.d.active != nil}
	h.d.mu.Unlock()
	if jobs := h.d.sess.Jobs; jobs != nil {
		w.Jobs = jobs.Running()
	}
	if agents := h.d.sess.Subagents; agents != nil {
		w.Agents = agents.Running()
	}
	return w
}

// Release makes Serve return at the first moment the session has no client
// and no work, instead of after the grace period. Serve decides on its own
// loop, so no operation can start between the check and the end. Release
// returns at once and is safe to call more than once.
func (h *Hub) Release() {
	h.releaseOnce.Do(func() { close(h.release) })
}

// Connect joins a client to the hub through an in-memory pipe. It blocks
// until Serve accepts the connection, and fails once the hub has stopped.
func (h *Hub) Connect() (*Client, error) {
	server, client := net.Pipe()
	select {
	case h.local <- server:
		return NewClient(client, client), nil
	case <-h.d.ctx.Done():
		_ = server.Close()
		_ = client.Close()
		return nil, net.ErrClosed
	}
}

func (h *Hub) notifyStatus() {
	if h.onStatus != nil {
		h.onStatus(h.Status())
	}
}

// Serve accepts connections on ln and from Connect, and drives the session
// until ctx is cancelled, a client sends shutdown, the idle grace period
// expires with zero attached clients and no work, or, after Release, the
// session has neither. A nil ln accepts only Connect. Serve closes ln and
// the session before returning.
func (h *Hub) Serve(ln net.Listener) error { //nolint:gocognit // legacy state machine kept intact
	// Discovery belongs to the session, not a particular attachment. An
	// explicit MCP operation and startup discovery share the server locks.
	if tool := h.d.sess.MCP(); h.discoverMCP && tool != nil && tool.Enabled() {
		ctx, cancel := context.WithCancel(h.d.ctx)
		h.stopDiscovery = cancel
		h.discoveryDone = make(chan struct{})
		cwd := h.d.sess.Dir()
		go func() { defer close(h.discoveryDone); tool.Connect(ctx, cwd, "") }()
	}
	d := h.d
	defer d.cancel()

	serve := func(c net.Conn) {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			h.serveConn(c)
		}()
	}
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		if ln == nil {
			return
		}
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			serve(c)
		}
	}()
	stopLocal := make(chan struct{})
	localDone := make(chan struct{})
	go func() {
		defer close(localDone)
		for {
			select {
			case c := <-h.local:
				serve(c)
			case <-stopLocal:
				return
			}
		}
	}()

	// Arm grace timer immediately in case no client ever connects.
	graceTimer := time.NewTimer(h.grace)
	graceArmed := true
	releaseC, released := (<-chan struct{})(h.release), false
	loopDone := false
	// idle reports whether ending the session now would drop a client or
	// stop work, background commands and agents included. Their ends wake
	// this loop, which calls updateGrace again, so nothing polls.
	idle := func() bool {
		d.mu.Lock()
		n := len(d.clients)
		d.mu.Unlock()
		return n == 0 && !h.Work().Busy()
	}
	stopGrace := func() {
		if !graceArmed {
			return
		}
		if !graceTimer.Stop() {
			select {
			case <-graceTimer.C:
			default:
			}
		}
		graceArmed = false
	}
	updateGrace := func() {
		if idle() {
			if released {
				loopDone = true
			} else if !graceArmed {
				graceTimer.Reset(h.grace)
				graceArmed = true
			}
		} else {
			stopGrace()
		}
	}

	var shutdownConn *clientConn
	var shutdownID int64

	// Session replay and request construction can temporarily dwarf live state.
	// Return those pages on the first quiet iteration after each run.
	releasePending := true
	for !loopDone && d.ctx.Err() == nil {
		var done <-chan error
		if d.active != nil {
			done = d.active.done
			releasePending = true
		} else if releasePending &&
			(d.sess.Subagents == nil || d.sess.Subagents.Running() == 0) &&
			(d.sess.Jobs == nil || d.sess.Jobs.Running() == 0) {
			debug.FreeOSMemory()
			releasePending = false
		}
		var graceC <-chan time.Time
		if graceArmed {
			graceC = graceTimer.C
		}
		select {
		case <-d.ctx.Done():
			loopDone = true
		case <-graceC:
			graceArmed = false
			if idle() {
				loopDone = true
			}
		case <-releaseC:
			releaseC, released = nil, true
			updateGrace()
		case ev := <-h.events:
			switch ev.kind {
			case hubJoin:
				err := h.handleJoin(ev.conn, ev.frame)
				ev.ready <- err
				updateGrace()
			case hubFrame:
				if ev.conn.closed {
					continue
				}
				d.current = ev.conn
				shutdown, _ := d.dispatch(ev.frame)
				d.current = nil
				if shutdown {
					shutdownConn = ev.conn
					shutdownID = ev.frame.request.ID
					loopDone = true
				}
				updateGrace()
			case hubLeave:
				h.handleLeave(ev.conn)
				updateGrace()
			}
		case err := <-done:
			d.settle(err, true)
			d.pushRuntime()
			updateGrace()
		case <-d.child:
			d.sess.subagentWoke()
			d.schedule()
			d.pushRuntime()
			updateGrace()
		case <-d.jobs:
			d.schedule()
			d.pushRuntime()
			updateGrace()
		case <-d.wakeRuntime:
			// A background command that was killed ends without an exit
			// notice; its change still arrives here.
			d.pushRuntime()
			updateGrace()
		}
	}

	stopGrace()
	if ln != nil {
		_ = ln.Close()
	}
	<-acceptDone
	close(stopLocal)
	<-localDone

	if d.active != nil {
		d.active.cancel()
		d.settle(<-d.active.done, false)
	}
	d.mu.Lock()
	if d.aside != nil {
		d.aside.cancel()
	}
	d.mu.Unlock()
	d.asides.Wait()
	if h.stopDiscovery != nil {
		h.stopDiscovery()
		<-h.discoveryDone
	}
	if d.sess != nil {
		d.sess.close(context.WithoutCancel(d.ctx), "other")
	}
	if d.guest != nil {
		d.guest.Close()
	}

	// Reply to shutdown requester and notify/close remaining clients.
	// Seal their output queues before cancelling d.ctx so the shutdown reply
	// and detached notifications flush cleanly to every socket.
	if shutdownID != 0 && shutdownConn != nil {
		d.mu.Lock()
		d.sendToLocked(shutdownConn, replyResult(shutdownID, struct{}{}))
		d.mu.Unlock()
	}
	d.mu.Lock()
	var remaining []*clientConn
	for id, c := range d.clients {
		if !c.closed {
			if c != shutdownConn {
				c.send(detachedNotification{Type: "detached", Reason: "shutdown"})
			}
			c.closed = true
			remaining = append(remaining, c)
		}
		delete(d.clients, id)
	}
	d.mu.Unlock()
	for _, c := range remaining {
		if c.close != nil {
			c.close()
		}
	}

	drained := make(chan struct{})
	go func() { h.wg.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(2 * time.Second):
		d.cancel()
		<-drained
	}
	d.cancel()
	return nil
}

func (h *Hub) handleJoin(c *clientConn, f inputFrame) error {
	d := h.d
	fail := func(p *protocolError) error {
		c.send(replyError(f.request.ID, p))
		return errors.New(p.Message)
	}
	if f.problem != nil && f.problem.Code == "invalid_frame" {
		return fail(f.problem)
	}
	var p struct {
		Version     *int           `json:"version"`
		Config      *startupConfig `json:"config,omitempty"`
		ClientKind  string         `json:"client_kind,omitempty"`
		ClientLabel string         `json:"client_label,omitempty"`
	}
	if f.problem != nil || f.request.Method != "hello" || params(f.request.Params, &p) != nil || p.Version == nil {
		return fail(problem("handshake_required", "The first request must be hello with a protocol version."))
	}
	if *p.Version != version {
		return fail(&protocolError{
			Code:              "unsupported_version",
			Message:           fmt.Sprintf("Protocol version %d is not supported; use version %d.", *p.Version, version),
			SupportedVersions: []int{version},
		})
	}
	c.kind = p.ClientKind
	c.label = p.ClientLabel

	// Register c and snapshot state atomically under d.mu so every frame
	// published after hello advances exactly this snapshot. The snapshot is
	// taken first: it can push runtime_changed to peers, which c must not
	// receive before its hello reply.
	d.mu.Lock()
	res := d.helloResult()
	res.State.RuntimeUpdates = c.kind == "tui"
	d.nextClient++
	c.id = fmt.Sprintf("c%d", d.nextClient)
	d.clients[c.id] = c
	clients := d.clientInfosLocked()
	res.ClientID, res.Clients, res.State.Clients = c.id, clients, clients
	ok := c.send(replyResult(f.request.ID, res))
	if !ok {
		c.closed = true
		delete(d.clients, c.id)
		d.mu.Unlock()
		return errors.New("client output closed during hello")
	}
	for id, peer := range d.clients {
		if id == c.id || peer.closed {
			continue
		}
		if !peer.send(clientsChangedNotification{"clients_changed", clients}) {
			peer.closed = true
			delete(d.clients, id)
			if peer.close != nil {
				go peer.close()
			}
		}
	}
	d.mu.Unlock()
	h.notifyStatus()
	return nil
}

func (h *Hub) handleLeave(c *clientConn) {
	d := h.d
	d.mu.Lock()
	removed := false
	if _, ok := d.clients[c.id]; ok {
		delete(d.clients, c.id)
		removed = true
	}
	c.closed = true
	if removed {
		d.publish(clientsChangedNotification{"clients_changed", d.clientInfosLocked()})
	}
	d.mu.Unlock()
	if removed {
		h.notifyStatus()
	}
}

func (h *Hub) serveConn(raw net.Conn) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	connCtx, cancelConn := context.WithCancel(h.d.ctx)
	defer cancelConn()

	writes, stopWrites := context.WithCancel(connCtx)
	defer stopWrites()

	var closeOnce sync.Once
	closeRaw := func() {
		closeOnce.Do(func() {
			cancelConn()
			_ = raw.Close()
		})
	}
	defer closeRaw()

	out := &outputQueue{
		ctx:    writes,
		frames: make(chan []byte, maxOutputFrames),
		abort: func() {
			stopWrites()
			closeRaw()
		},
	}

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		out.write(raw, writeTimeout)
	}()

	// gracefulClose seals the output queue so any already-enqueued reply or
	// detached notification flushes to the socket, while unblocking readRequest
	// immediately via SetReadDeadline.
	gracefulClose := func() {
		out.seal()
		_ = raw.SetReadDeadline(time.Now())
	}

	cc := &clientConn{
		send:  out.send,
		close: gracefulClose,
	}

	reader := bufio.NewReader(raw)
	firstReq, firstProblem, firstErr := readRequest(reader, 0)
	if firstErr != nil {
		out.seal()
		<-writerDone
		return
	}
	firstFrame := inputFrame{request: firstReq, problem: firstProblem, err: firstErr}
	ready := make(chan error, 1)
	select {
	case h.events <- hubEvent{kind: hubJoin, conn: cc, frame: firstFrame, ready: ready}:
	case <-connCtx.Done():
		out.seal()
		<-writerDone
		return
	}
	select {
	case err := <-ready:
		if err != nil {
			out.seal()
			<-writerDone
			return
		}
	case <-connCtx.Done():
		out.seal()
		<-writerDone
		return
	}

	lastID := firstReq.ID
requests:
	for connCtx.Err() == nil {
		req, prob, err := readRequest(reader, lastID)
		if err != nil {
			break
		}
		if req.ID != 0 {
			lastID = req.ID
		}
		frame := inputFrame{request: req, problem: prob}
		select {
		case h.events <- hubEvent{kind: hubFrame, conn: cc, frame: frame}:
		case <-connCtx.Done():
			break requests
		}
		if (prob != nil && prob.Fatal) ||
			(prob == nil && req.Method == "detach" && params(req.Params, &struct{}{}) == nil) {
			break
		}
		if prob == nil && req.Method == "shutdown" && params(req.Params, &struct{}{}) == nil {
			// Wait for Serve to reply to shutdown and seal our output queue
			// before exiting and sealing it ourselves.
			for connCtx.Err() == nil {
				if _, _, err := readRequest(reader, lastID); err != nil {
					break
				}
			}
			break
		}
	}

	select {
	case h.events <- hubEvent{kind: hubLeave, conn: cc}:
	case <-h.d.ctx.Done():
	}
	out.seal()
	<-writerDone
	if err := raw.Close(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		_ = err
	}
}
