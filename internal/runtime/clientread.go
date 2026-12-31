package runtime

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// ReadVersion is the version of the client read views below. A client
// rejects a view with a version it does not know; fields may be added
// within a version.
const ReadVersion = 1

// The client read views are the saved work of a workspace as typed,
// JSON-encodable values, for a client that is not written in Go, such as
// the desktop app. They are built from the same records as Conversations,
// Turns, RunRecord and Changes and add no policy. Like those records they
// hold no tool arguments, tool results or file contents, and no reply
// text other than answers.
type (
	// ConversationsView lists the saved conversations of the workspace,
	// most recently updated first.
	ConversationsView struct {
		Version       int                `json:"version"`
		Conversations []ConversationItem `json:"conversations"`
	}
	// ConversationItem is one saved conversation.
	ConversationItem struct {
		ID      string    `json:"id"`
		State   string    `json:"state"` // outcome of the latest turn, or "unfinished"
		Updated time.Time `json:"updated"`
	}

	// ConversationView is one conversation with its turns in order. Each
	// field holds its text exactly, newlines included.
	ConversationView struct {
		Version int    `json:"version"`
		ID      string `json:"id"`
		// Machine is the saved selector: local, COMPUTER/WORKSPACE, or empty
		// for a conversation that never chose one.
		Machine   string         `json:"machine,omitempty"`
		Turns     []TurnItem     `json:"turns"`
		Subagents []SubagentItem `json:"subagents,omitzero"` // nil if unavailable; otherwise parent-first
		// Context is nil when the saved turns cannot be measured.
		Context *ContextUsage `json:"context,omitempty"`
	}
	// ContextUsage is how much of the context limit the earlier turns take
	// up in the next continuation. Past the limit a continuation is refused
	// unless masking old tool results relieves it.
	ContextUsage struct {
		Bytes int `json:"bytes"`
		Limit int `json:"limit"`
	}
	// TurnItem is one prompt with its steering and answer. Outputs are the
	// files the run attached to its reply, without paths; ReadReplyFile reads
	// one by its position.
	TurnItem struct {
		Progress            *RunProgress         `json:"progress,omitempty"`
		RunID               string               `json:"run_id"`
		StartedAt           time.Time            `json:"started_at,omitzero"` // zero from hosts that do not report it
		Prompt              string               `json:"prompt"`
		Attachments         []AttachmentItem     `json:"attachments,omitempty"`
		Outputs             ReplyFiles           `json:"outputs,omitempty"`
		Steering            []SteeringItem       `json:"steering"`
		Outcome             string               `json:"outcome"`           // a run outcome, a recovery disposition or "unfinished"
		Failure             string               `json:"failure,omitempty"` // safe reason a run did not complete
		Answer              string               `json:"answer"`
		CommentaryEnds      []int                `json:"commentary_ends,omitempty"`
		ElapsedMS           *int64               `json:"elapsed_ms,omitempty"`
		Activity            []string             `json:"activity,omitempty"` // the distinct tools of ActivitySummary
		ActivitySummary     []ActivityItem       `json:"activity_summary,omitempty"`
		ChangedPaths        []string             `json:"changed_paths,omitempty"` // files the turn wrote with its tools, sorted and bounded
		ProjectSession      *ProjectSessionItem  `json:"project_session,omitempty"`
		ProjectSessions     []ProjectSessionItem `json:"project_sessions,omitempty"`
		ProjectSessionReply bool                 `json:"project_session_reply,omitempty"`
		// ProjectWork lists the work an assistant's main chat turn started.
		ProjectWork []ProjectWorkItem `json:"project_work,omitempty"`
	}
	// RunProgress describes the current operation without its arguments or output.
	RunProgress struct {
		Tool         string    `json:"tool,omitempty"`
		Action       string    `json:"action,omitempty"`
		Requesting   bool      `json:"requesting,omitempty"`
		LastActivity time.Time `json:"last_activity"`
	}
	// ActivityItem counts a turn's operations with one tool and action, in
	// order of first use. An unknown one never settled or may have taken
	// effect; it is not among the failed. The rest succeeded. Action is a
	// fixed name, set only for desktop operations of newer runs.
	ActivityItem struct {
		Tool    string `json:"tool"`
		Action  string `json:"action,omitempty"`
		Count   int    `json:"count"`
		Failed  int    `json:"failed"`
		Unknown int    `json:"unknown"`
	}
	// AttachmentItem is a file sent with a prompt, as stored at Path, or one
	// attached to a reply, which has no Path.
	AttachmentItem struct {
		Name  string `json:"name"`
		MIME  string `json:"mime"`
		Size  int64  `json:"size"`
		Path  string `json:"path"`
		Image bool   `json:"image"` // the model was sent the image itself; for a reply, it can be shown as an image
	}
	// ProjectWorkItem is one assignment started from an assistant's main chat.
	ProjectWorkItem struct {
		ProjectID      string `json:"project_id"`
		ProjectName    string `json:"project_name"`
		Workspace      string `json:"workspace"` // the checkout the work ran in
		ConversationID string `json:"conversation_id"`
		RunID          string `json:"run_id"`
		Outcome        string `json:"outcome"` // completed, failed, cancelled, running, or unknown
	}
	// ProjectSessionItem is the separate work session started by a project chat turn.
	ProjectSessionItem struct {
		ConversationID string `json:"conversation_id"`
		RunID          string `json:"run_id"`
		Outcome        string `json:"outcome"` // completed, failed, cancelled, running, or unknown
	}
	// SteeringItem is one steering message of a turn.
	SteeringItem struct {
		State   string `json:"state"` // pending, delivered or undelivered
		Content string `json:"content"`
	}

	// RunView is the work history of one run.
	RunView struct {
		Version int     `json:"version"`
		Run     RunItem `json:"run"`
	}
	// RunItem mirrors RunRecord. Outcome is empty for a run without a
	// terminal outcome: then Recovery holds its recovery decision, or is
	// nil when none is recorded yet (Live tells whether it still runs).
	RunItem struct {
		RunID          string        `json:"run_id"`
		ConversationID string        `json:"conversation_id"`
		State          string        `json:"state"` // the last stored state
		Outcome        string        `json:"outcome"`
		Live           bool          `json:"live"`
		Initiator      string        `json:"initiator"`
		Workspace      string        `json:"workspace"`
		Provider       string        `json:"provider"`
		Upstream       string        `json:"upstream"`
		Model          string        `json:"model"`
		StartedAt      time.Time     `json:"started_at"`
		FinishedAt     *time.Time    `json:"finished_at"`
		Tools          bool          `json:"tools"` // an agent run; false is a text-only run
		Retained       bool          `json:"retained"`
		FollowsRunID   string        `json:"follows_run_id"`
		SideOf         string        `json:"side_of"`
		SideKind       string        `json:"side_kind"`
		HandoffOf      string        `json:"handoff_of"`
		DelegatedBy    string        `json:"delegated_by"`
		Depth          int           `json:"depth"`
		LegacyGrant    *LegacyGrant  `json:"legacy_grant"` // history of a run recorded before ADR 0011; enables nothing
		Requests       []RequestItem `json:"requests"`
		Operations     []OpItem      `json:"operations"`
		Changes        []ChangeItem  `json:"changes"`
		Calls          []CallItem    `json:"calls"`
		Steering       []SteerMeta   `json:"steering"`
		Children       []ChildItem   `json:"children"`
		Recovery       *RecoveryItem `json:"recovery"`
	}
	// LegacyGrant is the stored grant of a run recorded before ADR 0011.
	LegacyGrant struct {
		ID      string `json:"id"`
		Mode    string `json:"mode"`
		Scope   string `json:"scope"`
		Root    string `json:"root"`
		Bounded bool   `json:"bounded"`
	}
	// RequestItem is a model request. A nil token count is missing, which
	// is not zero. Outcome is empty while unfinished.
	RequestItem struct {
		Seq          int64  `json:"seq"` // record order across requests, operations and changes
		ID           string `json:"id"`
		Number       int    `json:"number"`
		Outcome      string `json:"outcome"`
		Upstream     string `json:"upstream"`
		FinishReason string `json:"finish_reason"`
		InputTokens  *int64 `json:"input_tokens"`
		OutputTokens *int64 `json:"output_tokens"`
		CacheRead    *int64 `json:"cache_read"`
		CacheWrite   *int64 `json:"cache_write"`
	}
	// OpItem is a tool operation. Outcome is empty while unsettled; Effect
	// "unknown" means it may or may not have taken effect.
	OpItem struct {
		Seq         int64  `json:"seq"`
		ID          string `json:"id"`
		RequestID   string `json:"request_id"`
		CallID      string `json:"call_id"`
		Tool        string `json:"tool"`
		Decision    string `json:"decision"`
		Outcome     string `json:"outcome"`
		Effect      string `json:"effect"`
		ShellStatus string `json:"shell_status"`
		ExitCode    *int   `json:"exit_code"`
	}
	// ChangeItem is a confirmed workspace change. Before is nil for a
	// created file.
	ChangeItem struct {
		Seq         int64       `json:"seq"`
		OperationID string      `json:"operation_id"`
		Path        string      `json:"path"`
		Created     bool        `json:"created"`
		Before      *DigestItem `json:"before"`
		After       DigestItem  `json:"after"`
	}
	// DigestItem identifies file content.
	DigestItem struct {
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	// CallItem is a call of a committed reply with its derived state:
	// confirmed, unknown, not_started or refused.
	CallItem struct {
		Position    int    `json:"position"`
		CallID      string `json:"call_id"`
		Tool        string `json:"tool"`
		State       string `json:"state"`
		OperationID string `json:"operation_id"`
		Path        string `json:"path"`
	}
	// SteerMeta is a steering message of the run, without its text.
	SteerMeta struct {
		ID        string `json:"id"`
		State     string `json:"state"`
		RequestID string `json:"request_id"`
	}
	// ChildItem is a delegated child run. Outcome is empty while it runs.
	ChildItem struct {
		RunID   string `json:"run_id"`
		Depth   int    `json:"depth"`
		Outcome string `json:"outcome"`
		Notice  string `json:"notice"`
	}
	// RecoveryItem is the recovery decision of a run that ended without a
	// terminal outcome.
	RecoveryItem struct {
		Disposition string `json:"disposition"` // interrupted or stopped
		Confirmed   int    `json:"confirmed"`
		Unknown     int    `json:"unknown"`
		NotStarted  int    `json:"not_started"`
	}

	// ChangesView lists the recorded changes of one workspace file, oldest
	// first.
	ChangesView struct {
		Version int              `json:"version"`
		Changes []PathChangeItem `json:"changes"`
	}
	// PathChangeItem is one change of the file by a run.
	PathChangeItem struct {
		RunID          string     `json:"run_id"`
		ConversationID string     `json:"conversation_id"`
		OperationID    string     `json:"operation_id"`
		Created        bool       `json:"created"`
		After          DigestItem `json:"after"`
		At             time.Time  `json:"at"`
	}
)

// ReadConversations is Conversations as a client read view.
func (rt *Runtime) ReadConversations(ctx context.Context) (ConversationsView, error) {
	rows, err := rt.Conversations(ctx)
	if err != nil {
		return ConversationsView{}, err
	}
	view := ConversationsView{Version: ReadVersion, Conversations: make([]ConversationItem, len(rows))}
	for i, r := range rows {
		view.Conversations[i] = ConversationItem{ID: r.ID, State: r.State, Updated: r.Updated.UTC()}
	}
	return view, nil
}

// ReadConversation is Turns of conversation id (or a unique prefix of at
// least four characters) as a client read view, with the full ID.
func (rt *Runtime) ReadConversation(ctx context.Context, id string) (ConversationView, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return ConversationView{}, err
	}
	defer func() { _ = store.Close() }()
	return readConversation(ctx, store, workspace, id)
}

