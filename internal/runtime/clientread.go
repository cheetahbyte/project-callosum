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

type (
	ConversationsView struct {
		Version       int                `json:"version"`
		Conversations []ConversationItem `json:"conversations"`
	}
	ConversationItem struct {
		ID      string    `json:"id"`
		State   string    `json:"state"`
		Updated time.Time `json:"updated"`
	}

	ConversationView struct {
		Version   int            `json:"version"`
		ID        string         `json:"id"`
		Machine   string         `json:"machine,omitempty"`
		Turns     []TurnItem     `json:"turns"`
		Subagents []SubagentItem `json:"subagents,omitzero"`
		Context   *ContextUsage  `json:"context,omitempty"`
	}
	ContextUsage struct {
		Bytes int `json:"bytes"`
		Limit int `json:"limit"`
	}
	TurnItem struct {
		Progress            *RunProgress         `json:"progress,omitempty"`
		RunID               string               `json:"run_id"`
		StartedAt           time.Time            `json:"started_at,omitzero"`
		Prompt              string               `json:"prompt"`
		Notification        bool                 `json:"notification,omitempty"`
		Attachments         []AttachmentItem     `json:"attachments,omitempty"`
		Outputs             ReplyFiles           `json:"outputs,omitempty"`
		Steering            []SteeringItem       `json:"steering"`
		Outcome             string               `json:"outcome"`
		Failure             string               `json:"failure,omitempty"`
		Answer              string               `json:"answer"`
		CommentaryEnds      []int                `json:"commentary_ends,omitempty"`
		ElapsedMS           *int64               `json:"elapsed_ms,omitempty"`
		Activity            []string             `json:"activity,omitempty"`
		ActivitySummary     []ActivityItem       `json:"activity_summary,omitempty"`
		ChangedPaths        []string             `json:"changed_paths,omitempty"`
		ProjectSession      *ProjectSessionItem  `json:"project_session,omitempty"`
		ProjectSessions     []ProjectSessionItem `json:"project_sessions,omitempty"`
		ProjectSessionReply bool                 `json:"project_session_reply,omitempty"`
		ProjectWork         []ProjectWorkItem    `json:"project_work,omitempty"`
	}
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
	AttachmentItem struct {
		Name  string `json:"name"`
		MIME  string `json:"mime"`
		Size  int64  `json:"size"`
		Path  string `json:"path"`
		Image bool   `json:"image"`
	}
	ProjectWorkItem struct {
		ProjectID      string `json:"project_id"`
		ProjectName    string `json:"project_name"`
		Workspace      string `json:"workspace"`
		ConversationID string `json:"conversation_id"`
		RunID          string `json:"run_id"`
		Outcome        string `json:"outcome"`
	}
	ProjectSessionItem struct {
		ConversationID string `json:"conversation_id"`
		RunID          string `json:"run_id"`
		Outcome        string `json:"outcome"`
	}
	SteeringItem struct {
		State        string `json:"state"`
		Content      string `json:"content"`
		Notification bool   `json:"notification,omitempty"`
	}

	RunView struct {
		Version int     `json:"version"`
		Run     RunItem `json:"run"`
	}
	RunItem struct {
		RunID          string        `json:"run_id"`
		ConversationID string        `json:"conversation_id"`
		State          string        `json:"state"`
		Outcome        string        `json:"outcome"`
		Live           bool          `json:"live"`
		Initiator      string        `json:"initiator"`
		Workspace      string        `json:"workspace"`
		Provider       string        `json:"provider"`
		Upstream       string        `json:"upstream"`
		Model          string        `json:"model"`
		StartedAt      time.Time     `json:"started_at"`
		FinishedAt     *time.Time    `json:"finished_at"`
		Tools          bool          `json:"tools"`
		Retained       bool          `json:"retained"`
		FollowsRunID   string        `json:"follows_run_id"`
		SideOf         string        `json:"side_of"`
		SideKind       string        `json:"side_kind"`
		HandoffOf      string        `json:"handoff_of"`
		DelegatedBy    string        `json:"delegated_by"`
		Depth          int           `json:"depth"`
		LegacyGrant    *LegacyGrant  `json:"legacy_grant"`
		Requests       []RequestItem `json:"requests"`
		Operations     []OpItem      `json:"operations"`
		Changes        []ChangeItem  `json:"changes"`
		Calls          []CallItem    `json:"calls"`
		Steering       []SteerMeta   `json:"steering"`
		Children       []ChildItem   `json:"children"`
		Recovery       *RecoveryItem `json:"recovery"`
	}
	LegacyGrant struct {
		ID      string `json:"id"`
		Mode    string `json:"mode"`
		Scope   string `json:"scope"`
		Root    string `json:"root"`
		Bounded bool   `json:"bounded"`
	}
	RequestItem struct {
		Seq          int64  `json:"seq"`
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
	ChangeItem struct {
		Seq         int64       `json:"seq"`
		OperationID string      `json:"operation_id"`
		Path        string      `json:"path"`
		Created     bool        `json:"created"`
		Before      *DigestItem `json:"before"`
		After       DigestItem  `json:"after"`
	}
	DigestItem struct {
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	CallItem struct {
		Position    int    `json:"position"`
		CallID      string `json:"call_id"`
		Tool        string `json:"tool"`
		State       string `json:"state"`
		OperationID string `json:"operation_id"`
		Path        string `json:"path"`
	}
	SteerMeta struct {
		ID           string `json:"id"`
		State        string `json:"state"`
		RequestID    string `json:"request_id"`
		Notification bool   `json:"notification,omitempty"`
	}
	ChildItem struct {
		RunID   string `json:"run_id"`
		Depth   int    `json:"depth"`
		Outcome string `json:"outcome"`
		Notice  string `json:"notice"`
	}
	RecoveryItem struct {
		Disposition string `json:"disposition"`
		Confirmed   int    `json:"confirmed"`
		Unknown     int    `json:"unknown"`
		NotStarted  int    `json:"not_started"`
	}

	ChangesView struct {
		Version int              `json:"version"`
		Changes []PathChangeItem `json:"changes"`
	}
	PathChangeItem struct {
		RunID          string     `json:"run_id"`
		ConversationID string     `json:"conversation_id"`
		OperationID    string     `json:"operation_id"`
		Created        bool       `json:"created"`
		After          DigestItem `json:"after"`
		At             time.Time  `json:"at"`
	}
)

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
			continue
		}
		steering := make([]SteeringItem, len(t.Steering))
		for j, s := range t.Steering {
			steering[j] = SteeringItem{State: s.State, Content: s.Content, Notification: s.Notification}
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
			RunID: t.RunID, StartedAt: t.StartedAt.UTC(), Prompt: t.Prompt, Notification: t.Notification, Attachments: files, Outputs: replyFiles(t.Outputs), Steering: steering, Outcome: t.Outcome, Failure: t.Failure,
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

func contextUsage(ctx context.Context, store *history.Store, workspace, id string) (*ContextUsage, error) {
	turns, err := store.ContextTurns(ctx, workspace, id)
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
	_, model, window, err := store.ContextTarget(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	usage := &ContextUsage{Limit: savedContextLimit(model, window)}
	for _, s := range sizes {
		usage.Bytes += s.Bytes
	}
	return usage, nil
}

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
		run.Steering[i] = SteerMeta{ID: s.ID, State: s.State, RequestID: s.RequestID, Notification: s.Notification}
	}
	for i, c := range rec.Children {
		run.Children[i] = ChildItem{RunID: c.RunID, Depth: c.Depth, Outcome: c.Outcome, Notice: c.Notice}
	}
	if r := rec.Recovery; r != nil {
		run.Recovery = &RecoveryItem{Disposition: r.Disposition, Confirmed: r.Confirmed, Unknown: r.Unknown, NotStarted: r.NotStarted}
	}
	return RunView{Version: ReadVersion, Run: run}, nil
}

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
