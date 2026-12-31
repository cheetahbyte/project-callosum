package hosted

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// run is one run the host owns, from the reservation of its request ID
// until it is evicted.
type run struct {
	receiptKey string
	requestSum [sha256.Size]byte
	assistant  string // whose main chat turn it is, or ""
	cancel     context.CancelFunc
	began      time.Time

	// ready is closed once a start request for this run can be answered:
	// the run started, or it was refused.
	ready     chan struct{}
	readyOnce sync.Once

	pendingDiagnostics []*wire.Diagnostic // pre-start notices, guarded by mu
	mu                 sync.Mutex
	log                eventLog
	changed            chan struct{} // closed and replaced whenever log changes
	stopping           bool          // cancellation was accepted
	started            bool          // a started event was accepted
	finished           bool          // terminal result or refusal accepted
	refusal            *refusal      // set when no run started; the start request's answer
}

// refusal is the error response for a start request whose run never started.
type refusal struct {
	status       int
	code         wire.ErrorCode
	message      string
	localCode    wire.ErrorCode
	localMessage string
	// duplicate, when set, is the run the work history accepted the
	// request ID for; the start request is answered with that run.
	duplicate string
}

var (
	refusedInternal = &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not start the run"}
	refusedConflict = &refusal{status: http.StatusConflict, code: wire.CodeRequestConflict, message: "the request ID was already used with different run input"}
	refusedBusy     = &refusal{status: http.StatusTooManyRequests, code: wire.CodeBusy, message: "another agent run or background job is using the workspace; retry later"}
)

// genericFailure ends a run whose RunFunc broke its contract.
var genericFailure = wire.Failure{Category: string(inference.FailProvider), Message: "the run failed unexpectedly"}

// refusedStart is the answer to a start whose RunFunc returned err before
// the run started. Only safe text reaches a client.
func refusedStart(err error) *refusal {
	if errors.Is(err, runtime.ErrRequestReused) {
		return refusedConflict
	}
	if re, ok := errors.AsType[*runtime.RefusalError](err); ok {
		switch {
		case re.Reason == runtime.RefusedDuplicate && re.RunID != "":
			return &refusal{duplicate: re.RunID}
		case re.Reason == runtime.RefusedFollowUpOptions:
			return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: "incompatible follow-up options", localMessage: fmt.Sprintf(`conversation %s is working in run %s, so this message is a follow-up, which is text-only and retains nothing: drop the limit, --retain-context, --skill and --mcp-server flags, or change the work with: callosum steer %s "message"; nothing was sent`, re.Conversation, re.RunID, re.RunID)}
		case re.Reason == runtime.RefusedQueuePending:
			return &refusal{status: http.StatusConflict, code: wire.CodeConversationBusy, message: "messages are queued for the conversation; queue this one or send the held one now; nothing was started"}
		case re.Reason == runtime.RefusedConversationLive:
			return &refusal{status: http.StatusConflict, code: wire.CodeConversationBusy, localMessage: "the conversation is still working in run " + re.RunID + "; wait for it to finish; nothing was sent",
				message: "the conversation is still working in run " + re.RunID + "; steer that run or start again once it ended; nothing was started"}
		}
		if re.Reason == runtime.RefusedSkill {
			// Its detail can hold a path of this machine.
			return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest,
				localMessage: "the host has no usable skill " + strconv.Quote(re.Skill) + "; use: callosum skills; nothing was sent",
				message:      "the host has no usable skill " + strconv.Quote(re.Skill) + "; nothing was started or sent"}
		}
		return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: "the run was refused (" + string(re.Reason) + "); nothing was sent", localMessage: localRefusalMessage(re)}
	}
	switch {
	case errors.Is(err, runtime.ErrConversationNotFound):
		return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: "the run could not be started", localMessage: "no conversation with that ID; nothing was sent"}
	case errors.Is(err, runtime.ErrStaleRevision):
		return &refusal{status: http.StatusConflict, code: wire.CodeStaleRevision, message: "the conversation advanced; refresh before continuing; nothing was started"}
	case errors.Is(err, runtime.ErrConversationActive):
		return &refusal{status: http.StatusConflict, code: wire.CodeConversationBusy, message: "the conversation is still working; steer it or retry after it ends"}
	case errors.Is(err, runtime.ErrNotResponsible):
		return &refusal{status: http.StatusConflict, code: wire.CodeNotResponsible, message: "take over the idle conversation before asking this agent to continue it"}
	case errors.Is(err, runtime.ErrAssistantNotFound), errors.Is(err, runtime.ErrAssistantArchived):
		return refusedAssistant
	case errors.Is(err, runtime.ErrRequestReused), errors.Is(err, runtime.ErrWorkReused):
		return refusedConflict
	case errors.Is(err, runtime.ErrWorkspaceBusy):
		return refusedBusy
	}
	return refusedInput(err)
}

