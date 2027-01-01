package rpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

const (
	maxText    = 1 << 20
	maxPending = 32
)

type stateResult struct {
	SessionID   string   `json:"session_id"`
	Cwd         string   `json:"cwd"`
	SessionCwd  string   `json:"session_cwd,omitempty"`
	Model       string   `json:"model"`
	Thinking    string   `json:"thinking"`
	Levels      []string `json:"levels"`
	ReadOnly    bool     `json:"read_only"`
	Usage       usage    `json:"usage"`
	Running     bool     `json:"running"`
	OperationID *string  `json:"operation_id"`
	Interrupted bool     `json:"interrupted"`
	// Aborted: the last run was aborted with an unfinished reply and no
	// message followed; continue does not apply.
	Aborted bool `json:"aborted,omitempty"`
	// Live is the active operation's reply and running tool calls, null when
	// no operation runs.
	Live             *liveState      `json:"live"`
	Settled          *settlement     `json:"settled"`
	PendingQuestions []questionFrame `json:"pending_questions"`
	Clients          []ClientInfo    `json:"clients,omitempty"`
	ContextTokens    int             `json:"context_tokens,omitempty"`
	ContextWindow    int             `json:"context_window,omitempty"`
	ChecksFailing    bool            `json:"checks_failing,omitempty"`
	RunningJobs      int             `json:"running_jobs,omitempty"`
	RunningSubagents int             `json:"running_subagents,omitempty"`
	MCPEnabled       int             `json:"mcp_enabled,omitempty"`
	MCPConnected     int             `json:"mcp_connected,omitempty"`
	Agents           []HostedAgent   `json:"agents,omitempty"`
	// RuntimeUpdates: the hub pushes runtime_changed, so a client need not
	// reload agents, jobs, usage, or the directory.
	RuntimeUpdates bool `json:"runtime_updates,omitempty"`
}

type helloResult struct {
	Version  int            `json:"version"`
	State    stateResult    `json:"state"`
	Warnings []string       `json:"warnings"`
	Commands []SlashCommand `json:"commands"`
	ClientID string         `json:"client_id,omitempty"`
	Clients  []ClientInfo   `json:"clients,omitempty"`
}

type clientsChangedNotification struct {
	Type    string       `json:"type"`
	Clients []ClientInfo `json:"clients"`
}

type stateChangedNotification struct {
	Type     string   `json:"type"`
	Model    string   `json:"model"`
	Thinking string   `json:"thinking"`
	Levels   []string `json:"levels"`
	ReadOnly bool     `json:"read_only"`
	Cwd      string   `json:"cwd"`
}

type detachedNotification struct {
	Type       string `json:"type"`
	Reason     string `json:"reason"`
	ByClientID string `json:"by_client_id,omitempty"`
}

type operationResult struct {
	OperationID string `json:"operation_id"`
}

func nonnilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (d *driver) state() stateResult {
	s := d.sess
	var total core.Usage
	if s.Subagents != nil {
		total = s.Subagents.Usage()
	} else {
		total = s.Agent.Usage()
	}
	state := stateResult{
		SessionID: s.Log.ID(), Cwd: s.Dir(), Model: s.Model, Thinking: s.Info.Level(s.Thinking), Levels: nonnilStrings(s.Levels()),
		ReadOnly: s.Agent.ReadOnly(), Usage: wireUsage(total), Interrupted: s.Log.Interrupted(), Aborted: s.Log.Aborted(),
		PendingQuestions: d.pendingQuestions(), Settled: d.settled,
	}
	if d.multi {
		state.Clients = d.clientInfosLocked()
		rt := d.runtime()
		d.syncRuntimeLocked(rt)
		rt.fill(&state)
		state.RuntimeUpdates = d.current != nil && d.current.kind == "tui"
	}
	if d.active != nil {
		state.Running = true
		state.OperationID = &d.active.id
		state.Live = d.live.snapshot()
	}
	return state
}

func invalidParams(text string) *protocolError { return problem("invalid_params", text) }

