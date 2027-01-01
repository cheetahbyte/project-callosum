package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

type rawState struct {
	SessionID        string          `json:"session_id"`
	Cwd              string          `json:"cwd"`
	SessionCwd       string          `json:"session_cwd,omitempty"`
	Model            string          `json:"model"`
	Thinking         string          `json:"thinking"`
	Levels           []string        `json:"levels"`
	ReadOnly         bool            `json:"read_only"`
	Usage            usage           `json:"usage"`
	Running          bool            `json:"running"`
	OperationID      *string         `json:"operation_id"`
	Interrupted      bool            `json:"interrupted"`
	Aborted          bool            `json:"aborted,omitempty"`
	Live             *LiveState      `json:"live,omitempty"`
	PendingQuestions []QuestionEvent `json:"pending_questions,omitempty"`
	Clients          []ClientInfo    `json:"clients,omitempty"`
	ContextTokens    int             `json:"context_tokens,omitempty"`
	ContextWindow    int             `json:"context_window,omitempty"`
	ChecksFailing    bool            `json:"checks_failing,omitempty"`
	RunningJobs      int             `json:"running_jobs,omitempty"`
	RunningSubagents int             `json:"running_subagents,omitempty"`
	MCPEnabled       int             `json:"mcp_enabled,omitempty"`
	MCPConnected     int             `json:"mcp_connected,omitempty"`
	Agents           []HostedAgent   `json:"agents,omitempty"`
	RuntimeUpdates   bool            `json:"runtime_updates,omitempty"`
}

func (s rawState) toResult() StateResult {
	return StateResult{
		SessionID: s.SessionID, Cwd: s.Cwd, SessionCwd: s.SessionCwd,
		Model: s.Model, Thinking: s.Thinking, Levels: s.Levels, ReadOnly: s.ReadOnly,
		Usage: s.Usage.toCore(), Running: s.Running, OperationID: s.OperationID,
		Interrupted: s.Interrupted, Aborted: s.Aborted, Live: s.Live, PendingQuestions: s.PendingQuestions,
		Clients: s.Clients, ContextTokens: s.ContextTokens, ContextWindow: s.ContextWindow,
		ChecksFailing: s.ChecksFailing, RunningJobs: s.RunningJobs, RunningSubagents: s.RunningSubagents,
		MCPEnabled: s.MCPEnabled, MCPConnected: s.MCPConnected, Agents: s.Agents, RuntimeUpdates: s.RuntimeUpdates,
	}
}

func (u usage) toCore() core.Usage {
	return core.Usage{
		Input: u.Input, Output: u.Output, CacheRead: u.CacheRead,
		CacheWrite: u.CacheWrite, Reasoning: u.Reasoning, Cost: u.Cost,
	}
}

// ImageParam is one base64-encoded image sent with prompt.
type ImageParam struct {
	Name string `json:"name"`
	Data string `json:"data"`
}

type callReply struct {
	result json.RawMessage
	err    error
}

// Client speaks version 1 JSONL to an axon rpc server over r and w.
type Client struct {
	w       io.WriteCloser
	wmu     sync.Mutex
	cmd     *exec.Cmd
	stderr  *stderrTail
	stop    func() // in-process session (OpenLocal): cancel it and wait for cleanup
	notes   chan Notification
	done    chan struct{}
	closeOp sync.Once

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan callReply
	ordered map[int64]orderedReply
	err     error

	// Side questions: asideCalls holds the waiter of an aside request until
	// its reply names the aside_id, asides holds it from then until its
	// aside_finished notification or until Aside returns.
	asideCalls map[int64]chan asideResult
	asides     map[string]chan asideResult
}

// asideResult is a decoded aside_finished notification.
type asideResult struct {
	Answer string `json:"answer"`
	Usage  usage  `json:"usage"`
	Error  *Error `json:"error"`
}

// NewClient wraps an existing pair of streams as an RPC client.
func NewClient(r io.Reader, w io.WriteCloser) *Client {
	c := &Client{
		w:       w,
		notes:   make(chan Notification, 256),
		done:    make(chan struct{}),
		pending: make(map[int64]chan callReply),

		asideCalls: make(map[int64]chan asideResult),
		asides:     make(map[string]chan asideResult),
	}
	go c.readLoop(r)
	return c
}

