package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/project-callosum/client"
)

const (
	// callosumTurnSpan is the distance between the positions of two turns. The
	// first position of a turn is its prompt's, whether it has one or not.
	callosumTurnSpan   = int64(1) << 32
	callosumUnfinished = "unfinished"
	callosumListPage   = 100
	callosumTurnPage   = 16
)

type callosumSource struct {
	load   func(before int64, limit int) (client.TurnsPage, error)
	loaded bool
	last   client.DetailedTurn
	count  int64
	turns  map[int64]client.DetailedTurn
}

// callosumHistory is the history of conversation id for one page load. An
// empty id is a new conversation, which has none. It reads conversations of
// any workspace: id must come from resolveCallosumResume or a started run.
func callosumHistory(ctx context.Context, c *client.Client, id string) historySource {
	return &callosumSource{load: func(before int64, limit int) (client.TurnsPage, error) {
		if id == "" {
			return client.TurnsPage{}, nil
		}
		return c.Turns(ctx, id, client.TurnsOptions{Before: before, Limit: limit})
	}}
}

func (h *callosumSource) fetch(before int64) ([]client.DetailedTurn, error) {
	page, err := h.load(before, callosumTurnPage)
	if err != nil {
		return nil, err
	}
	h.turns = make(map[int64]client.DetailedTurn, len(page.Turns))
	for _, t := range page.Turns {
		h.turns[t.Position] = t
	}
	return page.Turns, nil
}

func (h *callosumSource) ensure() error {
	if h.loaded {
		return nil
	}
	turns, err := h.fetch(0)
	if err != nil {
		return err
	}
	if n := len(turns); n > 0 {
		h.last = turns[n-1]
		h.count = h.last.Position
	}
	h.loaded = true
	return nil
}