func (d *driver) dispatch(f inputFrame) (shutdown bool, err error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	r := f.request
	if f.problem != nil {
		d.reply(r.ID, nil, f.problem)
		if f.problem.Fatal {
			return false, errors.New(f.problem.Message)
		}
		return false, nil
	}
	var result interface{}
	var p *protocolError
	switch r.Method {
	case "hello":
		p = invalidParams("The session already selected a protocol version.")
	case "state", "models", "shutdown":
		if p = params(r.Params, &struct{}{}); p != nil {
			break
		}
		switch r.Method {
		case "state":
			// Under the lock that publishes events: frames after this reply
			// advance exactly the snapshot it carries.
			d.mu.Lock()
			d.replyLocked(r.ID, d.state(), nil)
			d.mu.Unlock()
			return false, nil
		case "models":
			result, p = d.modelCatalog()
		case "shutdown":
			return true, nil
		}
	case "set_scoped_models":
		result, p = d.setScopedModels(r.Params)
	case "refresh_models":
		if p = d.refreshModels(r); p == nil {
			return false, nil
		}
	case "prompt":
		if p = d.prompt(r); p == nil {
			return false, nil
		}
	case "compact":
		if p = d.compact(r); p == nil {
			return false, nil
		}
	case "handoff":
		if p = d.handoff(r); p == nil {
			return false, nil
		}
	case "steer", "follow_up":
		if p = d.queue(r); p == nil {
			return false, nil
		}
	case "append_entry":
		if p = d.appendEntry(r); p == nil {
			return false, nil
		}
	case "continue":
		if p = d.resume(r); p == nil {
			return false, nil
		}
	case "take_queued":
		result, p = d.takeQueued(r.Params)
	case "queued_snapshot":
		result, p = d.queuedSnapshot(r.Params)
	case "detach":
		if p = params(r.Params, &struct{}{}); p != nil {
			break
		}
		d.reply(r.ID, struct{}{}, nil)
		if d.multi && d.current != nil {
			c := d.current
			d.mu.Lock()
			c.closed = true
			delete(d.clients, c.id)
			d.publish(clientsChangedNotification{"clients_changed", d.clientInfosLocked()})
			d.mu.Unlock()
			if c.close != nil {
				go c.close()
			}
			if d.onState != nil {
				d.onState()
			}
		}
		return false, nil
	case "detach_client":
		result, p = d.detachClient(r.Params)
	case "abort":
		if p = d.abort(r); p == nil {
			return false, nil
		}
	case "set_model":
		result, p = d.setModel(r.Params)
	case "set_thinking":
		result, p = d.setThinking(r.Params)
	case "set_read_only":
		result, p = d.setReadOnly(r.Params)
	case "chdir":
		result, p = d.chdir(r.Params)
	case "set_sections":
		result, p = d.setSections(r.Params)
	case "set_tools":
		result, p = d.setTools(r.Params)
	case "set_mcp_servers":
		result, p = d.setMCPServers(r.Params)
	case "mcp":
		if p = d.mcpControl(r); p == nil {
			return false, nil
		}
	case "client_tool_result":
		if p = d.clientToolResult(r); p == nil {
			return false, nil
		}
	case "answer", "dismiss", "back":
		if p = d.resolve(r); p == nil {
			return false, nil
		}
	case "preview_result":
		if p = d.resolvePreview(r); p == nil {
			return false, nil
		}
	case "tool_result":
		result, p = d.toolResult(r.Params)
	case "task_list", "task_stop", "task_output":
		result, p = d.hostedTasks(r.Method, r.Params)
	case "history_page":
		result, p = d.historyPage(r.Params)
	case "agents":
		result, p = d.agents(r.Params)
	case "stop_agent":
		result, p = d.stopAgent(r.Params)
	case "context":
		result, p = d.contextInfo(r.Params)
	case "aside", "aside_cancel":
		switch {
		case d.multi:
			result, p = d.hostedAside(r)
		case r.Method == "aside":
			p = d.ask(r)
		default:
			result, p = d.cancelAside(r.Params)
		}
		if r.Method == "aside" && p == nil {
			return false, nil
		}
	default:
		p = problem("unknown_method", fmt.Sprintf("Unknown method %q.", r.Method))
	}
	if p != nil {
		result = nil
	}
	d.reply(r.ID, result, p)
	return false, nil
}

type imageParams struct {
	Name string `json:"name"`
	Data string `json:"data"`
}