// DialCommand starts argv as a child process and speaks axon rpc over its
// standard input and output. Standard error is captured for diagnostics.
func DialCommand(argv []string) (*Client, error) {
	if len(argv) == 0 {
		return nil, errors.New("a command is required")
	}
	cmd := exec.Command(argv[0], argv[1:]...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	tail := &stderrTail{}
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	c := NewClient(stdout, stdin)
	c.cmd, c.stderr = cmd, tail
	return c, nil
}

type stderrTail struct {
	mu  sync.Mutex
	buf []byte
}

func (s *stderrTail) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	if len(s.buf) > 4096 {
		s.buf = s.buf[len(s.buf)-4096:]
	}
	return len(p), nil
}

func (s *stderrTail) String() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(string(s.buf))
}

// Notifications returns the channel of incoming notifications. It closes when
// the connection ends.
func (c *Client) Notifications() <-chan Notification { return c.notes }

// Done closes when the read loop exits.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err returns the read or transport error that ended the connection, if any.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close closes the write stream and reaps the child process, if any. For a
// client from OpenLocal it also cancels running work and returns once the
// session is closed.
func (c *Client) Close() error {
	var err error
	c.closeOp.Do(func() {
		err = c.w.Close()
		if c.stop != nil {
			c.stop()
		}
		if c.cmd != nil && c.cmd.Process != nil {
			select {
			case <-c.done:
			case <-time.After(150 * time.Millisecond):
				_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGTERM)
				select {
				case <-c.done:
				case <-time.After(150 * time.Millisecond):
					_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
				}
			}
			_ = c.cmd.Wait()
		}
	})
	return err
}

func (c *Client) call(ctx context.Context, method string, params any) (int64, json.RawMessage, error) {
	return c.callWith(ctx, method, params, nil)
}

// callWith is call, and when aside is not nil it also registers aside as the
// waiter of the side question the request asks; see handleLine.
func (c *Client) callWith(ctx context.Context, method string, params any, aside chan asideResult, ordered ...orderedReply) (int64, json.RawMessage, error) {
	if params == nil {
		params = struct{}{}
	}
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return 0, nil, err
	}
	c.nextID++
	id := c.nextID
	ch := make(chan callReply, 1)
	c.pending[id] = ch
	if len(ordered) != 0 {
		if c.ordered == nil {
			c.ordered = make(map[int64]orderedReply)
		}
		c.ordered[id] = ordered[0]
	}
	if aside != nil {
		c.asideCalls[id] = aside
	}
	c.mu.Unlock()

	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		delete(c.ordered, id)
		delete(c.asideCalls, id)
		c.mu.Unlock()
	}

	frame, err := json.Marshal(struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params"`
	}{id, method, params})
	if err != nil {
		forget()
		return 0, nil, err
	}
	if len(ordered) != 0 && len(frame) > maxInputFrame {
		forget()
		return 0, nil, fmt.Errorf("rpc: request exceeds %d MiB", maxInputFrame>>20)
	}
	frame = append(frame, '\n')

	c.wmu.Lock()
	_, werr := c.w.Write(frame)
	c.wmu.Unlock()
	if werr != nil {
		forget()
		return 0, nil, werr
	}

	select {
	case rep := <-ch:
		return id, rep.result, rep.err
	case <-ctx.Done():
		forget()
		return id, nil, ctx.Err()
	case <-c.done:
		select {
		case rep := <-ch:
			return id, rep.result, rep.err
		default:
		}
		forget()
		if err := c.Err(); err != nil {
			return id, nil, err
		}
		return id, nil, io.EOF
	}
}

// DialUnix connects to a multi-client axon host over a Unix domain socket.
func DialUnix(ctx context.Context, socketPath string) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, err
	}
	return NewClient(conn, conn), nil
}

