package rpc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/guest"
	"github.com/cheetahbyte/axon/internal/mcp"
)

const version = 1

type sessionRuntime struct {
	*app.Session
	run          func(context.Context, core.QueuedMessage) error // a prompt or promoted input; a seam for tests
	continuation func(context.Context) error
	check        func(context.Context) error
	compact      func(context.Context, string) error
	close        func(context.Context, string)
	next         func(bool, ...string) app.Action
	runEnded     func(error)
	subagentWoke func()
	aside        func(context.Context, string) (string, core.Usage, error) // a side question; a seam for tests
}

type openSession func(context.Context, app.Options) (*sessionRuntime, error)

func startSession(ctx context.Context, options app.Options) (*sessionRuntime, error) {
	options.Defer = true
	options.SnapshotContextWindow = true
	s, err := app.Open(options)
	if err != nil {
		return nil, err
	}
	rt := &sessionRuntime{Session: s, close: s.Close}
	if ctx.Err() != nil {
		return rt, ctx.Err()
	}
	s.Prepare()
	if ctx.Err() != nil {
		return rt, ctx.Err()
	}
	source := "startup"
	if options.Resume != "" {
		source = "resume"
	}
	s.Start(ctx, source)
	rt.run, rt.aside = s.Agent.RunQueued, s.Agent.Aside
	rt.continuation, rt.check, rt.compact = s.Agent.Continue, s.Agent.FinishPending, s.Compact
	rt.next, rt.runEnded, rt.subagentWoke = s.Scheduler.Decide, s.Scheduler.RunEnded, s.Scheduler.SubagentWoke
	return rt, ctx.Err()
}

type clientConn struct {
	id     string
	kind   string
	label  string
	send   func(interface{}) bool
	close  func() // closes the client's transport; nil in single-client stdio mode
	edges  historyEdges
	closed bool
}

type queuedRef struct {
	clientID string
	reqID    int64
}

type operation struct {
	id     string
	kind   string
	ctx    context.Context
	cancel context.CancelFunc
	abort  context.CancelFunc // cancel with core.ErrAborted, an explicit abort
	done   chan error
	// requestID started the operation (in clientID's request-ID space); input is
	// the reservation of the input it is running, released at settlement in case
	// the run never started.
	clientID  string
	requestID int64
	// queuedID is the internal monotonic ID used for core.QueuedMessage.RequestID
	// when the operation starts a prompt.
	queuedID int64
	input    core.Reservation
	// For requests that return a result only when the operation settles.
	onSettled func(*protocolError)
}

type driver struct {
	ctx    context.Context
	cancel context.CancelFunc
	send   func(interface{}) bool
	sess   *sessionRuntime
	jobs   chan struct{}
	child  chan struct{}
	nextOp uint64

	// Hub only. wakeRuntime asks the dispatcher to push runtime_changed after
	// a change no other wake reports; mcpStale marks the MCP counts for a
	// recount, which only the dispatcher does.
	wakeRuntime  chan struct{}
	mcpStale     atomic.Bool
	mcpEnabled   int
	mcpConnected int

	// multi is true when serving multiple clients via Hub; false for legacy
	// single-client stdio Serve (preserving exact disconnect-aborts semantics).
	multi   bool
	current *clientConn // client whose request is being dispatched (dispatcher goroutine only)
	onState func()      // called outside mu when clients or running state change (multi only)

	// Serialize wire publication with the state visible to concurrent sinks and Ask.
	mu               sync.Mutex
	outputBad        bool
	clients          map[string]*clientConn
	nextClient       uint64
	nextQueuedID     int64
	queuedMeta       map[int64]queuedRef // internal queued ID -> originating (clientID, reqID)
	active           *operation
	live             liveReply          // the active operation's reply in progress
	pending          map[int64]struct{} // internal queued IDs awaiting delivery
	questions        map[string]*question
	questionReceipts map[string]questionReceipt
	tracking         *settlement // latest prompt, until its scheduler barrier
	settled          *settlement // immutable once published
	nextQ            uint64
	previews         map[string]*previewReq
	nextP            uint64
	edges            historyEdges                  // single-client history_page cursors
	host             *hostPrompt                   // nil outside host mode; touched by the dispatcher only
	calls            map[string]*clientCall        // outstanding client tool calls
	toolset          atomic.Pointer[clientToolset] // set_tools; read before each model request
	mcp              *mcp.Tool                     // set_mcp_servers; host mode only
	guest            *guest.Client                 // config.guest; host mode only
	aside            *asideCall                    // the side question waiting for its answer
	nextAside        uint64                        // numbers aside ids
	asides           sync.WaitGroup                // side question goroutines, cancelled ones included
	lastRuntime      *runtimeState                 // hub only: the last runtime_changed sent
}