func inputImages(input []imageParams) ([]core.Image, error) {
	if len(input) > attach.MaxCount {
		return nil, fmt.Errorf("at most %d images are allowed", attach.MaxCount)
	}
	var images []core.Image
	for _, img := range input {
		if strings.TrimSpace(img.Name) == "" || img.Data == "" {
			return nil, errors.New("each image requires a name and base64 data")
		}
		if strings.ContainsAny(img.Data, "\r\n") {
			return nil, errors.New("image data must be standard padded base64")
		}
		bytes, err := base64.StdEncoding.Strict().DecodeString(img.Data)
		if err != nil {
			return nil, errors.New("image data must be standard padded base64")
		}
		image, err := attach.FromData(img.Name, bytes)
		if err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, nil
}

// withoutData keeps the display fields of stored images and drops their
// decoded bytes: the blob store holds them, and up to 32 queued inputs may wait.
func withoutData(images []core.Image) []core.Image {
	if len(images) == 0 {
		return nil
	}
	out := make([]core.Image, len(images))
	for i, im := range images {
		im.Data = nil
		out[i] = im
	}
	return out
}

func displayImages(images []core.Image) []displayImage {
	out := make([]displayImage, len(images))
	for i, im := range images {
		out[i] = displayImage{im.Name, im.MIME, im.Width, im.Height}
	}
	return out
}

func (d *driver) prompt(r request) *protocolError {
	var p struct {
		Text     string        `json:"text,omitempty"`
		Images   []imageParams `json:"images,omitempty"`
		Key      *string       `json:"key,omitempty"`
		Metadata opaqueJSON    `json:"metadata,omitempty"`
	}
	if err := params(r.Params, &p); err != nil {
		return err
	}
	if len(p.Text) > maxText || strings.TrimSpace(p.Text) == "" && len(p.Images) == 0 {
		return invalidParams("Prompt requires nonblank text or an image, and text may not exceed 1 MiB.")
	}
	if err := checkJSON("metadata", p.Metadata); err != nil {
		return err
	}
	sub, perr := d.reserve(r.ID, p.Key)
	if sub == nil {
		return perr
	}
	fail := func(p *protocolError) *protocolError { sub.Cancel(); return p }
	if d.active != nil {
		return fail(problem("busy", "An operation is already active."))
	}
	images, err := inputImages(p.Images)
	if err != nil {
		return fail(invalidParams(err.Error()))
	}
	blocks, err := attach.Store(d.sess.Log.Blobs(), images)
	if err != nil {
		return fail(problem("operation_failed", err.Error()))
	}
	text, notices := d.expand(p.Text)
	qid := d.allocQueuedID(r.ID)
	q := core.QueuedMessage{Text: text, Images: blocks, Display: p.Text, RequestID: qid, Reservation: sub, Metadata: json.RawMessage(p.Metadata)}
	d.launchWithQueued("prompt", r.ID, qid, func(ctx context.Context) error { return d.sess.run(ctx, q) }, notices).input = sub
	d.tracking.Key = p.Key
	return nil
}

const maxKey = 256

// opaqueJSON is a client's uninterpreted JSON parameter. Unlike other
// parameters it may be an explicit null, which is kept as given.
type opaqueJSON json.RawMessage

// checkJSON bounds an optional client JSON value; params already rejected
// malformed JSON.
func checkJSON(name string, v opaqueJSON) *protocolError {
	if len(v) > maxText {
		return invalidParams(fmt.Sprintf("%s may not exceed 1 MiB.", name))
	}
	return nil
}

// reserve validates an optional idempotency key and reserves the submission
// of request id; an empty key reserves only durability. A nil reservation
// means it already replied: with the existing entry for a committed key, or
// with the returned error.
func (d *driver) reserve(id int64, key *string) (*session.Submission, *protocolError) {
	k := ""
	if key != nil {
		if *key == "" || len(*key) > maxKey {
			return nil, invalidParams("A key must be 1 to 256 bytes.")
		}
		k = *key
	}
	sub, existing, err := d.sess.Log.ReserveSubmission(k)
	switch {
	case errors.Is(err, session.ErrSubmissionPending):
		return nil, problem("submission_pending", "An accepted input with this key is not durable yet.")
	case err != nil:
		return nil, problem("operation_failed", err.Error())
	case sub == nil:
		d.reply(id, struct {
			Duplicate bool   `json:"duplicate"`
			EntryID   string `json:"entry_id"`
		}{true, existing}, nil)
	}
	return sub, nil
}

func (d *driver) expand(text string) (string, []string) {
	text, unknown := d.sess.Expand(text)
	for i, name := range unknown {
		unknown[i] = fmt.Sprintf("Unknown skill %q.", name)
	}
	return text, unknown
}

func (d *driver) compact(r request) *protocolError {
	var p struct {
		Instructions string `json:"instructions,omitempty"`
	}
	if err := params(r.Params, &p); err != nil {
		return err
	}
	if len(p.Instructions) > maxText {
		return invalidParams("Compaction instructions may not exceed 1 MiB.")
	}
	if d.active != nil {
		return problem("busy", "An operation is already active.")
	}
	d.launch("compact", r.ID, func(ctx context.Context) error { return d.sess.compact(ctx, p.Instructions) }, nil)
	return nil
}

func (d *driver) target(id string) *protocolError {
	if id == "" {
		return invalidParams("An operation_id is required.")
	}
	if d.active == nil || d.active.id != id {
		return problem("stale_operation", "The operation is not active.")
	}
	return nil
}

func (d *driver) abort(r request) *protocolError {
	var p operationResult
	if err := params(r.Params, &p); err != nil {
		return err
	}
	if err := d.target(p.OperationID); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.replyLocked(r.ID, struct{}{}, nil)
	d.active.abort()
	return nil
}

func (d *driver) queue(r request) *protocolError {
	var p struct {
		OperationID string        `json:"operation_id"`
		Text        string        `json:"text,omitempty"`
		Images      []imageParams `json:"images,omitempty"`
		Key         *string       `json:"key,omitempty"`
		Metadata    opaqueJSON    `json:"metadata,omitempty"`
	}
	if err := params(r.Params, &p); err != nil {
		return err
	}
	if len(p.Text) > maxText || strings.TrimSpace(p.Text) == "" && len(p.Images) == 0 {
		return invalidParams("Queued input requires nonblank text or an image, and text may not exceed 1 MiB.")
	}
	if err := checkJSON("metadata", p.Metadata); err != nil {
		return err
	}
	// A committed key answers even when its operation has ended.
	sub, perr := d.reserve(r.ID, p.Key)
	if sub == nil {
		return perr
	}
	fail := func(p *protocolError) *protocolError { sub.Cancel(); return p }
	if err := d.target(p.OperationID); err != nil {
		return fail(err)
	}
	if d.active.ctx.Err() != nil {
		return fail(problem("busy", "The operation is canceling."))
	}
	if !d.active.acceptsInput() {
		return fail(problem("wrong_operation", "The operation does not accept queued input."))
	}
	if len(p.Images) > 0 && d.queueFull() {
		return fail(errQueueFull())
	}
	images, err := inputImages(p.Images)
	if err != nil {
		return fail(invalidParams(err.Error()))
	}
	blocks, err := attach.Store(d.sess.Log.Blobs(), images)
	if err != nil {
		return fail(problem("operation_failed", err.Error()))
	}
	text, notices := d.expand(p.Text)
	qid := d.allocQueuedID(r.ID)
	q := core.QueuedMessage{Text: text, Images: blocks, Display: p.Text, DisplayImages: withoutData(images), FollowUp: r.Method == "follow_up", RequestID: qid, Reservation: sub, Metadata: json.RawMessage(p.Metadata)}
	return d.enqueue(r.ID, qid, q, struct{}{}, notices)
}

// enqueue replies result and queues q, reserved by q.Reservation, with the
// active operation, which delivers it at its next drain.
func (d *driver) enqueue(reqID, qid int64, q core.QueuedMessage, result interface{}, notices []string) *protocolError {
	d.mu.Lock()
	if len(d.pending) >= maxPending {
		d.mu.Unlock()
		q.Reservation.Cancel()
		return errQueueFull()
	}
	if !d.replyLocked(reqID, result, nil) {
		if d.multi {
			delete(d.queuedMeta, qid)
		}
		d.mu.Unlock()
		q.Reservation.Cancel()
		return nil
	}
	d.pending[qid] = struct{}{}
	for _, notice := range notices {
		d.publish(eventFrame(core.Event{Kind: core.EvNotice, Text: notice}, d.active.id, "", 0, false))
	}
	d.mu.Unlock()
	d.sess.Agent.Enqueue(q)
	return nil
}

// queueFull reports whether the active operation holds maxPending client
// messages. Input with images checks it before decoding and storing them;
// enqueue checks it again.
func (d *driver) queueFull() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.pending) >= maxPending
}

