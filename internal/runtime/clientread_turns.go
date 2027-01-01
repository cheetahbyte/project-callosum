package runtime

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	turnResultPreview = 8 << 10
	turnArguments     = 64 << 10
	turnPageBytes     = 4 << 20
)

var ErrOperationNotFound = errors.New("no such tool operation in this run")

type (
	TurnsPageView struct {
		Version int          `json:"version"`
		ID      string       `json:"id"`
		Turns   []TurnDetail `json:"turns"`
		Next    int64        `json:"next,omitempty"`
	}
	TurnDetail struct {
		TurnItem
		Position  int64            `json:"position"`
		Retained  bool             `json:"retained"`
		Compacted bool             `json:"compacted,omitempty"`
		Steering  []SteeringDetail `json:"steering"`
		Replies   []ReplyDetail    `json:"replies"`
	}
	SteeringDetail struct {
		SteeringItem
		RequestID string `json:"request_id,omitempty"`
	}
	ReplyDetail struct {
		RequestID string       `json:"request_id"`
		Text      string       `json:"text,omitempty"`
		Calls     []CallDetail `json:"calls,omitempty"`
	}
	CallDetail struct {
		OperationID      string        `json:"operation_id,omitempty"`
		Tool             string        `json:"tool"`
		State            string        `json:"state"`
		Outcome          string        `json:"outcome,omitempty"`
		Effect           string        `json:"effect,omitempty"`
		ChangedPath      string        `json:"changed_path,omitempty"`
		ShellStatus      string        `json:"shell_status,omitempty"`
		ExitCode         *int          `json:"exit_code,omitempty"`
		Arguments        string        `json:"arguments,omitempty"`
		ArgumentsOmitted bool          `json:"arguments_omitted,omitempty"`
		Result           *ResultDetail `json:"result,omitempty"`
	}
	ResultDetail struct {
		Content   string `json:"content"`
		Bytes     int    `json:"bytes"`
		Truncated bool   `json:"truncated,omitempty"`
		IsError   bool   `json:"is_error,omitempty"`
	}
	OperationView struct {
		Version int        `json:"version"`
		Call    CallDetail `json:"call"`
	}
	ConversationContextView struct {
		Version      int                 `json:"version"`
		ID           string              `json:"id"`
		Bytes        int                 `json:"bytes"`
		Limit        int                 `json:"limit"`
		WindowTokens int                 `json:"window_tokens,omitempty"`
		User         int                 `json:"user"`
		Assistant    int                 `json:"assistant"`
		Calls        int                 `json:"calls"`
		Results      int                 `json:"results"`
		Images       int                 `json:"images"`
		Masked       int                 `json:"masked"`
		MaskedBytes  int                 `json:"masked_bytes"`
		LastRequest  *ContextRequestView `json:"last_request,omitempty"`
	}
	ContextRequestView struct {
		Input      int64 `json:"input"`
		CacheRead  int64 `json:"cache_read"`
		CacheWrite int64 `json:"cache_write"`
	}
	HandoffRecordView struct {
		Version int    `json:"version"`
		ID      string `json:"id"`
		Record  string `json:"record"`
	}
)

func (rt *Runtime) ReadTurnsPage(ctx context.Context, id string, before int64, limit int) (TurnsPageView, error) {
	view := TurnsPageView{Version: ReadVersion, Turns: []TurnDetail{}}
	err := rt.withConversation(ctx, id, func(store *history.Store, root string) error {
		conversation, err := readConversation(ctx, store, root, id)
		if err != nil {
			return err
		}
		saved, err := store.Show(ctx, root, id)
		if err != nil {
			return err
		}
		compacted, err := store.CompactedRuns(ctx, conversation.ID)
		if err != nil {
			return err
		}
		work := make(map[string]history.Turn, len(saved))
		for _, t := range saved {
			work[t.RunID] = t
		}
		view.ID = conversation.ID
		end := int64(len(conversation.Turns))
		if before > 0 {
			end = min(end, before-1)
		}
		size := 0
		var page []TurnDetail
		for i := end - 1; i >= 0 && len(page) < limit; i-- {
			t, n := turnDetail(conversation.Turns[i], work[conversation.Turns[i].RunID], turnPageBytes)
			if len(page) > 0 && size+n > turnPageBytes {
				break
			}
			t.Position, t.Compacted = i+1, compacted[t.RunID]
			size += n
			page = append(page, t)
		}
		for i := len(page) - 1; i >= 0; i-- {
			view.Turns = append(view.Turns, page[i])
		}
		if len(page) > 0 && view.Turns[0].Position > 1 {
			view.Next = view.Turns[0].Position
		}
		return nil
	})
	return view, err
}

