package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

// runDurable runs a saved turn. An agent run is the root of a delegation
// tree whose runs share its workspace; when it completes while descendants
// are still working, runDurable emits EventDraining and waits for them.
// Every return after the tree started waits for the whole tree to settle,
// so the shared workspace is closed once, after the last run of the tree.
func (rt *Runtime) runDurable(ctx context.Context, req Request, limited bool, assistantTriggerID string, emit func(Event)) (inference.Result, error) {
	prompt := req.Prompt
	eff, err := rt.loadSettings(req.Model)
	if err != nil {
		return inference.Result{}, err
	}
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return inference.Result{}, openError(req, err)
	}
	defer func() { _ = store.Close() }()
	d := admission{Request: req, limited: limited, assistantTriggerID: assistantTriggerID}
	files, err := d.readAttachments()
	if err != nil {
		return inference.Result{}, err
	}
	// Receipts match the submitted choices, not a resolution against the
	// conversation as it looks today. Look them up before checking liveness
	// or contacting the gateway. Begin checks again under its write lock.
	err = store.Duplicate(ctx, history.Binding{Workspace: workspace, Endpoint: req.Model.Endpoint},
		req.Conversation, d.historyPrompt(), d.historyOptions())
	if err != nil {
		return inference.Result{}, beginError(err, d)
	}
	kept, changed, err := savedTarget(ctx, store, workspace, rt.withAccount(ctx, eff, req), d)
	if err != nil {
		return inference.Result{}, err
	}
	d.switchModel = kept.SwitchModel
	d, err = rt.classifyAndPlace(ctx, store, workspace, d, changed)
	if err != nil {
		return inference.Result{}, err
	}
	req = d.Request
	cfg, err := rt.target(ctx, kept.Effective, req)
	if err != nil {
		return inference.Result{}, err
	}
	d.MaxContextBytes = cmp.Or(d.MaxContextBytes, inference.DefaultContextBytes(cfg.Model))
	d.effort = cfg.Effort
	binding := history.Binding{Workspace: workspace, Endpoint: cfg.Endpoint, Upstream: cfg.Upstream, Model: cfg.Model}
	ws, err := rt.openTurnWorkspace(ctx, store, binding, &d)
	if err != nil {
		return inference.Result{}, err
	}
	var call ToolCall
	cfg.ParallelWorkspaceReads = false
	if ws != nil {
		defer func() { _ = ws.Close() }()
		call = rt.wrap(ws.Call)
		cfg.ParallelWorkspaceReads = rt.opt.Seams.WrapCall == nil
	}
	if prepareErr := rt.prepareTurnContext(ctx, &d, ws, emit); prepareErr != nil {
		return inference.Result{}, prepareErr
	}
	client, err := rt.attachDurableMCP(ctx, req, ws != nil, emit)
	if err != nil {
		return inference.Result{}, err
	}
	if client != nil {
		defer client.Close()
	}
	remote, err := rt.attachComputers(req, ws != nil)
	if err != nil {
		return inference.Result{}, err
	}
	defer closeComputers(remote)
	emitSettings(kept.Effective, emit)
	policy := rt.rootPolicy(ctx, d.workspaceTools() && !req.sessionRemoteOnly)
	in := rt.turnInput(d, call, client, remote, emit)
	in.Attachments = sentAttachments(store, d.attachments)
	pending, err := rt.accept(ctx, store, binding, d, files, policy, in, emit)
	if err != nil {
		return inference.Result{}, err
	}
	defer func() { _ = pending.Close() }()
	if req.ScheduleTitle != nil && req.Name == "" && req.Conversation == "" && pending.SideOf == "" && pending.HandoffOf == "" {
		rt.scheduleTitle(req.ScheduleTitle, cfg, pending.ID, prompt)
	}
	rec := rt.newRecorder(store, pending, ws)
	in.RunID, in.Prior, in.Snapshot = pending.RunID, d.priorTurns(store, pending.Prior), pending.ContextPrefix()
	if pinned, ok := remote.(remoteComputer); ok {
		pinned.attachments = attachmentPaths(in.Attachments, in.Prior)
		in.Remote = pinned
	}
	in.Recorder, in.Inbox = rec, rec
	in.AskUser = rt.questionHandler(store, pending, req.questionRoute)
	in.RecordFeedback = rt.feedbackRecorder(store, pending.RunID)
	in.AttachFile = rt.replyFileHandler(store, workspace, pending.RunID, req)
	var tr *tree
	var root *node
	runCtx := ctx
	if policy != nil {
		var cancelRun context.CancelFunc
		runCtx, cancelRun = context.WithCancel(ctx)
		defer cancelRun()
		tr, root = rt.startTree(runCtx, cancelRun, store, cfg, emit, d.MaxContextBytes, ws, call, rec, &in)
		tr.computers = req.Computer == "" && !req.sessionLocalOnly
	}
	progress := func(e inference.Event) { emit(Event{Kind: EventProgress, RunID: pending.RunID, Progress: e}) }
	result, runErr := inference.RunDurable(runCtx, cfg, prompt, rec.observe(progress), in)
	if client != nil {
		client.Close() // the root is done even if its delegation tree drains
	}
	closeComputers(remote)
	if store.Failed() {
		// The store refuses every later write: leave every run unfinished.
		tr.shutdown()
		rec.reportUnconfirmed(emit)
		return result, ErrStoreFailed
	}
	outcome := string(result.Outcome)
	if runErr != nil {
		outcome = "failed"
	}
	tr.rootReturned(root, outcome)
	// Even an interrupted turn needs a terminal record before release.
	finish, cancel := rt.bounded(runCtx)
	defer cancel()
	if err := d.finish(finish, pending, result, outcome); err != nil {
		tr.shutdown()
		return result, fmt.Errorf("could not confirm saved response; inspect history before retrying: %w", err)
	}
	rt.hit("after-terminal")
	if tr.outlives(outcome) {
		// The root's committed outcome is final; only its descendants go on.
		final := result
		emit(Event{Kind: EventDraining, RunID: pending.RunID, Result: &final, Outstanding: tr.outstanding()})
		tr.drain(ctx, root)
	}
	return result, runErr
}