func errQueueFull() *protocolError {
	return problem("queue_full", "The operation already has 32 pending client messages.")
}

// appendEntry records a client entry without starting a run: at once when
// idle, or at the active run's next drain, like steering.
func (d *driver) appendEntry(r request) *protocolError {
	var p struct {
		Kind   string        `json:"kind"`
		Data   opaqueJSON    `json:"data,omitempty"`
		Text   string        `json:"text,omitempty"`
		Images []imageParams `json:"images,omitempty"`
		Key    *string       `json:"key,omitempty"`
	}
	if err := params(r.Params, &p); err != nil {
		return err
	}
	if p.Kind == "" || len(p.Kind) > maxKey {
		return invalidParams("A kind of 1 to 256 bytes is required.")
	}
	if len(p.Text) > maxText {
		return invalidParams("Text may not exceed 1 MiB.")
	}
	if err := checkJSON("data", p.Data); err != nil {
		return err
	}
	sub, perr := d.reserve(r.ID, p.Key)
	if sub == nil {
		return perr
	}
	fail := func(p *protocolError) *protocolError { sub.Cancel(); return p }
	if d.active != nil && (d.active.ctx.Err() != nil || !d.active.acceptsInput()) {
		return fail(problem("busy", "The active operation does not accept entries."))
	}
	if len(p.Images) > 0 && d.active != nil && d.queueFull() {
		return fail(errQueueFull())
	}
	images, err := inputImages(p.Images)
	if err != nil {
		return fail(invalidParams(err.Error()))
	}
	blocks, err := attach.Store(d.sess.Log.Blobs(), images)
	if err != nil {
		return fail(problem("operation_failed", err.Error()))
	}
	if strings.TrimSpace(p.Text) == "" {
		p.Text = ""
	}
	qid := d.allocQueuedID(r.ID)
	q := core.QueuedMessage{Text: p.Text, Images: blocks, Display: p.Text, DisplayImages: withoutData(images), RequestID: qid, Reservation: sub,
		Client: &core.ClientEntry{Kind: p.Kind, Data: json.RawMessage(p.Data)}}
	if d.active != nil {
		return d.enqueue(r.ID, qid, q, operationResult{d.active.id}, nil)
	}
	if d.multi {
		d.mu.Lock()
		delete(d.queuedMeta, qid)
		d.mu.Unlock()
	}
	id, _, err := d.sess.Agent.AppendNow(q)
	if err != nil {
		return problem("operation_failed", err.Error())
	}
	d.reply(r.ID, struct {
		EntryID string `json:"entry_id"`
	}{id}, nil)
	return nil
}