func refusedInput(err error) *refusal {
	msg := "the run could not be started"
	if ie, ok := errors.AsType[*inference.InputError](err); ok && ie.Message != "" {
		if ie.Field == "mcp" {
			return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, localCode: wire.CodeInvalidConfiguration, message: "invalid MCP configuration", localMessage: ie.Message}
		}
		if ie.Field == "settings" {
			return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, localCode: wire.CodeInvalidConfiguration, message: "the host configuration is invalid", localMessage: "invalid configuration file or saved Soma connection; check config.toml and .callosum/config.toml or reconnect Soma; nothing was sent"}
		}
		msg = ie.Message
	}
	return &refusal{status: http.StatusBadRequest, code: wire.CodeInvalidRequest, message: msg}
}

func (r *run) markReady() { r.readyOnce.Do(func() { close(r.ready) }) }

// notifyLocked wakes every observer waiting for a change. r.mu is held.
func (r *run) notifyLocked() {
	close(r.changed)
	r.changed = make(chan struct{})
}

// stop marks a live run as stopping. The caller cancels if it returns true.
func (r *run) stop() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.log.status == wire.StatusEnded {
		return false
	}
	r.stopping = true
	if r.started && r.log.status == wire.StatusActive {
		r.log.status = wire.StatusStopping
		r.notifyLocked()
	}
	return true
}

// beginLocked accepts the run's start. r.mu is held.
func (r *run) beginLocked(info inference.RunInfo) {
	r.started = true
	r.log.runID, r.log.upstream, r.log.model = info.RunID, info.Upstream, info.Model
	if r.stopping {
		r.log.status = wire.StatusStopping
	}
	r.log.append(wire.Event{Kind: wire.EventStarted})
	for _, d := range r.pendingDiagnostics {
		r.log.append(wire.Event{Kind: wire.EventDiagnostic, Diagnostic: d})
	}
	r.pendingDiagnostics = nil
	r.notifyLocked()
}

func (r *run) snapshot() wire.Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.log.snapshot()
}

// reserve admits a new run for the request ID, or reports the existing
// run for it. assistant is whose main chat the run is a turn of, if any. It returns a refusal when the host cannot admit one. cancel
// cancels the new run's context.
func (h *Host) reserve(key string, sum [sha256.Size]byte, assistant string, cancel context.CancelFunc) (r *run, existing bool, ref *refusal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.shutting {
		return nil, false, &refusal{status: http.StatusServiceUnavailable, code: wire.CodeShuttingDown, message: "the host is shutting down"}
	}
	if r = h.requests[key]; r != nil {
		if r.requestSum != sum {
			return nil, false, refusedConflict
		}
		return r, true, nil
	}
	if h.active >= h.opts.MaxActive {
		return nil, false, &refusal{status: http.StatusTooManyRequests, code: wire.CodeBusy, message: "too many active runs; retry later"}
	}
	r = &run{
		receiptKey: key,
		requestSum: sum,
		assistant:  assistant,
		cancel:     cancel,
		began:      time.Now(),
		ready:      make(chan struct{}),
		log:        newEventLog(h.opts.RetainEvents, h.opts.RetainBytes),
		changed:    make(chan struct{}),
	}
	h.requests[key] = r
	h.active++
	h.working++
	h.wg.Add(1)
	return r, false, nil
}