func (rt *Runtime) openTurnWorkspace(ctx context.Context, store *history.Store, binding history.Binding, d *admission) (*localtools.Workspace, error) {
	if !d.workspaceTools() {
		return nil, nil
	}
	// Try to take the writer before accepting the turn. Only a dedicated
	// project agent chat can continue as a saved turn without it.
	ws, err := rt.openWorkspace()
	if errors.Is(err, ErrWorkspaceBusy) {
		// Cleanup may only be checking the checkout: wait for that alone.
		if release, holdErr := store.HoldCheckout(ctx, binding.Workspace); holdErr == nil {
			release()
			ws, err = rt.openWorkspace()
		}
	}
	d.workspaceBusy = d.projectChatStartSession != nil && errors.Is(err, ErrWorkspaceBusy)
	if errors.Is(err, ErrWorkspace) {
		if _, retired, readErr := store.RetiredWorkspace(ctx, binding.Workspace); readErr == nil && retired {
			return nil, ErrWorkspaceRetired
		}
	}
	if err != nil && !d.workspaceBusy {
		return nil, busyError(ctx, store, binding, *d, err)
	}
	return ws, nil
}

// admission is a request with what the runtime derived for admitting it.
type admission struct {
	Request
	limited   bool                       // the client set a budget
	effort    string                     // actual reasoning effort, not the raw choice
	guidance  string                     // project guidance the run sends; set only for an agent run
	skills    []inference.Skill          // skills explicitly selected for this run
	assistant inference.AssistantContext // current profile, never stored with the turn
	// switchModel lets a handoff bind its new conversation to the model the
	// request named.
	switchModel              bool
	sideOf                   string // the live run a text-only side run is started during, or blank
	sideKind                 string // history.SideQuestion or history.SideFollowUp with sideOf
	assistantTriggerID       string
	sideChat                 bool   // a later turn of a side chat
	followUpOf               string // the conversation a follow-up was addressed to
	workspaceBusy            bool   // a dedicated chat fell back to conversation only
	attachments              []attachment.File
	machine, previousMachine string
	checkMachine             bool
}