// commitClients commits the client entries at the head of queued, which a
// run left undelivered when it ended, without another run; it returns the
// rest. On failure it cancels everything left.
func (d *driver) commitClients(queued []core.QueuedMessage) ([]core.QueuedMessage, error) {
	for len(queued) > 0 && queued[0].Client != nil {
		q := queued[0]
		id, off, err := d.sess.Agent.AppendNow(q)
		if err != nil {
			cancelInputs(queued)
			return nil, err
		}
		d.emit("", core.Event{Kind: core.EvDelivered, Queued: &q, Offset: off, EntryID: id})
		queued = queued[1:]
	}
	return queued, nil
}

// cancelInputs releases the reservations of inputs dropped undelivered.
func cancelInputs(queued []core.QueuedMessage) {
	for _, q := range queued {
		if q.Reservation != nil {
			q.Reservation.Cancel()
		}
	}
}

// resume completes an interrupted run from durable context, adding no input.
func (d *driver) resume(r request) *protocolError {
	if p := params(r.Params, &struct{}{}); p != nil {
		return p
	}
	if d.active != nil {
		return problem("busy", "An operation is already active.")
	}
	if !d.sess.Log.Interrupted() {
		return problem("not_interrupted", "The session has no interrupted run.")
	}
	d.launch("continuation", r.ID, d.sess.Agent.ContinueInterrupted, nil)
	return nil
}