func turnDetail(item TurnItem, saved history.Turn, budget int) (TurnDetail, int) {
	out := TurnDetail{TurnItem: item, Retained: saved.Retained, Steering: make([]SteeringDetail, len(saved.Steering)), Replies: make([]ReplyDetail, 0, len(saved.Replies))}
	size := len(item.Prompt) + len(item.Answer)
	for i, s := range saved.Steering {
		out.Steering[i] = SteeringDetail{SteeringItem: SteeringItem{State: s.State, Content: s.Content, Notification: s.Notification}, RequestID: s.RequestID}
		size += len(s.Content)
	}
	for _, r := range saved.Replies {
		reply := ReplyDetail{RequestID: r.RequestID, Text: r.Text}
		size += len(r.Text)
		for _, c := range r.Calls {
			room := max(budget-size, 0)
			call, n := callDetail(c, min(turnArguments, room), min(turnResultPreview, room))
			size += n
			reply.Calls = append(reply.Calls, call)
		}
		out.Replies = append(out.Replies, reply)
	}
	return out, size
}

func callDetail(c history.Call, maxArguments, maxResult int) (CallDetail, int) {
	out := CallDetail{
		OperationID: c.OperationID, Tool: c.Tool, State: c.State, Outcome: c.Outcome, Effect: c.Effect,
		ChangedPath: c.Path, ShellStatus: c.ShellStatus, ExitCode: c.ExitCode,
	}
	if len(c.Arguments) <= maxArguments {
		out.Arguments = string(c.Arguments)
	} else {
		out.ArgumentsOmitted = true
	}
	if c.Result != nil {
		text := c.Result.Content
		if len(text) > maxResult {
			for maxResult > 0 && !utf8.RuneStart(text[maxResult]) {
				maxResult--
			}
			text = text[:maxResult]
		}
		out.Result = &ResultDetail{Content: text, Bytes: len(c.Result.Content), Truncated: len(text) < len(c.Result.Content), IsError: c.Result.IsError}
		return out, len(out.Arguments) + len(text)
	}
	return out, len(out.Arguments)
}

func (rt *Runtime) ReadOperation(ctx context.Context, runID, operationID string) (OperationView, error) {
	view := OperationView{Version: ReadVersion}
	store, err := rt.openStore(ctx)
	if err != nil {
		return view, err
	}
	defer func() { _ = store.Close() }()
	replies, err := store.RunReplies(ctx, runID)
	if err != nil {
		return view, err
	}
	for _, r := range replies {
		for _, c := range r.Calls {
			if c.OperationID == operationID {
				view.Call, _ = callDetail(c, turnPageBytes, turnPageBytes)
				return view, nil
			}
		}
	}
	return view, ErrOperationNotFound
}

func (rt *Runtime) ReadContext(ctx context.Context, id string) (ConversationContextView, error) {
	view := ConversationContextView{Version: ReadVersion}
	err := rt.withConversation(ctx, id, func(store *history.Store, root string) error {
		turns, err := store.ContextTurns(ctx, root, id)
		if err != nil {
			return err
		}
		resolved, model, window, err := store.ContextTarget(ctx, root, id)
		if err != nil {
			return err
		}
		parts, err := inference.BreakdownContext(priorTurns(store, turns))
		if err != nil {
			return err
		}
		view.ID, view.Limit, view.WindowTokens = resolved, savedContextLimit(model, window), window
		view.User, view.Assistant, view.Calls, view.Results, view.Images = parts.User, parts.Assistant, parts.Calls, parts.Results, parts.Images
		view.Masked, view.MaskedBytes = parts.Masked, parts.MaskedBytes
		view.Bytes = parts.User + parts.Assistant + parts.Calls + parts.Results + parts.Images
		if n := len(turns); n > 0 && turns[n-1].Checkpoint != "" {
			return nil
		}
		usage, ok, err := store.LatestUsage(ctx, resolved)
		if err != nil || !ok {
			return err
		}
		view.LastRequest = &ContextRequestView{Input: tokens(usage.Input), CacheRead: tokens(usage.CacheRead), CacheWrite: tokens(usage.CacheWrite)}
		return nil
	})
	return view, err
}

func tokens(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func (rt *Runtime) ReadHandoffRecord(ctx context.Context, id string) (HandoffRecordView, error) {
	view := HandoffRecordView{Version: ReadVersion}
	err := rt.withConversation(ctx, id, func(store *history.Store, root string) error {
		resolved, err := store.Resolve(ctx, root, id)
		if err != nil {
			return err
		}
		view.ID = resolved
		view.Record, _, err = store.HandoffRecord(ctx, root, resolved)
		return err
	})
	return view, err
}

func (rt *Runtime) ReadConversationSubagents(ctx context.Context, id string) ([]SubagentItem, error) {
	var out []SubagentItem
	err := rt.withConversation(ctx, id, func(store *history.Store, _ string) error {
		var err error
		out, err = readSubagents(ctx, store, id)
		return err
	})
	return out, err
}

func (rt *Runtime) withConversation(ctx context.Context, id string, read func(*history.Store, string) error) error {
	if strings.TrimSpace(id) == "" {
		return ErrConversationNotFound
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	root, _, err := store.ConversationPlacement(ctx, id)
	if err != nil {
		return err
	}
	return read(store, root)
}