// turnInput is what the run offers and sends besides its conversation.
func (rt *Runtime) turnInput(d admission, call ToolCall, client turnMCP, remote inference.RemoteComputer, emit func(Event)) inference.Durable {
	in := inference.Durable{
		MaxContextBytes: d.MaxContextBytes, Call: call, StartSession: d.projectChatStartSession, StartWork: d.assistantChatStartWork, ControlSession: d.assistantChatControl,
		Remote: remote, RemoteOnly: d.sessionRemoteOnly, Guidance: d.guidance, Skills: d.skills, Assistant: d.assistant,
	}
	if plan := d.continuationPlan; plan != nil {
		in.ContinueWork = func(step string) error {
			if plan.NextStep != "" || !validText(step, 4096) {
				return errors.New("request one concrete next step only")
			}
			plan.NextStep = step
			return nil
		}
	}
	if call != nil && !d.sessionRemoteOnly {
		in.SkillLibrary = rt.skillLibrary(d, emit)
	}
	if client != nil {
		in.MCP = client
	}
	return in
}

// readAttachments reads the files the request names, before anything is
// recorded, and notes what the turn sends.
func (d *admission) readAttachments() ([]attachment.Item, error) {
	files, err := attachment.Read(d.Attachments)
	if err != nil {
		return nil, &inference.InputError{Field: "attachments", Message: err.Error() + "; nothing was started or sent"}
	}
	for _, f := range files {
		d.attachments = append(d.attachments, f.File)
	}
	return files, nil
}

// prepareTurnContext resolves the turn-local instruction sources. The
// profile belongs to the interactive chat even if the workspace is busy.
func (rt *Runtime) prepareTurnContext(ctx context.Context, d *admission, ws *localtools.Workspace, emit func(Event)) error {
	if d.sessionRemoteOnly {
		ws = nil
	}
	var err error
	d.guidance = d.assignmentGuidance
	if ws != nil {
		d.guidance += projectGuidance(ws, emit)
	}
	// A dedicated project chat still has a checkout when its writer is busy.
	if ws != nil || d.workspaceBusy {
		if d.skills, err = rt.activate(d.Skills, d.assistantChatID != "", emit); err != nil {
			return err
		}
	}
	if d.assistantProfileID != "" {
		d.assistant, err = rt.activateAssistantProfile(ctx, d.assistantProfileID)
		if err == nil && d.assistantChatID != "" {
			d.assistant.AvatarGuidance, err = rt.avatarGuidance(ctx, d.assistantChatID)
			d.assistant.MainChat = true
			d.assistant.ValidateAvatar = ValidateAvatarJSON
		}
	}
	if d.workspaceBusy {
		// The tool-less inference path accepts turn-local assistant context,
		// not agent tool context. The selected skill uses the same labeling.
		d.assistant.Skills = append(d.assistant.Skills, d.skills...)
		d.skills = nil
	}
	return err
}

// workspaceTools reports whether the turn can use the checkout. Side runs
// and dedicated chat turns admitted while the writer is busy cannot.
func (d admission) workspaceTools() bool {
	return d.sideOf == "" && !d.sideChat && !d.workspaceBusy && d.projectSessionReplyTo == ""
}

// Keep the raw cross-conversation result out of history and future turns.
// This placeholder pairs the assistant answer with a non-user event in model
// context; transcript readers omit it entirely.
func (d admission) historyPrompt() string {
	if d.projectSessionReplyTo != "" {
		return "[Runtime notification, not user input: a separate project session ended.]"
	}
	return d.Prompt
}