func (d *driver) takeQueued(raw json.RawMessage) (interface{}, *protocolError) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var p struct {
		OperationID string `json:"operation_id"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if err := d.target(p.OperationID); err != nil {
		return nil, err
	}
	if d.multi {
		// TakeQueued returns only text and IDs. A different client cannot
		// reconstruct attachments held in the submitter's draft.
		queued := d.sess.Agent.QueuedSnapshot()
		d.mu.Lock()
		var hasImages, hasPeerInput bool
		for _, msg := range queued {
			hasImages = hasImages || len(msg.DisplayImages) > 0
			hasPeerInput = hasPeerInput || d.queuedMeta[msg.RequestID].clientID != d.currentClientID()
		}
		d.mu.Unlock()
		if hasImages && hasPeerInput {
			return nil, problem("queue_owned", "A queue containing images can only be taken back when all pending messages belong to this client.")
		}
	}
	queued := d.sess.Agent.TakeQueued()
	cancelInputs(queued)
	ids := make([]int64, 0, len(queued))
	texts := make([]string, 0, len(queued))
	images := make([][]displayImage, 0, len(queued))
	d.mu.Lock()
	callerID := d.currentClientID()
	for _, msg := range queued {
		if msg.RequestID != 0 {
			delete(d.pending, msg.RequestID)
			if d.multi {
				if ref, ok := d.queuedMeta[msg.RequestID]; ok {
					delete(d.queuedMeta, msg.RequestID)
					if ref.clientID == callerID {
						ids = append(ids, ref.reqID)
					}
				}
			} else {
				ids = append(ids, msg.RequestID)
			}
		}
		text := msg.Display
		if text == "" {
			text = msg.Text
		}
		texts = append(texts, text)
		images = append(images, displayImages(msg.DisplayImages))
	}
	d.mu.Unlock()
	return struct {
		RequestIDs []int64          `json:"request_ids"`
		Texts      []string         `json:"texts"`
		Images     [][]displayImage `json:"images"`
	}{ids, texts, images}, nil
}

func (d *driver) queuedSnapshot(raw json.RawMessage) (interface{}, *protocolError) {
	if err := params(raw, &struct{}{}); err != nil {
		return nil, err
	}
	queued := d.sess.Agent.QueuedSnapshot()
	type item struct {
		Text     string         `json:"text"`
		Images   []displayImage `json:"images,omitempty"`
		FollowUp bool           `json:"follow_up,omitempty"`
	}
	items := make([]item, 0, len(queued))
	for _, msg := range queued {
		text := msg.Display
		if text == "" {
			text = msg.Text
		}
		items = append(items, item{Text: text, Images: displayImages(msg.DisplayImages), FollowUp: msg.FollowUp})
	}
	return struct {
		Items []item `json:"items"`
	}{items}, nil
}

func (d *driver) detachClient(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		ClientID string `json:"client_id,omitempty"`
		Kind     string `json:"kind,omitempty"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if p.ClientID == "" && p.Kind == "" {
		return nil, invalidParams("Specify client_id or kind to detach.")
	}
	if !d.multi {
		return struct {
			Detached []string `json:"detached"`
		}{[]string{}}, nil
	}
	caller := d.currentClientID()
	var victims []*clientConn
	var detached []string
	d.mu.Lock()
	for id, c := range d.clients {
		if c.closed || id == caller {
			continue
		}
		if (p.ClientID != "" && id == p.ClientID) || (p.Kind != "" && c.kind == p.Kind) {
			c.send(detachedNotification{Type: "detached", Reason: "takeover", ByClientID: caller})
			c.closed = true
			delete(d.clients, id)
			victims = append(victims, c)
			detached = append(detached, id)
		}
	}
	if len(detached) > 0 {
		slices.Sort(detached)
		d.publish(clientsChangedNotification{"clients_changed", d.clientInfosLocked()})
	}
	d.mu.Unlock()
	for _, v := range victims {
		if v.close != nil {
			go v.close()
		}
	}
	if len(detached) > 0 && d.onState != nil {
		d.onState()
	}
	if detached == nil {
		detached = []string{}
	}
	return struct {
		Detached []string `json:"detached"`
	}{detached}, nil
}