// execute performs r on its own goroutine. ctx is the run's context.
func (h *Host) execute(ctx context.Context, r *run, start wire.StartRequest, target agentTarget) {
	defer h.wg.Done()
	defer h.endWork()
	defer r.cancel()
	fn := h.opts.Run
	if h.opts.Runtime != nil {
		fn = h.durable(r, start, target)
	}
	_, _ = h.perform(ctx, r, fn, start.Prompt) // the run reports how it ended
}

func (h *Host) perform(ctx context.Context, r *run, fn RunFunc, prompt string) (panicked bool, err error) {
	res, panicked, err := callRun(ctx, fn, prompt, func(ev inference.Event) { h.observe(r, ev) })
	h.finish(r, res, panicked, err)
	return panicked, err
}

// durable returns the RunFunc of r on a durable host: an agent run of the
// runtime under the start's request ID, continuing the conversation, if set, as
// its next turn only. The runtime's started event carries the run ID it
// records, so host and history name the run alike. Only the root run's
// progress is forwarded; the accepted turn supplies its conversation.
func (h *Host) durable(r *run, start wire.StartRequest, target agentTarget) RunFunc {
	rt := h.opts.Runtime
	req := runtime.Request{RequestID: start.RequestID, Conversation: start.ConversationID,
		NextTurn: start.ConversationID != "", ExpectedRunID: start.ExpectedRunID,
		Name: start.Name, Machine: start.Machine, Placement: runtime.SessionPlacement{Worktree: start.Worktree, Revision: start.Revision, Branch: start.Branch},
		Skills: start.Skills, Retain: start.Retain, MaxContextBytes: start.MaxContextBytes, MCPServerFile: start.MCPServerFile,
		AskDuring: start.AskDuring, FollowUpDuring: start.FollowUpDuring, HandoffOf: start.HandoffOf, Questions: start.Questions,
		Model: inference.Config{Upstream: start.Upstream, Model: start.Model, Effort: start.Effort, Budget: inference.Budget{MaxRequests: start.MaxRequests, MaxCalls: start.MaxCalls}}}
	if start.NextTurn != nil {
		req.NextTurn = *start.NextTurn
	}
	if start.Skill != "" {
		req.Skills = []string{start.Skill}
	}
	req.Attachments = start.Attachments
	if target.files != nil {
		req.Attachments = target.files.paths
	}
	return func(ctx context.Context, prompt string, obs inference.Observer) (inference.Result, error) {
		req.Prompt = prompt
		ordinaryLocal := requestid.Key(ctx, start.RequestID) == start.RequestID && target.project == "" && target.assistant == ""
		req.Model.Activity = ordinaryLocal || target.localChat
		observe := h.durableObserver(r, target, ordinaryLocal, obs)
		if target.localChat {
			var cleanup func()
			observe, cleanup = h.withCommands(observe)
			defer cleanup()
		}
		if target.queued != nil {
			return rt.RunQueuedMessage(ctx, *target.queued, observe)
		}
		if target.projectChat {
			_, result, err := rt.ProjectAgentChat(ctx, target.project, target.assistant, prompt, runtime.AgentRunOptions{ID: start.RequestID, Model: req.Model, Skill: start.Skill, Attachments: req.Attachments, Questions: target.questions, Observe: observe})
			return result, err
		}
		if target.project != "" {
			_, result, err := rt.AgentTurn(ctx, target.project, target.assistant, req.Conversation, prompt, runtime.AgentRunOptions{
				ID: req.RequestID, Model: req.Model, ExpectedRunID: req.ExpectedRunID, Observe: observe,
			})
			return result, err
		}
		if assistant := target.mainChat(); assistant != "" {
			result, err := rt.AssistantChat(ctx, assistant, prompt, runtime.AgentRunOptions{ID: req.RequestID, Model: req.Model, Skill: start.Skill, Attachments: req.Attachments, Questions: target.questions, Observe: observe})
			if _, ok := errors.AsType[*runtime.ChatWorkError](err); ok {
				err = nil // the turn completed; its project session reported the failed work
			}
			return result, err
		}
		runner, err := h.ordinaryRunner(ctx, req, ordinaryLocal)
		if err != nil {
			return inference.Result{}, err
		}
		req.ScheduleTitle = func(task func(context.Context)) {
			h.backgroundWork(func() { task(h.base) })
		}
		return runner.Run(ctx, req, observe)
	}
}