type operationStarted struct {
	Type        string `json:"type"`
	OperationID string `json:"operation_id"`
	Kind        string `json:"kind"`
	RequestID   *int64 `json:"request_id"`
}

type settlement struct {
	OperationID      string         `json:"operation_id"`
	Key              *string        `json:"key,omitempty"`
	FinalOperationID string         `json:"final_operation_id"`
	Outcome          string         `json:"outcome"`
	Error            *protocolError `json:"error,omitempty"`
	AssistantOffset  int64          `json:"assistant_offset,omitempty"`
}

type operationFinished struct {
	Settled               *settlement    `json:"settled,omitempty"`
	Type                  string         `json:"type"`
	OperationID           string         `json:"operation_id"`
	Outcome               string         `json:"outcome"`
	Error                 *protocolError `json:"error"`
	UndeliveredRequestIDs []int64        `json:"undelivered_request_ids"`
}

func problem(code, message string) *protocolError {
	return &protocolError{Code: code, Message: message}
}

func (d *driver) publish(frame interface{}) bool {
	if !d.multi {
		if !d.outputBad && !d.send(frame) {
			d.outputBad = true
			d.cancel()
		}
		return !d.outputBad
	}
	for id, c := range d.clients {
		if c.closed {
			continue
		}
		if !c.send(frame) {
			c.closed = true
			delete(d.clients, id)
			if c.close != nil {
				go c.close()
			}
		}
	}
	return true
}

// publishPerClient sends a client-tailored frame to each attached client.
// Must be called with d.mu held.
func (d *driver) publishPerClient(build func(clientID string) interface{}) bool {
	if !d.multi {
		return d.publish(build(""))
	}
	for id, c := range d.clients {
		if c.closed {
			continue
		}
		if !c.send(build(id)) {
			c.closed = true
			delete(d.clients, id)
			if c.close != nil {
				go c.close()
			}
		}
	}
	return true
}

func (d *driver) sendToLocked(c *clientConn, frame interface{}) bool {
	if !d.multi || c == nil {
		return d.publish(frame)
	}
	if c.closed {
		return false
	}
	if !c.send(frame) {
		c.closed = true
		delete(d.clients, c.id)
		if c.close != nil {
			go c.close()
		}
		return false
	}
	return true
}

func (d *driver) currentClientID() string {
	if d.current != nil {
		return d.current.id
	}
	return ""
}

func (d *driver) currentEdges() *historyEdges {
	if d.current != nil {
		return &d.current.edges
	}
	return &d.edges
}