// Hello sends the initial handshake without a client kind or label.
func (c *Client) Hello(ctx context.Context) (HelloResult, error) {
	return c.HelloWith(ctx, "", "")
}

// HelloWith sends hello with optional client kind ("tui", "cortex", ...) and label.
func (c *Client) HelloWith(ctx context.Context, clientKind, clientLabel string) (HelloResult, error) {
	_, raw, err := c.call(ctx, "hello", struct {
		Version     int    `json:"version"`
		ClientKind  string `json:"client_kind,omitempty"`
		ClientLabel string `json:"client_label,omitempty"`
	}{version, clientKind, clientLabel})
	if err != nil {
		return HelloResult{}, err
	}
	var res struct {
		Version  int            `json:"version"`
		State    rawState       `json:"state"`
		Warnings []string       `json:"warnings"`
		Commands []SlashCommand `json:"commands"`
		ClientID string         `json:"client_id"`
		Clients  []ClientInfo   `json:"clients"`
		Driver   string         `json:"driver"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return HelloResult{}, err
	}
	return HelloResult{
		Version: res.Version, State: res.State.toResult(), Warnings: res.Warnings, Commands: res.Commands,
		ClientID: res.ClientID, Clients: res.Clients, Driver: res.Driver,
	}, nil
}

// Detach cleanly disconnects this client from a multi-client host without
// shutting down the session.
func (c *Client) Detach(ctx context.Context) error {
	_, _, err := c.call(ctx, "detach", nil)
	return err
}

// DetachClient asks matching peer client(s) (by clientID or kind) to detach
// cleanly and returns the detached client IDs.
func (c *Client) DetachClient(ctx context.Context, clientID, kind string) ([]string, error) {
	_, raw, err := c.call(ctx, "detach_client", struct {
		ClientID string `json:"client_id,omitempty"`
		Kind     string `json:"kind,omitempty"`
	}{clientID, kind})
	if err != nil {
		return nil, err
	}
	var res struct {
		Detached []string `json:"detached"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Detached, nil
}

// TakeControl makes this client the driver of a session it shares. The error
// has code "epoch_conflict" when someone else took control at the same time;
// trying again then works.
func (c *Client) TakeControl(ctx context.Context) error {
	_, _, err := c.call(ctx, "take_control", nil)
	return err
}

// State returns the current runtime state.
func (c *Client) State(ctx context.Context) (StateResult, error) {
	_, raw, err := c.call(ctx, "state", nil)
	if err != nil {
		return StateResult{}, err
	}
	var s rawState
	if err := json.Unmarshal(raw, &s); err != nil {
		return StateResult{}, err
	}
	return s.toResult(), nil
}

// Models returns the available model identifiers.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	_, raw, err := c.call(ctx, "models", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Models, nil
}

// Prompt submits text and images to start a run and returns its operation ID.
func (c *Client) Prompt(ctx context.Context, text string, images []ImageParam) (string, error) {
	_, raw, err := c.call(ctx, "prompt", struct {
		Text   string       `json:"text,omitempty"`
		Images []ImageParam `json:"images,omitempty"`
	}{text, images})
	if err != nil {
		return "", err
	}
	var res operationResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	return res.OperationID, nil
}

// Steer queues a steering message for an active operation and returns the request ID.
func (c *Client) Steer(ctx context.Context, opID, text string) (int64, error) {
	id, _, err := c.call(ctx, "steer", struct {
		OperationID string `json:"operation_id"`
		Text        string `json:"text"`
	}{opID, text})
	return id, err
}

// FollowUp queues a follow-up message for an active operation and returns the request ID.
func (c *Client) FollowUp(ctx context.Context, opID, text string) (int64, error) {
	id, _, err := c.call(ctx, "follow_up", struct {
		OperationID string `json:"operation_id"`
		Text        string `json:"text"`
	}{opID, text})
	return id, err
}