func (d admission) historyOptions() history.Options {
	sideOf := d.sideOf
	if sideOf == "" {
		sideOf = d.AskDuring
	}
	return history.Options{
		ContinuationReport: d.continuationReport,
		Name:               d.Name, LaunchChoice: d.launchChoice, Machine: d.machine, MachineChoice: d.Machine, PreviousMachine: d.previousMachine, CheckMachine: d.checkMachine,
		Tools: d.workspaceTools() && sideOf == "", Retain: d.Retain, ClientRequest: d.RequestID, ExpectedRunID: d.ExpectedRunID,
		Attachments: d.attachments,
		ModelChoice: requestModelChoice(d.Model),
		Effort:      d.effort, SideOf: sideOf, SideKind: d.sideKind,
		HandoffOf: d.HandoffOf, HandoffModel: d.switchModel,
		AssistantTriggerID: d.assistantTriggerID, AssistantRoute: d.assistantRoute, ProjectTurnWorkID: d.projectTurnWorkID, ProjectChatWorkID: d.projectChatWorkID,
		QueuedMessageID:         d.queuedMessageID,
		ProjectAssignmentWorkID: d.projectAssignmentWorkID, ProjectSessionReplyTo: d.projectSessionReplyTo, AssistantChatID: d.assistantChatID,
	}
}

func requestModelChoice(c inference.Config) *history.ModelTarget {
	return &history.ModelTarget{Upstream: c.Upstream, Model: c.Model, Effort: c.Effort}
}

// openError explains why the history for req could not be opened.
func openError(req Request, err error) error {
	if req.Conversation != "" || req.HandoffOf != "" {
		return &RefusalError{Reason: RefusedUnavailable, Conversation: req.Conversation, HandoffOf: req.HandoffOf, Err: err}
	}
	return err
}

func (rt *Runtime) classifyAndPlace(ctx context.Context, store *history.Store, workspace string, d admission, changed bool) (admission, error) {
	d, err := classify(ctx, store, workspace, d, changed)
	if err != nil {
		return d, err
	}
	err = rt.applySessionMachine(ctx, store, workspace, &d)
	return d, err
}

// classify tells the text-only interactions from agent runs by reading the
// store only, so that it never needs the workspace's writer slot, which a
// live agent run holds: a side question, and a message to a conversation
// whose latest run is live, which becomes a follow-up. A handoff of a live
// conversation is refused here for the same reason. Begin checks each of
// these again under its locks.
func classify(ctx context.Context, store *history.Store, workspace string, d admission, changed bool) (admission, error) {
	if d.AskDuring != "" {
		d.sideOf, d.sideKind = d.AskDuring, history.SideQuestion
		return d, nil
	}
	if d.HandoffOf != "" {
		// Errors are reported by Begin, which resolves the conversation again
		// and refuses a live one under its lock.
		if live, err := store.LiveRun(ctx, workspace, d.HandoffOf); err == nil && live != "" {
			return d, &RefusalError{Reason: RefusedHandoffLive, HandoffOf: d.HandoffOf, RunID: live}
		}
	}
	if d.Conversation != "" {
		return followUpOfLiveRun(ctx, store, workspace, d, changed)
	}
	return d, nil
}

// rootPolicy returns the delegation rules of a new run, or nil. Every
// agent run is a delegation root (nothing else enables or approves
// delegation); a text-only run is not.
func (rt *Runtime) rootPolicy(ctx context.Context, agent bool) *history.Policy {
	deadline, _ := ctx.Deadline()
	if !agent {
		return nil
	}
	return newPolicy(deadline, time.Now, rt.opt.Seams.TreeRequests)
}