func (d *driver) broadcastStateChanged() {
	if !d.multi {
		return
	}
	s := d.sess
	d.mu.Lock()
	d.publish(stateChangedNotification{
		Type:     "state_changed",
		Model:    s.Model,
		Thinking: s.Info.Level(s.Thinking),
		Levels:   nonnilStrings(s.Levels()),
		ReadOnly: s.Agent.ReadOnly(),
		Cwd:      s.Dir(),
	})
	d.mu.Unlock()
}

func (d *driver) setModel(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		Model string `json:"model"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	s := d.sess
	cfg := s.ModelConfig()
	if _, _, err := cfg.Model(p.Model); err != nil {
		return nil, invalidParams(err.Error())
	}
	if hasList, listed := cfg.Listed(p.Model); hasList && !listed {
		return nil, invalidParams(fmt.Sprintf("Model %q is not listed by its provider.", p.Model))
	}
	if err := s.SetModel(p.Model); err != nil {
		return nil, problem("operation_failed", err.Error())
	}
	d.broadcastStateChanged()
	return struct {
		Model    string   `json:"model"`
		Thinking string   `json:"thinking"`
		Levels   []string `json:"levels"`
	}{s.Model, s.Info.Level(s.Thinking), nonnilStrings(s.Levels())}, nil
}

func (d *driver) setThinking(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		Thinking string `json:"thinking"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if !slices.Contains(d.sess.Levels(), p.Thinking) {
		return nil, invalidParams("The current model does not support that thinking level.")
	}
	if err := d.sess.SetThinking(p.Thinking); err != nil {
		return nil, problem("settings_not_saved", err.Error())
	}
	d.broadcastStateChanged()
	return p, nil
}

func (d *driver) setReadOnly(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		ReadOnly *bool `json:"read_only"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if p.ReadOnly == nil {
		return nil, invalidParams("A read_only boolean is required.")
	}
	d.sess.Agent.SetReadOnly(*p.ReadOnly)
	d.broadcastStateChanged()
	return p, nil
}

const (
	defaultHistoryBytes = 64 << 10
	maxHistoryBytes     = 256 << 10
)

type wireHistoryEntry struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Off       int64    `json:"off"`
	End       int64    `json:"end"`
	Message   *message `json:"message,omitempty"`
	Command   string   `json:"command,omitempty"`
	File      string   `json:"file,omitempty"`
	ExitCode  *int     `json:"exit_code,omitempty"`
	Passed    *bool    `json:"passed,omitempty"`
	ElapsedMS int64    `json:"elapsed_ms,omitempty"`
	OpenSteps []string `json:"open_steps,omitempty"`
	clientFields
}

func (d *driver) toolResult(raw json.RawMessage) (interface{}, *protocolError) {
	var p struct {
		CallID string `json:"call_id"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if p.CallID == "" {
		return nil, invalidParams("A call_id is required.")
	}
	if !d.sess.Log.Saved() {
		return nil, problem("not_found", session.ErrNoResult.Error())
	}
	call, res, err := session.ToolResult(d.sess.Log.Path(), p.CallID)
	if err != nil {
		if errors.Is(err, session.ErrNoResult) || errors.Is(err, os.ErrNotExist) {
			return nil, problem("not_found", session.ErrNoResult.Error())
		}
		return nil, problem("operation_failed", err.Error())
	}
	var wc *block
	if call.CallID != "" {
		b := wireBlock(call)
		wc = &b
	}
	return struct {
		Call    *block   `json:"call"`
		Message *message `json:"message"`
	}{wc, wireMessage(res)}, nil
}