// TakeQueued removes all undelivered queued messages from the active operation
// and returns their request ids and display texts in delivery order.
func (c *Client) TakeQueued(ctx context.Context, opID string) ([]int64, []string, error) {
	_, raw, err := c.call(ctx, "take_queued", struct {
		OperationID string `json:"operation_id"`
	}{opID})
	if err != nil {
		return nil, nil, err
	}
	var out struct {
		RequestIDs []int64  `json:"request_ids"`
		Texts      []string `json:"texts"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, nil, fmt.Errorf("rpc: decode take_queued: %w", err)
	}
	return out.RequestIDs, out.Texts, nil
}

// ErrAsideUnsupported is the error of a side question to a server that
// predates the aside method.
var ErrAsideUnsupported = errors.New("the remote axon is too old to answer side questions; update axon where the remote session runs")

// Aside asks the remote session a side question and waits for its answer and
// the usage of the request that answered it. Cancelling ctx cancels the
// question on the server too.
func (c *Client) Aside(ctx context.Context, question string) (string, core.Usage, error) {
	w := make(chan asideResult, 1)
	// The server replies at once, so the reply is awaited even when ctx ends
	// first: without its aside_id the question could not be cancelled.
	_, raw, err := c.callWith(context.WithoutCancel(ctx), "aside", struct {
		Question string `json:"question"`
	}{question}, w)
	var rpcErr *Error
	switch {
	case errors.As(err, &rpcErr) && rpcErr.Code == "unknown_method":
		return "", core.Usage{}, ErrAsideUnsupported
	case err != nil:
		return "", core.Usage{}, err
	}
	var res struct {
		AsideID string `json:"aside_id"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.AsideID == "" {
		return "", core.Usage{}, fmt.Errorf("rpc: decode aside: the reply names no aside_id")
	}
	defer func() {
		c.mu.Lock()
		delete(c.asides, res.AsideID)
		c.mu.Unlock()
	}()
	finished := func(r asideResult) (string, core.Usage, error) {
		if r.Error != nil {
			return "", r.Usage.toCore(), r.Error
		}
		return r.Answer, r.Usage.toCore(), nil
	}
	if ctx.Err() != nil {
		w = nil // cancel below
	}
	select {
	case r := <-w:
		return finished(r)
	case <-ctx.Done():
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _, _ = c.call(cctx, "aside_cancel", struct {
			AsideID string `json:"aside_id"`
		}{res.AsideID})
		return "", core.Usage{}, ctx.Err()
	case <-c.done:
		select {
		case r := <-w:
			return finished(r)
		default:
		}
		if err := c.Err(); err != nil {
			return "", core.Usage{}, err
		}
		return "", core.Usage{}, io.EOF
	}
}

// Abort requests cancellation of the given operation.
func (c *Client) Abort(ctx context.Context, opID string) error {
	_, _, err := c.call(ctx, "abort", operationResult{OperationID: opID})
	return err
}

// Compact requests context compaction and returns its operation ID.
func (c *Client) Compact(ctx context.Context, instructions string) (string, error) {
	_, raw, err := c.call(ctx, "compact", struct {
		Instructions string `json:"instructions,omitempty"`
	}{instructions})
	if err != nil {
		return "", err
	}
	var res operationResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	return res.OperationID, nil
}

// SetModel selects a model and returns the resulting model settings.
func (c *Client) SetModel(ctx context.Context, model string) (ModelResult, error) {
	_, raw, err := c.call(ctx, "set_model", struct {
		Model string `json:"model"`
	}{model})
	if err != nil {
		return ModelResult{}, err
	}
	var res ModelResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return ModelResult{}, err
	}
	return res, nil
}

// SetThinking sets the runtime's thinking level.
func (c *Client) SetThinking(ctx context.Context, thinking string) error {
	_, _, err := c.call(ctx, "set_thinking", struct {
		Thinking string `json:"thinking"`
	}{thinking})
	return err
}

// SetReadOnly sets whether the runtime is in read-only mode.
func (c *Client) SetReadOnly(ctx context.Context, readOnly bool) error {
	_, _, err := c.call(ctx, "set_read_only", struct {
		ReadOnly bool `json:"read_only"`
	}{readOnly})
	return err
}