// startTree makes the accepted run of rec the root of a delegation tree
// that runs under ctx until cancel, shares the root's workspace ws and tool
// call with every run, and offers the root delegation through in.
func (rt *Runtime) startTree(ctx context.Context, cancel context.CancelFunc, store *history.Store, cfg inference.Config, emit func(Event),
	maxContext int, ws *localtools.Workspace, call ToolCall, rec *recorder, in *inference.Durable,
) (*tree, *node) {
	deadline, _ := ctx.Deadline()
	tr := rt.newTree(store, cfg, emit, deadline, maxContext, ws, call)
	root := tr.root(rec.pending, ctx, cancel)
	rec.tree, rec.node = tr, root
	in.Delegation = tr.delegation(root)
	return tr, root
}

// accept recovers the store's dead runs, then accepts the turn d classify
// returned and emits what it continues. Nothing is sent before it returns.
func (rt *Runtime) accept(ctx context.Context, store *history.Store, b history.Binding, d admission, files []attachment.Item, policy *history.Policy, in inference.Durable, emit func(Event)) (*history.Pending, error) {
	if err := recoverRuns(ctx, store, emit); err != nil {
		return nil, err
	}
	// Stored first: an accepted turn never names a file that is missing. A
	// turn refused after this leaves only unnamed content behind.
	if err := attachment.Save(rt.opt.DataDir, files); err != nil {
		return nil, err
	}
	rt.hit("before-input")
	o := d.historyOptions()
	o.Delegation = policy
	o.Check = func(prior []history.Turn, snapshot string) error {
		return in.CheckContext(d.priorTurns(store, prior), snapshot, d.Prompt)
	}
	pending, err := store.Begin(ctx, b, d.Conversation, d.historyPrompt(), o)
	if err != nil {
		return nil, beginError(err, d)
	}
	accepted := &Accepted{
		Workspace: b.Workspace, ConversationID: pending.ID, RunID: pending.RunID, SideOf: pending.SideOf, SideKind: pending.SideKind,
		FollowsRunID: pending.FollowsRunID,
	}
	if pending.HandoffOf != "" {
		accepted.HandoffOf, accepted.RecordBytes, accepted.SwitchedFrom = pending.HandoffOf, len(pending.Snapshot), pending.SwitchedFrom
	}
	if pending.SideKind == history.SideFollowUp {
		accepted.FollowUpOf = d.followUpOf
	}
	emit(Event{Kind: EventAccepted, RunID: pending.RunID, Accepted: accepted})
	rt.hit("after-input")
	for _, r := range pending.Recovered {
		emit(Event{Kind: EventRecovered, RunID: r.RunID, Recovery: &r})
	}
	for _, u := range pending.Unknown {
		emit(Event{Kind: EventUnknownEffect, RunID: u.RunID, Operation: &Operation{RunID: u.RunID, OperationID: u.OperationID, Tool: u.Tool}})
	}
	return pending, nil
}

// followUpOfLiveRun turns d into a contextual follow-up when the latest
// run of its conversation is live, and refuses options a follow-up cannot
// take. With FollowUpDuring, it refuses unless that run is the live one.
func followUpOfLiveRun(ctx context.Context, store *history.Store, workspace string, d admission, changed bool) (admission, error) {
	conversation := d.Conversation
	// Other errors are reported by Begin, which resolves the conversation again.
	live, err := store.LiveRun(ctx, workspace, conversation)
	if pinned := d.FollowUpDuring; pinned != "" && (err != nil || live != pinned) {
		why := fmt.Errorf("it is no longer the active run of conversation %s", conversation)
		if err != nil {
			why = fmt.Errorf("cannot check the active run of conversation %s: %w", conversation, err)
		}
		return d, &RefusalError{Reason: RefusedFollowUp, RunID: pinned, Err: why}
	}
	if err == nil && live != "" {
		if d.NextTurn || changed && d.FollowUpDuring == "" {
			return d, &RefusalError{Reason: RefusedConversationLive, Conversation: conversation, RunID: live}
		}
		if d.agentOptions() {
			return d, &RefusalError{Reason: RefusedFollowUpOptions, Conversation: conversation, RunID: live}
		}
		d.followUpOf, d.Conversation, d.sideOf, d.sideKind = conversation, "", live, history.SideFollowUp
		return d, nil
	}
	return continueSideChat(ctx, store, workspace, d)
}