func (d *driver) historyPage(raw json.RawMessage) (interface{}, *protocolError) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var p struct {
		Before   *int64  `json:"before,omitempty"`
		After    *int64  `json:"after,omitempty"`
		BeforeID *string `json:"before_id,omitempty"`
		AfterID  *string `json:"after_id,omitempty"`
		MaxBytes *int    `json:"max_bytes,omitempty"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	var beforeID, afterID string
	switch {
	case countSet(p.Before != nil, p.After != nil, p.BeforeID != nil, p.AfterID != nil) > 1:
		return nil, invalidParams("Use at most one of before, after, before_id, and after_id.")
	case p.BeforeID != nil:
		beforeID = *p.BeforeID
	case p.AfterID != nil:
		afterID = *p.AfterID
	}
	idCursor := beforeID + afterID
	if (p.BeforeID != nil || p.AfterID != nil) && idCursor == "" {
		return nil, invalidParams("An entry ID cursor must not be empty.")
	}
	maxBytes := defaultHistoryBytes
	if p.MaxBytes != nil {
		if *p.MaxBytes <= 0 {
			return nil, invalidParams("max_bytes must be positive.")
		}
		maxBytes = min(*p.MaxBytes, maxHistoryBytes)
	}
	if p.Before != nil && *p.Before < 0 || p.After != nil && *p.After < 0 {
		return nil, invalidParams("before and after must not be negative.")
	}
	// A log not yet written holds no entries: an empty page, and no cursor entry.
	empty := func() (interface{}, *protocolError) {
		if idCursor != "" {
			return nil, problem("not_found", errNoEntry)
		}
		return historyPageReply{Entries: []wireHistoryEntry{}}, nil
	}
	end := d.sess.Log.End()
	if !d.sess.Log.Saved() || end <= 0 {
		return empty()
	}
	before := end
	if p.Before != nil {
		before = min(*p.Before, end)
	}
	h, err := session.OpenHistoryAt(d.sess.Log.Path(), end)
	if errors.Is(err, os.ErrNotExist) {
		return empty()
	}
	if err != nil {
		return nil, problem("operation_failed", err.Error())
	}
	defer func() { _ = h.Close() }()
	var rawEntries []session.HistoryEntry
	var start, readEnd int64
	var hasMore bool
	switch {
	case p.After != nil:
		// A byte cursor reads forward and reports where the read stopped, which
		// is the next cursor even when the page shows no entry.
		start = min(max(*p.After, h.Start()), end)
		es, next, err := h.From(start, end, maxBytes)
		if err != nil {
			return nil, problem("operation_failed", err.Error())
		}
		rawEntries, readEnd, hasMore = es, next, next < end
	default:
		var perr *protocolError
		rawEntries, start, hasMore, perr = d.historyRange(h, before, beforeID, afterID, maxBytes)
		if perr != nil {
			return nil, perr
		}
		if idCursor == "" {
			readEnd = before
		}
	}
	entries := make([]wireHistoryEntry, 0, len(rawEntries))
	for i := range rawEntries {
		he := &rawEntries[i]
		e := &he.Entry
		n := len(entries)
		switch e.Kind {
		case session.KindMessage:
			if e.Message == nil {
				continue
			}
			entries = append(entries, wireHistoryEntry{
				Kind: e.Kind, Off: he.Off, End: he.End, Message: wireMessage(e.Message),
				clientFields: clientFields{Metadata: e.Metadata},
			})
		case session.KindClient:
			entries = append(entries, wireHistoryEntry{
				Kind: e.Kind, Off: he.Off, End: he.End, Message: wireMessage(e.Message),
				clientFields: clientFields{Metadata: e.Metadata, ClientKind: e.ClientKind, Data: e.Data},
			})
		case session.KindCompaction:
			entries = append(entries, wireHistoryEntry{Kind: e.Kind, Off: he.Off, End: he.End})
		case session.KindCheck:
			entries = append(entries, wireHistoryEntry{
				Kind: e.Kind, Off: he.Off, End: he.End,
				Command: e.Text, File: e.Path, ExitCode: e.ExitCode,
				Passed: e.Passed, ElapsedMS: e.ElapsedMS, OpenSteps: append([]string{}, e.Paths...),
			})
		}
		if len(entries) > n {
			entries[n].ID = e.ID
		}
	}
	d.currentEdges().remember(entries)
	return historyPageReply{entries, start, readEnd, hasMore}, nil
}

type historyPageReply struct {
	Entries []wireHistoryEntry `json:"entries"`
	Start   int64              `json:"start"`
	End     int64              `json:"end,omitempty"` // where a byte-cursor read stopped
	HasMore bool               `json:"has_more"`
}

func countSet(set ...bool) int {
	n := 0
	for _, s := range set {
		if s {
			n++
		}
	}
	return n
}