// PreviewResult reports the URL or error for a preview request.
func (c *Client) PreviewResult(ctx context.Context, requestID, url, errMsg string) error {
	_, _, err := c.call(ctx, "preview_result", struct {
		RequestID string `json:"request_id"`
		URL       string `json:"url,omitempty"`
		Error     string `json:"error,omitempty"`
	}{requestID, url, errMsg})
	return err
}

// Answer replies to a pending question.
func (c *Client) Answer(ctx context.Context, questionID string, r core.Reply) error {
	if r.Text != "" {
		_, _, err := c.call(ctx, "answer", struct {
			QuestionID string `json:"question_id"`
			Text       string `json:"text"`
		}{questionID, r.Text})
		return err
	}
	_, _, err := c.call(ctx, "answer", struct {
		QuestionID string         `json:"question_id"`
		Selected   []int          `json:"selected"`
		Notes      map[int]string `json:"notes,omitempty"`
	}{questionID, r.Selected, r.Notes})
	return err
}

// Dismiss dismisses a pending question without answering it.
func (c *Client) Dismiss(ctx context.Context, questionID string) error {
	_, _, err := c.call(ctx, "dismiss", struct {
		QuestionID string `json:"question_id"`
	}{questionID})
	return err
}

// Back returns to the question before questionID, for a question sent with
// back set. draft is what the user picked, typed and noted on questionID, sent
// back as its previous answer when they return to it.
func (c *Client) Back(ctx context.Context, questionID string, draft core.Reply) error {
	_, _, err := c.call(ctx, "back", struct {
		QuestionID string         `json:"question_id"`
		Selected   []int          `json:"selected,omitempty"`
		Text       string         `json:"text,omitempty"`
		Notes      map[int]string `json:"notes,omitempty"`
	}{questionID, draft.Selected, draft.Text, draft.Notes})
	return err
}

// Shutdown asks the runtime to shut down.
func (c *Client) Shutdown(ctx context.Context) error {
	_, _, err := c.call(ctx, "shutdown", nil)
	return err
}

// HistoryPageResult is one page of session history returned by history_page.
type HistoryPageResult struct {
	Entries []session.HistoryEntry
	Start   int64
	End     int64 // where the read stopped; 0 from a host that does not say
	HasMore bool
}

// ToolResult fetches the call block and result message for callID from the
// remote session log.
func (c *Client) ToolResult(ctx context.Context, callID string) (core.Block, *core.Message, error) {
	_, raw, err := c.call(ctx, "tool_result", struct {
		CallID string `json:"call_id"`
	}{callID})
	if err != nil {
		return core.Block{}, nil, err
	}
	var res struct {
		Call    *block   `json:"call"`
		Message *message `json:"message"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return core.Block{}, nil, err
	}
	var call core.Block
	if res.Call != nil {
		call = res.Call.toCore()
	}
	var msg *core.Message
	if res.Message != nil {
		msg = res.Message.toCore()
	}
	return call, msg, nil
}

// HistoryPage fetches a page of transcript entries ending at or before before
// (or the tail of the log when before <= 0).
func (c *Client) HistoryPage(ctx context.Context, before int64, maxBytes int) (HistoryPageResult, error) {
	var p historyPageParams
	if before > 0 {
		p.Before = &before
	}
	return c.historyPage(ctx, p, maxBytes)
}

// HistoryFrom fetches a page of transcript entries that start at or after
// the byte offset after, in file order. End is where the next page starts.
func (c *Client) HistoryFrom(ctx context.Context, after int64, maxBytes int) (HistoryPageResult, error) {
	after = max(after, 0)
	return c.historyPage(ctx, historyPageParams{After: &after}, maxBytes)
}

type historyPageParams struct {
	Before   *int64 `json:"before,omitempty"`
	After    *int64 `json:"after,omitempty"`
	MaxBytes *int   `json:"max_bytes,omitempty"`
}

func (c *Client) historyPage(ctx context.Context, p historyPageParams, maxBytes int) (HistoryPageResult, error) {
	if maxBytes > 0 {
		p.MaxBytes = &maxBytes
	}
	_, raw, err := c.call(ctx, "history_page", p)
	if err != nil {
		return HistoryPageResult{}, err
	}
	var res struct {
		Entries []wireHistoryEntry `json:"entries"`
		Start   int64              `json:"start"`
		End     int64              `json:"end"`
		HasMore bool               `json:"has_more"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return HistoryPageResult{}, err
	}
	entries := make([]session.HistoryEntry, 0, len(res.Entries))
	for _, we := range res.Entries {
		e := session.Entry{
			Kind:      we.Kind,
			Text:      we.Command,
			Path:      we.File,
			ExitCode:  we.ExitCode,
			Passed:    we.Passed,
			ElapsedMS: we.ElapsedMS,
			Paths:     we.OpenSteps,
		}
		if we.Message != nil {
			e.Message = we.Message.toCore()
		}
		entries = append(entries, session.HistoryEntry{Entry: e, Off: we.Off, End: we.End})
	}
	return HistoryPageResult{Entries: entries, Start: res.Start, End: res.End, HasMore: res.HasMore}, nil
}