func (h *Host) durableObserver(r *run, target agentTarget, ordinaryLocal bool, obs inference.Observer) func(runtime.Event) {
	return func(ev runtime.Event) {
		if ordinaryLocal {
			if d := diagnostic(ev); d != nil {
				r.note(d)
			}
		}
		switch {
		case ev.Kind == runtime.EventAccepted && ev.Accepted != nil && ev.ParentRunID == "":
			if ordinaryLocal && ev.Accepted.Workspace == h.info.Workspace && ev.Accepted.SideOf == "" {
				h.mu.Lock()
				notices := h.startupRecovery
				h.startupRecovery = nil
				h.mu.Unlock()
				for _, d := range notices {
					r.note(d)
				}
			}
			r.mu.Lock()
			r.log.conversation = ev.Accepted.ConversationID
			if ordinaryLocal {
				r.log.workspace, r.log.ownerWorkspace, r.log.sideOf, r.log.sideKind = ev.Accepted.Workspace, h.info.Workspace, ev.Accepted.SideOf, ev.Accepted.SideKind
				r.log.handoffOf, r.log.recordBytes = ev.Accepted.HandoffOf, ev.Accepted.RecordBytes
				r.log.switchedFrom, r.log.followsRunID = ev.Accepted.SwitchedFrom, ev.Accepted.FollowsRunID
				r.log.localOnly = ev.Accepted.Workspace != h.info.Workspace || ev.Accepted.SideOf != ""
			}
			r.mu.Unlock()
		case ev.Kind == runtime.EventProgress && ev.ParentRunID == "":
			obs(ev.Progress)
		case target.mainChat() != "" && ev.Kind == runtime.EventAssistantChatSettled:
			h.finish(r, *ev.Result, false, nil)
		case target.projectChat && (ev.Kind == runtime.EventProjectSessionStarted || ev.Kind == runtime.EventProjectSessionEnded):
			r.projectSession(ev)
		default: // delegated runs and runtime notices are not part of the contract
		}
	}
}

// ordinaryRunner follows a local conversation only into a checkout that this
// host's workspace originally provisioned. The runtime validates the turn.
func (h *Host) ordinaryRunner(ctx context.Context, req runtime.Request, ordinaryLocal bool) (*runtime.Runtime, error) {
	rt := h.opts.Runtime
	if !ordinaryLocal {
		return rt, nil
	}
	conversation := req.Conversation
	if req.AskDuring != "" {
		if rec, err := rt.RunRecord(ctx, req.AskDuring); err == nil && rec.DelegatedBy == "" && rec.SideOf == "" {
			conversation = rec.ConversationID
		}
	}
	if conversation == "" {
		return rt, nil
	}
	placed, err := rt.PlacedConversation(ctx, conversation)
	if errors.Is(err, runtime.ErrConversationNotFound) {
		return rt, nil
	}
	return placed, err
}

// callRun calls fn and recovers a panic, so that a broken RunFunc cannot
// take the host down.
func callRun(ctx context.Context, fn RunFunc, prompt string, obs inference.Observer) (res inference.Result, panicked bool, err error) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	res, err = fn(ctx, prompt, obs)
	return res, false, err
}

// observe is the run's inference.Observer. It appends to the log and never
// blocks on a client.
func (h *Host) observe(r *run, ev inference.Event) {
	r.mu.Lock()
	if r.finished || r.refusal != nil {
		r.mu.Unlock()
		return
	}
	if ev.Kind == inference.EventStarted {
		if r.started {
			r.mu.Unlock()
			return
		}
		r.beginLocked(ev.Run)
		r.mu.Unlock()
		if h.register(r, ev.Run.RunID) {
			r.markReady()
		}
		return
	}
	if wev, ok := convertEvent(ev); ok && r.started {
		if wev.Tool != nil && r.log.ownerWorkspace != "" {
			wev.Tool.MCPStatus, wev.Tool.MCPTool = ev.Tool.MCPStatus, ev.Tool.MCPTool
		}
		r.log.append(wev)
		r.notifyLocked()
	}
	r.mu.Unlock()
}