func readConversation(ctx context.Context, store *history.Store, workspace, id string) (ConversationView, error) {
	id, turns, err := store.Transcript(ctx, workspace, id)
	if err != nil {
		return ConversationView{}, err
	}
	sessions, err := store.ProjectChatSessions(ctx, workspace, id, -1)
	if err != nil {
		return ConversationView{}, err
	}
	bySource := make(map[string][]ProjectSessionItem, len(sessions))
	for _, session := range sessions {
		bySource[session.SourceRunID] = append(bySource[session.SourceRunID], ProjectSessionItem{
			ConversationID: session.ConversationID, RunID: session.RunID, Outcome: session.Outcome,
		})
	}
	subagents, err := readSubagents(ctx, store, id)
	if err != nil {
		return ConversationView{}, err
	}
	usage, err := contextUsage(ctx, store, workspace, id)
	if err != nil {
		return ConversationView{}, err
	}
	machine, err := store.ConversationMachine(ctx, workspace, id)
	if err != nil {
		return ConversationView{}, err
	}
	view := ConversationView{Version: ReadVersion, ID: id, Machine: machine, Turns: make([]TurnItem, 0, len(turns)), Subagents: subagents, Context: usage}
	for i, t := range turns {
		if t.ProjectSessionReply && (t.Outcome != "completed" || strings.TrimSpace(t.Answer) == "") {
			continue // a failed attempt is not an assistant reply
		}
		steering := make([]SteeringItem, len(t.Steering))
		for j, s := range t.Steering {
			steering[j] = SteeringItem{State: s.State, Content: s.Content}
		}
		if t.ProjectChat {
			t.Prompt = projectChatMessage(t.Prompt)
		} else if i == 0 && t.ProjectWorkID != "" {
			if task := assignmentInstruction(t.Prompt, t.ProjectWorkID); task != "" {
				t.Prompt = task
			}
		}
		var files []AttachmentItem
		for _, f := range t.Attachments {
			files = append(files, AttachmentItem{Name: f.Name, MIME: f.MIME, Size: f.Size, Path: store.AttachmentPath(f), Image: f.Image()})
		}
		var summary []ActivityItem
		for _, a := range t.ActivitySummary {
			summary = append(summary, ActivityItem(a))
		}
		view.Turns = append(view.Turns, TurnItem{
			RunID: t.RunID, StartedAt: t.StartedAt.UTC(), Prompt: t.Prompt, Attachments: files, Outputs: replyFiles(t.Outputs), Steering: steering, Outcome: t.Outcome, Failure: t.Failure,
			Answer: t.Answer, CommentaryEnds: t.CommentaryEnds, ElapsedMS: t.ElapsedMS, Activity: t.Activity, ActivitySummary: summary, ChangedPaths: t.ChangedPaths,
			ProjectSession: firstProjectSession(bySource[t.RunID]), ProjectSessions: parallelProjectSessions(bySource[t.RunID]), ProjectSessionReply: t.ProjectSessionReply,
		})
	}
	if err := view.readProgress(ctx, store, workspace); err != nil {
		return ConversationView{}, err
	}
	return view, nil
}