func (h *callosumSource) turn(n int64, ahead bool) (*client.DetailedTurn, error) {
	if t, ok := h.turns[n]; ok {
		return &t, nil
	}
	before := []int64{n + 1}
	if ahead {
		before = []int64{min(n+callosumTurnPage, h.count+1), n + 1}
	}
	for _, b := range before {
		if _, err := h.fetch(b); err != nil {
			return nil, err
		}
		if t, ok := h.turns[n]; ok {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("the host did not return turn %d of the conversation", n)
}

func (h *callosumSource) turnAt(pos int64) int64 {
	return min(max(pos/callosumTurnSpan, 1), h.count+1)
}

func (h *callosumSource) Start() int64 {
	if !h.loaded {
		return 0
	}
	return callosumTurnSpan
}

func (h *callosumSource) End() int64 {
	if !h.loaded {
		return math.MaxInt64
	}
	if h.count > 0 && h.last.Outcome == callosumUnfinished {
		return h.count*callosumTurnSpan + 1
	}
	return (h.count + 1) * callosumTurnSpan
}

func (h *callosumSource) Before(end int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error) {
	if err := h.ensure(); err != nil {
		return nil, end, err
	}
	var out []terminalapi.HistoryRecord
	size := 0
	for n := min(h.turnAt(end), h.count); n >= 1; n-- {
		t, err := h.turn(n, false)
		if err != nil {
			return nil, end, err
		}
		for _, r := range slices.Backward(callosumRecords(t, n*callosumTurnSpan)) {
			if r.Pos >= end {
				continue
			}
			out = append(out, r)
			size += callosumRecordBytes(r)
			if r.Boundary && size >= maxBytes {
				slices.Reverse(out)
				return out, r.Pos, nil
			}
		}
	}
	slices.Reverse(out)
	return out, min(end, h.Start()), nil
}

func (h *callosumSource) From(start, limit int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error) {
	if start >= limit {
		return nil, start, nil
	}
	if err := h.ensure(); err != nil {
		return nil, start, err
	}
	stop := min(limit, h.End())
	var out []terminalapi.HistoryRecord
	size := 0
	for n := h.turnAt(start); n <= h.count && n*callosumTurnSpan < stop; n++ {
		t, err := h.turn(n, true)
		if err != nil {
			return nil, start, err
		}
		for _, r := range callosumRecords(t, n*callosumTurnSpan) {
			if r.Pos < start {
				continue
			}
			if r.Pos >= stop {
				return out, stop, nil
			}
			if r.Boundary && len(out) > 0 && size >= maxBytes {
				return out, r.Pos, nil
			}
			out = append(out, r)
			size += callosumRecordBytes(r)
		}
	}
	return out, stop, nil
}

func callosumRecordBytes(r terminalapi.HistoryRecord) int {
	size := 0
	if r.Message == nil {
		return 0
	}
	for _, b := range r.Message.Blocks {
		size += len(b.Text) + len(b.Args)
	}
	return size
}

func callosumRecords(t *client.DetailedTurn, pos int64) []terminalapi.HistoryRecord {
	var out []terminalapi.HistoryRecord
	put := func(m *core.Message) {
		if len(m.Blocks) > 0 {
			out = append(out, terminalapi.HistoryRecord{Pos: pos, Boundary: m.Role != core.RoleTool, Message: m})
		}
		pos++
	}
	add := func(role core.Role, text string) { put(&core.Message{Role: role, Blocks: callosumText(text)}) }
	receive := func(text string, notification bool) {
		role := core.RoleUser
		if notification {
			role = core.RoleAssistant
		}
		add(role, text)
	}
	steer := func(s client.SavedSteering) {
		receive(s.Content, s.Notification)
		if s.State == "undelivered" {
			add(core.RoleAssistant, "*The message above was not delivered.*")
		}
	}
	receive(t.Prompt, t.Notification)
	if t.Outcome == callosumUnfinished {
		return out
	}
	if t.Retained && len(t.Replies) > 0 {
		callosumReplies(t, put, steer)
	} else {
		for _, s := range t.Steering {
			steer(s)
		}
		callosumSummary(t, add)
	}
	if t.Outcome != "completed" {
		note := "*Run " + t.Outcome + ".*"
		if t.Failure != "" {
			note += " " + t.Failure
		}
		add(core.RoleAssistant, note)
	}
	if t.Compacted {
		out = append(out, terminalapi.HistoryRecord{Pos: pos, Boundary: true, Compacted: true})
	}
	return out
}

func callosumSummary(t *client.DetailedTurn, add func(core.Role, string)) {
	add(core.RoleAssistant, callosumActivity(t))
	from := 0
	for _, end := range t.CommentaryEnds {
		if end <= from || end >= len(t.Answer) || !utf8.RuneStart(t.Answer[end]) {
			continue
		}
		add(core.RoleAssistant, t.Answer[from:end])
		from = end
	}
	add(core.RoleAssistant, t.Answer[from:])
}

func callosumText(text string) []core.Block {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return []core.Block{{Type: core.BlockText, Text: text}}
}

func callosumReplies(t *client.DetailedTurn, put func(*core.Message), steer func(client.SavedSteering)) {
	steering, rest := slices.Clone(t.Steering), t.Answer
	for _, reply := range t.Replies {
		steering = slices.DeleteFunc(steering, func(s client.SavedSteering) bool {
			mine := s.RequestID != "" && s.RequestID == reply.RequestID
			if mine {
				steer(s)
			}
			return mine
		})
		rest = strings.TrimPrefix(rest, reply.Text)
		m := &core.Message{Role: core.RoleAssistant, Blocks: callosumText(reply.Text)}
		var results []*core.Message
		for i := range reply.Calls {
			c := &reply.Calls[i]
			id := c.OperationID
			if id != "" {
				id = t.RunID + "/" + id
			} else {
				id = fmt.Sprintf("%s/%s/%d", t.RunID, reply.RequestID, i)
			}
			call, result := callosumSavedCall(id, c)
			m.Blocks, results = append(m.Blocks, call), append(results, result)
		}
		put(m)
		for _, r := range results {
			put(r)
		}
	}
	for _, s := range steering {
		steer(s)
	}
	put(&core.Message{Role: core.RoleAssistant, Blocks: callosumText(rest)})
}

func callosumSavedCall(id string, saved *client.SavedCall) (core.Block, *core.Message) {
	c := callosumCall{path: saved.ChangedPath, tool: client.Tool{
		OperationID: id, Name: saved.Tool, Phase: client.ToolFinished, Outcome: saved.Outcome,
		ShellStatus: saved.ShellStatus, ExitCode: saved.ExitCode,
	}}
	var problem string
	switch saved.State {
	case "unknown":
		c.tool.Phase = client.ToolUnsettled
		problem = c.problem()
	case "not_started":
		problem = "This call never started."
	case "refused":
		problem = "This call was refused before it ran."
	default:
		problem = c.problem()
	}
	call := c.block()
	if json.Valid([]byte(saved.Arguments)) {
		call.Args = json.RawMessage(saved.Arguments)
	}
	failed := problem != ""
	if r := saved.Result; r != nil {
		failed = failed || r.IsError
		c.stdout, c.cut = r.Content, r.Truncated
		if !r.IsError && !r.Truncated {
			c.readResult(r.Content)
		}
	}
	return *call, &core.Message{
		Role: core.RoleTool, CallID: call.CallID, ToolName: call.Name, IsError: failed,
		Blocks: []core.Block{{Type: core.BlockText, Text: c.output(problem)}},
	}
}

func (c *callosumCall) readResult(content string) {
	var r struct {
		Stdout, Stderr string
		Content        *string
		Truncated      bool
	}
	if json.Unmarshal([]byte(content), &r) != nil {
		return
	}
	switch {
	case c.tool.Name == "shell":
		c.stdout, c.stderr, c.cut = r.Stdout, r.Stderr, r.Truncated
	case c.tool.Name == "read" && r.Content != nil:
		c.stdout = *r.Content
	}
}

var _ resultControls = (*callosumSession)(nil)

func (s *callosumSession) ToolResult(ctx context.Context, callID string) (core.Block, *core.Message, error) {
	run, op, ok := strings.Cut(callID, "/")
	runs := []string{run}
	if !ok {
		op = callID
		s.mu.Lock()
		runs = slices.Clone(s.runs)
		s.mu.Unlock()
	}
	for _, id := range slices.Backward(runs) {
		saved, err := s.c.Operation(ctx, id, op)
		if client.IsCode(err, client.CodeUnknownRun) {
			continue
		}
		if err != nil {
			return core.Block{}, nil, fmt.Errorf("read the saved result: %w", err)
		}
		if saved.Result == nil {
			return core.Block{}, nil, nil
		}
		call, result := callosumSavedCall(callID, &saved)
		return call, result, nil
	}
	return core.Block{}, nil, nil
}

var _ resumeCatalog = (*callosumSession)(nil)

func (s *callosumSession) Sessions(ctx context.Context, dir string) ([]resumeSummary, error) {
	page, err := s.c.ListConversations(ctx, client.ConversationsOptions{Workspace: dir, Limit: callosumListPage})
	if err != nil {
		return nil, fmt.Errorf("list the saved conversations: %w", err)
	}
	rows := make([]resumeSummary, 0, len(page.Conversations))
	for _, c := range page.Conversations {
		if c.SideOf == "" {
			rows = append(rows, resumeSummary{ID: c.ID, FirstUser: c.Title, Modified: c.Updated})
		}
	}
	return rows, nil
}

func (s *callosumSession) keepRetention(ctx context.Context, id string) {
	page, err := s.c.Turns(ctx, id, client.TurnsOptions{Limit: 1})
	s.retain = err == nil && len(page.Turns) > 0 && page.Turns[len(page.Turns)-1].Retained
	text := ""
	switch {
	case err != nil:
		text = "Could not read whether this conversation keeps tool results, so new turns will not: " + err.Error()
	case !s.retain:
		text = "This conversation does not keep tool results between turns. Start a new one to keep them."
	}
	if text != "" {
		s.send(callosumEvent(core.Event{Kind: core.EvNotice, Text: text}))
	}
}

// callosumActivity sums up the tools of a turn, or is empty without any.
func callosumActivity(t *client.DetailedTurn) string {
	var parts []string
	for _, a := range t.Activity {
		name := a.Tool
		if a.Action != "" {
			name += " " + a.Action
		}
		part := fmt.Sprintf("`%s` ×%d", name, a.Count)
		var flaws []string
		if a.Failed > 0 {
			flaws = append(flaws, fmt.Sprintf("%d failed", a.Failed))
		}
		if a.Unknown > 0 {
			flaws = append(flaws, fmt.Sprintf("%d with unknown effect", a.Unknown))
		}
		if len(flaws) > 0 {
			part += " (" + strings.Join(flaws, ", ") + ")"
		}
		parts = append(parts, part)
	}
	if n := len(t.ChangedPaths); n > 0 {
		parts = append(parts, fmt.Sprintf("changed paths: %d", n))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Tools: " + strings.Join(parts, ", ")
}

// resolveCallosumResume returns the full ID of the conversation of dir that id
// names: "last" for the one active most recently, or a full conversation ID.
// An empty id stays empty and means a new conversation. It only lists
// conversations, and keeps one page of the list at a time.
func resolveCallosumResume(ctx context.Context, c *client.Client, dir, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	workspace, err := filepath.Abs(dir)
	if err == nil {
		workspace, err = filepath.EvalSymlinks(workspace)
	}
	if err != nil {
		return "", fmt.Errorf("resolve the workspace: %w", err)
	}
	if host := c.Host().Workspace; host != workspace {
		return "", fmt.Errorf("%w: it serves %s, not %s", client.ErrWrongHost, host, workspace)
	}
	return findCallosumConversation(workspace, id, func(after string) (client.ConversationsPage, error) {
		return c.ListConversations(ctx, client.ConversationsOptions{Workspace: workspace, Limit: callosumListPage, After: after})
	})
}

// findCallosumConversation looks for id in the pages of list, newest first. A
// page may be empty and still have a next one.
func findCallosumConversation(workspace, id string, list func(after string) (client.ConversationsPage, error)) (string, error) {
	for after := ""; ; {
		page, err := list(after)
		if err != nil {
			return "", err
		}
		for _, s := range page.Conversations {
			if s.Workspace == workspace && (id == "last" && s.SideOf == "" || s.ID == id) {
				return s.ID, nil
			}
		}
		if page.Next == "" {
			break
		}
		if page.Next == after {
			return "", errors.New("the host's list of conversations does not advance")
		}
		after = page.Next
	}
	if id == "last" {
		return "", fmt.Errorf("no conversation to resume in %s", workspace)
	}
	return "", fmt.Errorf("no Callosum conversation with id %q in %s; native Axon sessions open only in a legacy Axon binary", id, workspace)
}