// register makes a started run reachable by its ID. A missing or reused
// run ID breaks the RunFunc contract: the run is cancelled and refused.
func (h *Host) register(r *run, id string) bool {
	h.mu.Lock()
	_, taken := h.runs[id]
	if id != "" && !taken {
		h.runs[id] = r
		h.notifyListLocked()
	}
	h.mu.Unlock()
	if id == "" || taken {
		r.mu.Lock()
		r.refusal = refusedInternal
		r.mu.Unlock()
		r.cancel()
		return false
	}
	return true
}

// finish settles r once, on run return or before an assistant chat hands off work.
func (h *Host) finish(r *run, res inference.Result, panicked bool, err error) {
	r.mu.Lock()
	if r.finished {
		r.mu.Unlock()
		return
	}
	r.finished = true
	late := false // started only now, from the Result
	if r.refusal == nil && !r.started {
		switch {
		case panicked || (err == nil && res.RunID == ""):
			r.refusal = refusedInternal
		case err != nil:
			r.refusal = refusedStart(err)
		default:
			r.beginLocked(res.RunInfo)
			late = true
		}
	}
	r.mu.Unlock()
	if late {
		h.register(r, res.RunID)
	}

	r.mu.Lock()
	if r.refusal != nil {
		r.mu.Unlock()
		h.release(r)
		r.markReady()
		return
	}
	result := convertResult(res)
	if panicked || err != nil {
		result = &wire.Result{
			Outcome:         string(inference.OutcomeFailed),
			Partial:         r.log.text.Len() > 0,
			UpstreamOutcome: string(inference.UpstreamUnknown),
			ElapsedMS:       time.Since(r.began).Milliseconds(),
			Failure:         &genericFailure,
		}
		if r.log.workspace != "" && errors.Is(err, runtime.ErrStoreFailed) {
			r.log.append(wire.Event{Kind: wire.EventDiagnostic, Diagnostic: &wire.Diagnostic{Kind: "failure", Message: "the work history could not be saved; inspect history before retrying"}})
		}
	} else if res.Unstreamed != "" {
		r.log.append(wire.Event{Kind: wire.EventText, Text: res.Unstreamed})
	}
	r.log.append(wire.Event{Kind: wire.EventOutcome, Result: result})
	r.notifyLocked()
	r.mu.Unlock()

	h.retire(r)
	r.markReady()
}

// release forgets a run that never started, so its request ID can be used
// again.
func (h *Host) release(r *run) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.requests[r.receiptKey] == r {
		delete(h.requests, r.receiptKey)
	}
	h.active--
}

// retire moves an ended run to the retained ended runs, evicting the oldest
// beyond RetainRuns together with its request ID.
func (h *Host) retire(r *run) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.active--
	h.notifyListLocked()
	h.ended = append(h.ended, r)
	for len(h.ended) > h.opts.RetainRuns {
		old := h.ended[0]
		h.ended[0] = nil
		h.ended = h.ended[1:]
		id := old.snapshot().RunID
		if h.runs[id] == old {
			delete(h.runs, id)
		}
		if h.requests[old.receiptKey] == old {
			delete(h.requests, old.receiptKey)
		}
	}
}

// activeRuns returns the snapshots of the started runs that have not
// ended, oldest first.
func (h *Host) activeRuns(ctx context.Context) []wire.Snapshot {
	_, isRemote := remote.PrincipalFrom(ctx)
	h.mu.Lock()
	runs := make([]*run, 0, len(h.runs))
	for _, r := range h.runs {
		runs = append(runs, r)
	}
	h.mu.Unlock()
	slices.SortFunc(runs, func(a, b *run) int { return a.began.Compare(b.began) })
	out := []wire.Snapshot{}
	for _, r := range runs {
		if s, ok := r.visibleSnapshot(isRemote); ok && s.Status != wire.StatusEnded {
			out = append(out, s)
		}
	}
	return out
}

func (r *run) visibleSnapshot(isRemote bool) (wire.Snapshot, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if isRemote && r.log.localOnly {
		return wire.Snapshot{}, false
	}
	s := r.log.snapshot()
	if isRemote {
		s = publicSnapshot(s)
	}
	return s, true
}

func (h *Host) lookup(id string) *run {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runs[id]
}