func (view *ConversationView) readProgress(ctx context.Context, store *history.Store, workspace string) error {
	n := len(view.Turns)
	if n == 0 || view.Turns[n-1].Outcome != OutcomeUnfinished {
		return nil
	}
	last := &view.Turns[n-1]
	live, err := store.LiveRun(ctx, workspace, view.ID)
	if err != nil || live != last.RunID {
		return err
	}
	last.Progress, err = readRunProgress(ctx, store, live)
	return err
}

func readRunProgress(ctx context.Context, store *history.Store, live string) (*RunProgress, error) {
	p, err := store.RunProgress(ctx, live)
	if err != nil {
		return nil, err
	}
	return &RunProgress{Tool: p.Tool, Action: p.Action, Requesting: p.Requesting, LastActivity: p.LastActivity.UTC()}, nil
}

// contextUsage measures the saved turns of conversation id as Context does.
// A record that cannot be continued has no usage; it can still be read.
func contextUsage(ctx context.Context, store *history.Store, workspace, id string) (*ContextUsage, error) {
	turns, err := store.Show(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	sizes, err := inference.MeasureContext(priorTurns(store, turns))
	if _, ok := errors.AsType[*inference.InputError](err); ok {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, target, _, err := store.BoundTarget(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	usage := &ContextUsage{Limit: inference.DefaultContextBytes(target.Model)}
	for _, s := range sizes {
		usage.Bytes += s.Bytes
	}
	return usage, nil
}

// ReadRun is RunRecord as a client read view.
func (rt *Runtime) ReadRun(ctx context.Context, runID string) (RunView, error) {
	rec, err := rt.RunRecord(ctx, runID)
	if err != nil {
		return RunView{}, err
	}
	run := RunItem{
		RunID: rec.RunID, ConversationID: rec.ConversationID, State: rec.State, Outcome: rec.Outcome, Live: rec.Live,
		Initiator: rec.Initiator, Workspace: rec.Workspace, Provider: rec.Provider, Upstream: rec.Upstream, Model: rec.Model,
		StartedAt: rec.StartedAt.UTC(), Tools: rec.Tools, Retained: rec.Retained, FollowsRunID: rec.FollowsRunID,
		SideOf: rec.SideOf, SideKind: rec.SideKind, HandoffOf: rec.HandoffOf, DelegatedBy: rec.DelegatedBy, Depth: rec.Depth,
		Requests: []RequestItem{}, Operations: []OpItem{}, Changes: []ChangeItem{},
		Calls: make([]CallItem, len(rec.Calls)), Steering: make([]SteerMeta, len(rec.Steering)), Children: make([]ChildItem, len(rec.Children)),
	}
	if !rec.FinishedAt.IsZero() {
		at := rec.FinishedAt.UTC()
		run.FinishedAt = &at
	}
	if g := rec.LegacyGrant; g != nil {
		run.LegacyGrant = &LegacyGrant{ID: g.ID, Mode: g.Mode, Scope: g.Scope, Root: g.Root, Bounded: g.Bounded}
	}
	for _, e := range rec.Entries {
		switch {
		case e.Request != nil:
			r := e.Request
			run.Requests = append(run.Requests, RequestItem{
				Seq: e.Seq, ID: r.ID, Number: r.Number, Outcome: r.Outcome, Upstream: r.Upstream, FinishReason: r.FinishReason,
				InputTokens: r.Usage.Input, OutputTokens: r.Usage.Output, CacheRead: r.Usage.CacheRead, CacheWrite: r.Usage.CacheWrite,
			})
		case e.Operation != nil:
			o := e.Operation
			run.Operations = append(run.Operations, OpItem{
				Seq: e.Seq, ID: o.ID, RequestID: o.RequestID, CallID: o.CallID, Tool: o.Tool, Decision: o.Decision,
				Outcome: o.Outcome, Effect: o.Effect, ShellStatus: o.ShellStatus, ExitCode: o.ExitCode,
			})
		case e.Change != nil:
			c := e.Change
			run.Changes = append(run.Changes, ChangeItem{
				Seq: e.Seq, OperationID: c.OperationID, Path: c.Path, Created: c.Created, Before: digestItem(c.Before), After: *digestItem(&c.After),
			})
		}
	}
	for i, c := range rec.Calls {
		run.Calls[i] = CallItem{Position: c.Position, CallID: c.CallID, Tool: c.Tool, State: c.State, OperationID: c.OperationID, Path: c.Path}
	}
	for i, s := range rec.Steering {
		run.Steering[i] = SteerMeta{ID: s.ID, State: s.State, RequestID: s.RequestID}
	}
	for i, c := range rec.Children {
		run.Children[i] = ChildItem{RunID: c.RunID, Depth: c.Depth, Outcome: c.Outcome, Notice: c.Notice}
	}
	if r := rec.Recovery; r != nil {
		run.Recovery = &RecoveryItem{Disposition: r.Disposition, Confirmed: r.Confirmed, Unknown: r.Unknown, NotStarted: r.NotStarted}
	}
	return RunView{Version: ReadVersion, Run: run}, nil
}

// ReadChanges is Changes of the workspace file at path as a client read
// view.
func (rt *Runtime) ReadChanges(ctx context.Context, path string) (ChangesView, error) {
	changes, err := rt.Changes(ctx, path)
	if err != nil {
		return ChangesView{}, err
	}
	view := ChangesView{Version: ReadVersion, Changes: make([]PathChangeItem, len(changes))}
	for i, c := range changes {
		view.Changes[i] = PathChangeItem{
			RunID: c.RunID, ConversationID: c.ConversationID, OperationID: c.OperationID,
			Created: c.Created, After: *digestItem(&c.After), At: c.At.UTC(),
		}
	}
	return view, nil
}

func digestItem(d *Digest) *DigestItem {
	if d == nil {
		return nil
	}
	return &DigestItem{SHA256: d.SHA256, Size: d.Size}
}

func firstProjectSession(items []ProjectSessionItem) *ProjectSessionItem {
	if len(items) == 0 {
		return nil
	}
	return &items[0]
}

func parallelProjectSessions(items []ProjectSessionItem) []ProjectSessionItem {
	if len(items) < 2 {
		return nil
	}
	return items
}