// recoverRuns records a recovery decision for every dead unfinished run in
// the store, including scheduled command runs, and emits each one, and
// each run that cannot be read. It never resumes anything.
func recoverRuns(ctx context.Context, store *history.Store, emit func(Event)) error {
	recovered, failed, err := store.Recover(ctx)
	for _, r := range recovered {
		emit(Event{Kind: EventRecovered, RunID: r.RunID, Recovery: &r})
	}
	for _, f := range failed {
		emit(Event{Kind: EventRecoveryFailed, RunID: f.RunID, Reason: f.Reason})
	}
	if err != nil {
		return err
	}
	return recoverCommands(ctx, store, emit)
}

// busyError explains why agent run d did not get the workspace: a resent
// request ID that history already accepted, often for the very run that
// holds the workspace, is refused as a duplicate naming that run, as Begin
// would refuse it; a workspace held by a background job is refused naming
// the job; anything else is err. It only reads the store.
func busyError(ctx context.Context, store *history.Store, b history.Binding, d admission, err error) error {
	if !errors.Is(err, ErrWorkspaceBusy) {
		return err
	}
	// As with the first receipt check, compare only an explicit endpoint.
	b.Endpoint = d.Model.Endpoint
	dup := store.Duplicate(ctx, b, d.Conversation, d.Prompt, d.historyOptions())
	if dup != nil {
		return beginError(dup, d)
	}
	return jobBusy(ctx, store, b.Workspace)
}

// beginError classifies why a turn was not accepted. Nothing was sent.
func beginError(err error, d admission) error {
	if dup, ok := errors.AsType[*history.DuplicateError](err); ok {
		return &RefusalError{Reason: RefusedDuplicate, RunID: dup.RunID, ConversationID: dup.ConversationID, Outcome: dup.Outcome, Err: err}
	}
	if errors.Is(err, history.ErrQueuePending) {
		return &RefusalError{Reason: RefusedQueuePending, Conversation: d.Conversation, Err: err}
	}
	if d.HandoffOf != "" {
		return handoffError(err, d)
	}
	if d.sideKind == history.SideFollowUp {
		return &RefusalError{Reason: RefusedFollowUp, RunID: d.sideOf, Err: err}
	}
	if d.AskDuring != "" {
		return &RefusalError{Reason: RefusedAsk, RunID: d.AskDuring, Err: err}
	}
	if re, ok := errors.AsType[*history.RunError](err); ok {
		return &RefusalError{Reason: RefusedEarlierRun, Conversation: d.Conversation, RunID: re.RunID, Detail: re.Reason, Err: err}
	}
	if le, ok := errors.AsType[*inference.LimitError](err); ok {
		return &RefusalError{Reason: RefusedContext, Conversation: d.Conversation, Limit: le, GuidanceBytes: len(d.guidance), SkillBytes: skillBytes(d.skills) + skillBytes(d.assistant.Skills), Err: err}
	}
	if ie, ok := errors.AsType[*inference.InputError](err); ok {
		// Raised while rebuilding the context: a record problem, not user input.
		return &RefusalError{Reason: RefusedRecord, Conversation: d.Conversation, Detail: ie.Message, Err: errors.New(ie.Message)}
	}
	return err
}

// handoffError classifies why a handoff was not accepted. Nothing was sent.
func handoffError(err error, d admission) error {
	r := &RefusalError{Reason: RefusedHandoff, HandoffOf: d.HandoffOf, PromptBytes: len(d.Prompt), Err: err}
	he, isHandoff := errors.AsType[*history.HandoffError](err)
	le, isLimit := errors.AsType[*inference.LimitError](err)
	re, isRun := errors.AsType[*history.RunError](err)
	ie, isInput := errors.AsType[*inference.InputError](err)
	switch {
	case isHandoff && isLimit:
		sizes := he.Sizes
		r.Handoff, r.Limit = &sizes, le
		// A handoff sends only the record, new prompt and optional labeled system prompt.
		r.SkillBytes = skillBytes(d.skills)
		r.GuidanceBytes = max(le.Size-sizes.Record-len(d.Prompt)-r.SkillBytes, 0)
	case isRun:
		r.RunID, r.Detail = re.RunID, re.Reason
	case isInput:
		r.Detail = ie.Message
	case errors.Is(err, history.ErrHandoffLive), errors.Is(err, history.ErrHandoffDelegating):
		r.Settling = true
	}
	return r
}