// allocQueuedID allocates a unique internal ID for core.QueuedMessage.RequestID
// so concurrent clients with overlapping per-connection request IDs never collide.
func (d *driver) allocQueuedID(reqID int64) int64 {
	if !d.multi {
		return reqID
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.nextQueuedID++
	qid := d.nextQueuedID
	if d.queuedMeta == nil {
		d.queuedMeta = make(map[int64]queuedRef)
	}
	d.queuedMeta[qid] = queuedRef{clientID: d.currentClientID(), reqID: reqID}
	return qid
}

func (d *driver) clientInfosLocked() []ClientInfo {
	if !d.multi {
		return nil
	}
	out := make([]ClientInfo, 0, len(d.clients))
	for _, c := range d.clients {
		if !c.closed {
			out = append(out, ClientInfo{ID: c.id, Kind: c.kind, Label: c.label})
		}
	}
	slices.SortFunc(out, func(a, b ClientInfo) int {
		if len(a.ID) != len(b.ID) {
			return len(a.ID) - len(b.ID)
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

func (d *driver) reply(id int64, result interface{}, err *protocolError) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.replyLocked(id, result, err)
}

func (d *driver) replyLocked(id int64, result interface{}, err *protocolError) bool {
	if err != nil {
		return d.sendToLocked(d.current, replyError(id, err))
	}
	return d.sendToLocked(d.current, replyResult(id, result))
}

type sinkFunc func(core.Event)

func (f sinkFunc) Emit(e core.Event) { f(e) }

func (d *driver) emit(subagentID string, e core.Event) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.multi && d.outputBad {
		return
	}
	var opID string
	var qid int64
	var ref queuedRef
	var followUp bool
	if subagentID == "" && d.active != nil {
		opID = d.active.id
		d.live.fold(e)
		// Refresh once per model step, never for individual streamed tokens.
		if d.multi && e.Kind == core.EvAssistant {
			wake(d.wakeRuntime)
		}
		if e.Kind == core.EvAssistant && d.tracking != nil {
			d.tracking.AssistantOffset = e.Offset
		}
		if e.Kind == core.EvDelivered && e.Queued != nil {
			qid = e.Queued.RequestID
			if d.active.kind == "prompt" && qid == d.active.queuedID {
				e.Kind = evCommitted
			}
			followUp = e.Queued.FollowUp || e.Queued.PromotedFollowUp
			delete(d.pending, qid)
			if d.multi {
				ref = d.queuedMeta[qid]
				delete(d.queuedMeta, qid)
			} else {
				ref = queuedRef{reqID: qid}
			}
		}
	}
	if qid != 0 && d.multi {
		d.publishPerClient(func(clientID string) interface{} {
			var reqID int64
			if clientID == ref.clientID {
				reqID = ref.reqID
			}
			return eventFrame(e, opID, subagentID, reqID, followUp)
		})
		return
	}
	d.publish(eventFrame(e, opID, subagentID, ref.reqID, followUp))
}

func wake(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func drive(ctx context.Context, in <-chan inputFrame, send func(interface{}) bool, options app.Options) error {
	return driveSession(ctx, in, send, options, startSession)
}

func driveSession(ctx context.Context, in <-chan inputFrame, send func(interface{}) bool, options app.Options, open openSession) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d := &driver{
		ctx: ctx, cancel: cancel, send: send,
		jobs: make(chan struct{}, 1), child: make(chan struct{}, 1),
		pending: make(map[int64]struct{}), questions: make(map[string]*question),
		previews: make(map[string]*previewReq),
	}
	var first inputFrame
	select {
	case <-ctx.Done():
		return ctx.Err()
	case f, ok := <-in:
		if !ok {
			return nil
		}
		first = f
	}
	if first.err != nil {
		return inputError(first.err)
	}
	if err := d.handshake(first, &open); err != nil {
		return err
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}
	shutdownID, retErr := d.serve(in, first.request.ID, options, open)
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
	if d.sess != nil {
		d.sess.close(context.WithoutCancel(ctx), "other")
	}
	if d.guest != nil {
		d.guest.Close()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if shutdownID != 0 && !d.reply(shutdownID, struct{}{}, nil) {
		return ctx.Err()
	}
	return retErr
}

func inputError(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (d *driver) handshake(f inputFrame, open *openSession) error {
	fail := func(p *protocolError) error {
		if !d.reply(f.request.ID, nil, p) {
			return d.ctx.Err()
		}
		return errors.New(p.Message)
	}
	if f.problem != nil && f.problem.Code == "invalid_frame" {
		return fail(f.problem)
	}
	var p struct {
		Version *int           `json:"version"`
		Config  *startupConfig `json:"config,omitempty"`
	}
	if f.problem != nil || f.request.Method != "hello" || params(f.request.Params, &p) != nil || p.Version == nil {
		return fail(problem("handshake_required", "The first request must be hello with a protocol version."))
	}
	if *p.Version != version {
		return fail(&protocolError{
			Code: "unsupported_version", Message: fmt.Sprintf("Protocol version %d is not supported; use version %d.", *p.Version, version),
			SupportedVersions: []int{version},
		})
	}
	if p.Config != nil {
		d.host = p.Config.Host
		if g := p.Config.Guest; g != nil && d.host != nil && len(g.Command) > 0 {
			d.guest = guest.New(g.Command)
		}
		next := *open
		*open = func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
			if err := p.Config.apply(ctx, &o); err != nil {
				return nil, err
			}
			return next(ctx, o)
		}
	}
	return nil
}

func (d *driver) serve(in <-chan inputFrame, helloID int64, options app.Options, open openSession) (int64, error) {
	if err := d.start(in, helloID, options, open); err != nil {
		return 0, inputError(err)
	}
	for d.ctx.Err() == nil {
		var done <-chan error
		if d.active != nil {
			done = d.active.done
		}
		select {
		case <-d.ctx.Done():
		case f, ok := <-in:
			if !ok || f.err != nil {
				return 0, inputError(f.err)
			}
			if d.ctx.Err() != nil {
				return 0, d.ctx.Err()
			}
			shutdown, err := d.dispatch(f)
			if err != nil {
				return 0, err
			}
			if shutdown {
				return f.request.ID, nil
			}
		case err := <-done:
			d.settle(err, true)
		case <-d.child:
			d.sess.subagentWoke()
			d.schedule()
		case <-d.jobs:
			d.schedule()
		}
	}
	return 0, d.ctx.Err()
}

func (d *driver) start(in <-chan inputFrame, helloID int64, options app.Options, open openSession) error {
	options.Sink = sinkFunc(func(e core.Event) { d.emit("", e) })
	options.SubagentEvent = d.emit
	options.User = d
	options.HostTools = d.hostTools
	if d.host != nil {
		options.HostMCP = d.sessionMCP()
	}
	options.OnJobExit = func() { wake(d.jobs) }
	options.OnSubagent = func() { wake(d.child) }
	ctx, cancel := context.WithCancel(d.ctx)
	defer cancel()
	type started struct {
		sess *sessionRuntime
		err  error
	}
	ready := make(chan started, 1)
	go func() {
		s, err := open(ctx, options)
		ready <- started{s, err}
	}()
	var result started
	select {
	case <-d.ctx.Done():
		cancel()
		d.sess = (<-ready).sess
		return d.ctx.Err()
	case f, ok := <-in:
		cancel()
		d.sess = (<-ready).sess
		switch {
		case !ok:
			return io.EOF
		case f.err != nil:
			return f.err
		case f.problem != nil && f.problem.Fatal:
			d.reply(f.request.ID, nil, f.problem)
			return errors.New(f.problem.Message)
		default:
			err := problem("handshake_required", "Wait for the hello reply before sending another request.")
			d.reply(f.request.ID, nil, err)
			return errors.New(err.Message)
		}
	case result = <-ready:
	}
	d.sess = result.sess
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	if result.err != nil {
		d.reply(helloID, nil, problem("startup_failed", result.err.Error()))
		return fmt.Errorf("RPC startup: %w", result.err)
	}
	d.reply(helloID, d.helloResult(), nil)
	return nil
}

func (d *driver) schedule() {
	if d.active != nil || d.ctx.Err() != nil {
		return
	}
	d.apply(d.sess.next(true, "background", "subagent"))
}

func (d *driver) apply(action app.Action) {
	switch action {
	case app.ActDone:
		d.mu.Lock()
		d.completeSubmission()
		d.mu.Unlock()
	case app.ActContinue:
		d.launch("continuation", 0, d.sess.continuation, nil)
	case app.ActGate:
		d.launch("check", 0, d.sess.check, nil)
	case app.ActNone, app.ActWait:
		// ActNone and ActWait need no driver work.
	}
}

// completeSubmission publishes only a decision already made by the scheduler.
// The caller holds mu and no root operation remains active.
func (d *driver) completeSubmission() {
	if d.tracking != nil && len(d.questions) == 0 {
		d.settled, d.tracking = d.tracking, nil
	}
}

func (d *driver) launch(kind string, id int64, run func(context.Context) error, notices []string) *operation {
	return d.launchWithQueued(kind, id, id, run, notices)
}

func (d *driver) launchWithQueued(kind string, id, queuedID int64, run func(context.Context) error, notices []string) *operation {
	d.nextOp++
	ctx, cancelCause := context.WithCancelCause(d.ctx)
	cancel := func() { cancelCause(nil) }
	abort := func() { cancelCause(core.ErrAborted) }
	originClient := d.currentClientID()
	op := &operation{id: fmt.Sprintf("op%d", d.nextOp), kind: kind, ctx: ctx, cancel: cancel, abort: abort, done: make(chan error, 1), clientID: originClient, requestID: id, queuedID: queuedID}
	if d.multi {
		d.watchProvider(op)
	}
	d.mu.Lock()
	d.active = op
	if kind == "prompt" {
		d.tracking, d.settled = &settlement{OperationID: op.id}, nil
	}
	d.live.clear()
	if id != 0 {
		d.replyLocked(id, operationResult{op.id}, nil)
	}
	if id != 0 && d.multi {
		d.publishPerClient(func(clientID string) interface{} {
			var reqID int64
			if clientID == originClient {
				reqID = id
			}
			return operationStarted{"operation_started", op.id, kind, optionalID(reqID)}
		})
	} else {
		d.publish(operationStarted{"operation_started", op.id, kind, optionalID(id)})
	}
	for _, text := range notices {
		d.publish(eventFrame(core.Event{Kind: core.EvNotice, Text: text}, op.id, "", 0, false))
	}
	d.mu.Unlock()
	if d.onState != nil {
		d.onState()
	}
	go work(op, run)
	return op
}

func work(op *operation, run func(context.Context) error) {
	if err := op.ctx.Err(); err != nil {
		op.done <- err
		return
	}
	op.done <- run(op.ctx)
}

func (d *driver) settle(err error, allowSchedule bool) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	op := d.active
	if ctxErr := op.ctx.Err(); ctxErr != nil {
		err = ctxErr
	}
	if op.input != nil {
		op.input.Cancel()
		op.input = nil
	}
	if op.kind != "compact" {
		d.sess.runEnded(err)
	}
	if op.acceptsInput() {
		queued := d.sess.Agent.TakeQueued()
		if allowSchedule && err == nil && len(queued) != 0 {
			queued, err = d.commitClients(queued)
		}
		if allowSchedule && err == nil && len(queued) != 0 {
			for _, msg := range queued[1:] {
				d.sess.Agent.Enqueue(msg)
			}
			op.input = queued[0].Reservation
			go work(op, func(ctx context.Context) error { return d.sess.run(ctx, queued[0]) })
			return
		}
		cancelInputs(queued)
	}
	op.cancel()
	opErr := eventError(err)
	if err != nil {
		// Wakes already observed by a failed operation cannot retry that same work.
		select {
		case <-d.child:
			d.sess.subagentWoke()
		default:
		}
		select {
		case <-d.jobs:
		default:
		}
	}
	action := app.ActNone
	if allowSchedule && d.ctx.Err() == nil && (err == nil || d.tracking != nil) {
		action = d.sess.next(err == nil, "background", "subagent")
	}
	d.finish(op.id, opErr, action)
	if op.onSettled != nil {
		op.onSettled(opErr)
	}
	if err == nil && action != app.ActDone {
		d.apply(action)
	}
}

func (op *operation) acceptsInput() bool {
	return op.kind == "prompt" || op.kind == "continuation"
}

func (d *driver) finish(id string, err *protocolError, action app.Action) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	outcome := "completed"
	if err != nil {
		outcome = "failed"
		if err.Code == "cancelled" {
			outcome = "aborted"
		}
	}
	d.mu.Lock()
	var perClient map[string][]int64
	var ids []int64
	if d.multi {
		perClient = make(map[string][]int64)
		for qid := range d.pending {
			if ref, ok := d.queuedMeta[qid]; ok {
				perClient[ref.clientID] = append(perClient[ref.clientID], ref.reqID)
				delete(d.queuedMeta, qid)
			}
		}
		for cid := range perClient {
			slices.Sort(perClient[cid])
		}
	} else {
		ids = make([]int64, 0, len(d.pending))
		for pid := range d.pending {
			ids = append(ids, pid)
		}
		slices.Sort(ids)
	}
	clear(d.pending)
	if d.multi && d.active != nil && d.active.queuedID != 0 {
		delete(d.queuedMeta, d.active.queuedID)
	}
	d.active = nil
	d.live.clear()
	var result *settlement
	if job := d.tracking; job != nil {
		job.FinalOperationID = id
		if job.Error == nil {
			job.Outcome, job.Error = outcome, err
		}
		if action == app.ActDone {
			d.completeSubmission()
			result = d.settled
		}
	}
	if d.multi {
		d.publishPerClient(func(clientID string) interface{} {
			cids := perClient[clientID]
			if cids == nil {
				cids = []int64{}
			}
			return operationFinished{result, "operation_finished", id, outcome, err, cids}
		})
	} else {
		d.publish(operationFinished{result, "operation_finished", id, outcome, err, ids})
	}
	d.mu.Unlock()
	if d.onState != nil {
		d.onState()
	}
}