func (c *Client) readLoop(r io.Reader) {
	defer func() {
		close(c.notes)
		close(c.done)
	}()
	br := bufio.NewReaderSize(r, 64*1024)
	var line []byte
	for {
		frag, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			line = append(line, frag...)
			continue
		}
		if len(frag) > 0 {
			line = append(line, frag...)
		}
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				c.handleLine(trimmed)
			}
			line = line[:0]
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.fail(err)
			} else if detail := c.stderr.String(); detail != "" {
				c.fail(fmt.Errorf("remote closed: %s", detail))
			} else {
				c.fail(io.EOF)
			}
			return
		}
	}
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	pending := c.pending
	c.pending = map[int64]chan callReply{}
	clear(c.asideCalls)
	clear(c.ordered)
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- callReply{err: err}
	}
}

func (c *Client) handleLine(line []byte) {
	var env struct {
		ID     *int64          `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
		Type   string          `json:"type"`
	}
	if json.Unmarshal(line, &env) != nil {
		return
	}
	if env.ID != nil {
		c.mu.Lock()
		ch := c.pending[*env.ID]
		ordered := c.ordered[*env.ID]
		delete(c.pending, *env.ID)
		delete(c.ordered, *env.ID)
		if w, ok := c.asideCalls[*env.ID]; ok {
			delete(c.asideCalls, *env.ID)
			c.registerAside(env.Result, w)
		}
		c.mu.Unlock()
		if ordered != nil {
			c.notes <- Notification{ApplyReply: func() { ordered(*env.ID, env.Result, env.Error) }}
			ch <- callReply{}
		} else if ch != nil {
			if env.Error != nil {
				ch <- callReply{err: env.Error}
			} else {
				ch <- callReply{result: env.Result}
			}
		}
		return
	}
	if env.Type == "" {
		return
	}
	if env.Type == "aside_finished" {
		c.finishAside(line)
		return
	}
	if n, ok := decodeNotification(env.Type, line); ok {
		c.notes <- n
	}
}

// registerAside makes w the waiter of the aside_id an aside reply names. It
// runs on the read goroutine, under c.mu, before the reply is handed to the
// caller: the server writes the reply before the question's aside_finished,
// and this goroutine reads lines in order, so the waiter is always in place
// when the notification is read. Registering after call returned would race
// with a notification that follows the reply at once.
func (c *Client) registerAside(result json.RawMessage, w chan asideResult) {
	var res struct {
		AsideID string `json:"aside_id"`
	}
	if json.Unmarshal(result, &res) == nil && res.AsideID != "" {
		c.asides[res.AsideID] = w
	}
}

// finishAside hands an aside_finished notification to its waiter. It is never
// forwarded to Notifications: one for an unknown aside_id, such as another
// client's, is dropped.
func (c *Client) finishAside(line []byte) {
	var note struct {
		AsideID string `json:"aside_id"`
		asideResult
	}
	if json.Unmarshal(line, &note) != nil {
		return
	}
	c.mu.Lock()
	w := c.asides[note.AsideID]
	delete(c.asides, note.AsideID)
	c.mu.Unlock()
	if w != nil {
		w <- note.asideResult // buffered, and the only send
	}
}

func decodeNotification(kind string, line []byte) (Notification, bool) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	n := Notification{Type: kind}
	switch kind {
	case "operation_started":
		var p OperationStarted
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.OperationID, n.OpStarted = p.OperationID, &p
		return n, true
	case "operation_finished":
		var p OperationFinished
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.OperationID, n.OpFinished = p.OperationID, &p
		return n, true
	case "question":
		var p QuestionEvent
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.OperationID, n.Question = p.OperationID, &p
		return n, true
	case "question_closed":
		var p QuestionClosed
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.OperationID, n.QuestionClosed = p.OperationID, &p
		return n, true
	case "control_changed":
		var p struct {
			Driver string `json:"driver"`
		}
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.Driver = p.Driver
		return n, true
	case "preview_request":
		var p PreviewRequestEvent
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.OperationID, n.PreviewRequest = p.OperationID, &p
		return n, true
	case "clients_changed":
		var p struct {
			Clients []ClientInfo `json:"clients"`
		}
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.Clients = p.Clients
		return n, true
	case "provider_wait":
		var p providerWait
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.OperationID, n.Waiting = p.OperationID, p.Waiting
		return n, true
	case "state_changed":
		var p StateChangedEvent
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.StateChanged = &p
		return n, true
	case "runtime_changed":
		var p runtimeState
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.Runtime = &RuntimeState{Cwd: p.Cwd, SessionCwd: p.SessionCwd, Usage: p.Usage.toCore(),
			ContextTokens: p.ContextTokens, ContextWindow: p.ContextWindow, ChecksFailing: p.ChecksFailing,
			RunningJobs: p.RunningJobs, MCPEnabled: p.MCPEnabled, MCPConnected: p.MCPConnected, Agents: p.Agents}
		return n, true
	case "detached":
		var p DetachedEvent
		if json.Unmarshal(line, &p) != nil {
			return n, false
		}
		n.Detached = &p
		return n, true
	case "event":
		var env struct {
			Source      string          `json:"source"`
			SubagentID  string          `json:"subagent_id"`
			OperationID *string         `json:"operation_id"`
			Kind        string          `json:"kind"`
			Data        json.RawMessage `json:"data"`
		}
		if json.Unmarshal(line, &env) != nil {
			return n, false
		}
		n.Source, n.SubagentID = env.Source, env.SubagentID
		if env.OperationID != nil {
			n.OperationID = *env.OperationID
		}
		ev := decodeCoreEvent(core.EventKind(env.Kind), env.Data)
		n.Event = &ev
		return n, true
	}
	return n, false
}

func decodeCoreEvent(kind core.EventKind, raw json.RawMessage) core.Event { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	ev := core.Event{Kind: kind}
	switch kind {
	case core.EvDelta:
		var d struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &d) == nil {
			ev.Delta = core.Delta{Kind: core.DeltaKind(d.Kind), Text: d.Text}
		}
	case core.EvAssistant:
		var d struct {
			Message *message `json:"message"`
		}
		if json.Unmarshal(raw, &d) == nil && d.Message != nil {
			ev.Message = d.Message.toCore()
		}
	case core.EvToolStart, core.EvToolEnd:
		var d struct {
			Call         *block   `json:"call"`
			ParentCallID string   `json:"parent_call_id"`
			Message      *message `json:"message"`
			ElapsedMS    int64    `json:"elapsed_ms"`
			Read         bool     `json:"read"`
		}
		if json.Unmarshal(raw, &d) == nil {
			ev.Parent = d.ParentCallID
			if d.Call != nil {
				b := d.Call.toCore()
				ev.Call = &b
			}
			if d.Message != nil {
				ev.Message = d.Message.toCore()
			}
			ev.Elapsed = time.Duration(d.ElapsedMS) * time.Millisecond
			ev.Read = d.Read
		}
	case core.EvNotice:
		var d struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &d) == nil {
			ev.Text = d.Text
		}
	case core.EvRetry:
		var d struct {
			Text    string `json:"text"`
			DelayMS int64  `json:"delay_ms"`
		}
		if json.Unmarshal(raw, &d) == nil {
			ev.Text = d.Text
			ev.Delay = time.Duration(d.DelayMS) * time.Millisecond
		}
	case core.EvRunEnd:
		var d struct {
			Error *Error `json:"error"`
		}
		if json.Unmarshal(raw, &d) == nil && d.Error != nil {
			if d.Error.Code == "cancelled" {
				ev.Err = context.Canceled
			} else {
				ev.Err = d.Error
			}
		}
	case core.EvCheckStart, core.EvCheckEnd:
		var d struct {
			Command   string   `json:"command"`
			File      string   `json:"file"`
			ExitCode  int      `json:"exit_code"`
			Passed    bool     `json:"passed"`
			TimedOut  bool     `json:"timed_out"`
			Cancelled bool     `json:"cancelled"`
			ElapsedMS int64    `json:"elapsed_ms"`
			OpenSteps []string `json:"open_steps"`
		}
		if json.Unmarshal(raw, &d) == nil {
			ev.Check = &core.CheckResult{
				Command: d.Command, File: d.File, ExitCode: d.ExitCode,
				Passed: d.Passed, TimedOut: d.TimedOut, Cancelled: d.Cancelled,
				Elapsed: time.Duration(d.ElapsedMS) * time.Millisecond, OpenSteps: d.OpenSteps,
			}
		}
	case core.EvRunRecord:
		var d struct {
			Record *core.RunRecord `json:"record"`
		}
		if json.Unmarshal(raw, &d) == nil {
			ev.Record = d.Record
		}
	case core.EvDelivered, evCommitted:
		var d struct {
			RequestID     *int64         `json:"request_id"`
			Text          string         `json:"text"`
			DisplayText   string         `json:"display_text"`
			Images        []block        `json:"images"`
			DisplayImages []displayImage `json:"display_images"`
			FollowUp      bool           `json:"follow_up"`
			Offset        int64          `json:"offset"`
		}
		if json.Unmarshal(raw, &d) == nil {
			ev.Offset = d.Offset
			q := &core.QueuedMessage{
				Text:     d.Text,
				Display:  d.DisplayText,
				FollowUp: d.FollowUp,
			}
			if d.RequestID != nil {
				q.RequestID = *d.RequestID
			}
			for _, b := range d.Images {
				q.Images = append(q.Images, b.toCore())
			}
			for _, im := range d.DisplayImages {
				q.DisplayImages = append(q.DisplayImages, core.Image{
					Name: im.Name, MIME: im.MIME, Width: im.Width, Height: im.Height,
				})
			}
			ev.Queued = q
		}
	case core.EvRunStart:
		// Events without a payload decode to just their kind.
	}
	return ev
}
func (b block) toCore() core.Block {
	out := core.Block{Type: core.BlockType(b.Type)}
	if b.Text != nil {
		out.Text = *b.Text
	}
	if b.CallID != nil {
		out.CallID = *b.CallID
	}
	if b.Name != nil {
		out.Name = *b.Name
	}
	if len(b.Args) > 0 && !bytes.Equal(b.Args, []byte("null")) {
		out.Args = b.Args
	}
	if b.MIME != nil {
		out.MIME = *b.MIME
	}
	if b.Blob != nil {
		out.Blob = *b.Blob
	}
	return out
}

func (m *message) toCore() *core.Message {
	out := &core.Message{
		Role: core.Role(m.Role), CallID: m.CallID, ToolName: m.ToolName,
		Provider: m.Provider, API: m.API, Model: m.Model, Thinking: m.Thinking,
		StopReason: core.StopReason(m.StopReason),
	}
	if m.IsError != nil {
		out.IsError = *m.IsError
	}
	if m.Usage != nil {
		u := m.Usage.toCore()
		out.Usage = &u
	}
	out.Blocks = make([]core.Block, len(m.Blocks))
	for i, b := range m.Blocks {
		out.Blocks[i] = b.toCore()
	}
	return out
}