// priorNotices converts a turn's child notices. A delivered result is sent
// again where it was sent: before the reply of its request (an index in
// reply), or after all replies when that request has none. One recorded
// after the run ended follows the turn. A live run's pending result is not
// part of an earlier turn yet. No child runs again.
func priorNotices(notices []history.TurnNotice, reply map[string]int, replies int) []inference.PriorNotice {
	var out []inference.PriorNotice
	for _, n := range notices {
		notice := inference.Notice{ChildRunID: n.ChildRunID, CallID: n.CallID, Outcome: n.Outcome, Summary: n.Summary, Superseded: n.Superseded}
		switch n.State {
		case history.NoticeDelivered:
			before, ok := reply[n.RequestID]
			if !ok {
				before = replies
			}
			out = append(out, inference.PriorNotice{Notice: notice, Before: before})
		case history.NoticeUndelivered:
			out = append(out, inference.PriorNotice{Notice: notice, Late: true})
		}
	}
	return out
}

// sentAttachments are stored files as a run sends them.
func sentAttachments(store *history.Store, files []attachment.File) []inference.Attachment {
	var out []inference.Attachment
	for _, f := range files {
		out = append(out, inference.Attachment{Name: f.Name, MIME: f.MIME, Path: store.AttachmentPath(f), Size: f.Size, Image: f.Image()})
	}
	return out
}

func (d admission) priorTurns(store *history.Store, turns []history.Turn) []inference.Turn {
	out := priorTurns(store, turns)
	if d.reportSource != "" {
		for i, t := range turns {
			if t.RunID == d.reportSource {
				out[i].Prompt = "[Originating request for the reporting session]\n" + out[i].Prompt
				break
			}
		}
	}
	return out
}

func priorTurns(store *history.Store, turns []history.Turn) []inference.Turn {
	out := make([]inference.Turn, len(turns))
	for i, t := range turns {
		turn := inference.Turn{Prompt: t.Prompt, Answer: t.Answer, Outcome: t.Outcome, Retained: t.Retained, Snapshot: t.Snapshot, Attachments: sentAttachments(store, t.Attachments)}
		reply := map[string]int{}
		for j, r := range t.Replies {
			reply[r.RequestID] = j
		}
		// Delivered steering is sent again where it was sent; undelivered
		// steering never is.
		for _, s := range t.Steering {
			if s.State != history.SteeringDelivered {
				continue
			}
			before, ok := reply[s.RequestID]
			if !ok {
				before = len(t.Replies)
			}
			turn.Steering = append(turn.Steering, inference.PriorSteering{ID: s.ID, Text: s.Content, Before: before})
		}
		turn.Notices = priorNotices(t.Notices, reply, len(t.Replies))
		for _, r := range t.Replies {
			reply := inference.PriorReply{Text: r.Text, Aborted: r.Aborted}
			for _, c := range r.Calls {
				call := inference.PriorCall{
					CallID: c.CallID, Name: c.Name, Tool: c.Tool, Arguments: c.Arguments,
					State: inference.CallState(c.State), Detail: c.Detail(), Handle: c.OperationID,
				}
				if c.Result != nil {
					call.Result = &inference.PriorResult{Content: c.Result.Content, IsError: c.Result.IsError, Masked: c.MaskedBy != ""}
				}
				reply.Calls = append(reply.Calls, call)
			}
			turn.Replies = append(turn.Replies, reply)
		}
		out[i] = turn
	}
	return out
}
