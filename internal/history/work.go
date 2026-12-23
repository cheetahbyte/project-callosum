package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

// Work history records what a run did: whether it was offered tools, each
// model request and each tool operation with its decision, outcome, effect
// and workspace change. It holds no payloads: no prompt or answer text, tool
// arguments, file contents, commands or output; only the fixed name of a
// desktop action is kept. A run that retains context
// also stores reply text, tool arguments and tool results, in separate
// transcript-side tables only. Every write method commits one transaction
// before it returns.

const maxLabel = 256 // bytes in a call ID, tool name, finish reason or shell status

var (
	upstreams = map[string]bool{"not_dispatched": true, "reported": true, "unknown": true}
	// New operations are never denied (ADR 0011); legacy rows may read
	// "denied" as decision and outcome.
	decisions  = map[string]bool{"allowed": true, "rejected": true}
	opOutcomes = map[string]bool{"ok": true, "error": true, "rejected": true, "cancelled": true}
	effects    = map[string]bool{"none": true, "confirmed": true, "unknown": true, "untracked": true}
)

// Every run must have a row in the grants table: operations.grant_id and
// delegations.parent_grant_id reference it and the schema has no other
// place for it. Since ADR 0011 no grant is made, so new runs store that row
// only for storage compatibility, with these values, and an empty granter.
// Runs recorded before stored the OS user name, "unknown" or "run:PARENT",
// never an empty granter, so the empty granter marks a run recorded after
// ADR 0011, whose row is not a grant.
const (
	noGrantGranter = ""
	agentRunMode   = "allow_native" // a run offered the workspace tools
	textRunMode    = "none"         // a run offered no tools
)

// legacyGrant reports whether a stored grants row with granter is a real
// grant recorded before ADR 0011.
func legacyGrant(granter string) bool { return granter != noGrantGranter }

// storedTools reports whether a run whose grants row has mode was offered
// tools. Every legacy mode but "none" offered some.
func storedTools(mode string) bool { return mode != textRunMode }

// UnknownOperation is an earlier operation whose effect is unknown, either
// recorded as unknown or never settled.
type UnknownOperation struct {
	RunID, OperationID, Tool string
}

// Usage is provider-reported token usage. A nil field is missing, which is
// distinct from zero.
type Usage struct {
	Input, Output, CacheRead, CacheWrite *int64
}

// RequestResult settles a model request.
type RequestResult struct {
	Outcome      string // completed, incomplete, cancelled or failed
	Upstream     string // not_dispatched, reported or unknown
	FinishReason string // provider finish reason, or empty
	Usage        Usage
	Reply        *ReplyRecord // the committed reply, or nil when none arrived
}

// ReplyRecord is a model reply committed with its request's settlement.
// Text, call names and arguments are stored only when the run retains
// context. An aborted reply has no calls.
type ReplyRecord struct {
	Text    string
	Aborted bool
	Calls   []ReplyCall
}

// ReplyCall is one call of a reply. Tool is the operational label: an
// offered tool or "unknown". Name and Arguments are as the model sent them.
type ReplyCall struct {
	Position     int
	CallID, Tool string
	Name         string
	Arguments    json.RawMessage
}

// Result is the exact tool result text sent to the model.
type Result struct {
	Content string
	IsError bool
}

// Digest identifies file content: a lowercase hex SHA-256 and a size in bytes.
type Digest struct {
	SHA256 string
	Size   int64
}

// Intent records a tool operation before its handler runs.
type Intent struct {
	ID, RequestID string
	// Parent is set for a call a code script made: the ID of the open,
	// allowed code operation of the same request it runs under. CallID is
	// then generated and Position counts the script's calls.
	Parent     string
	CallID     string // the model's call ID
	Tool       string
	Action     string  // one of desktop.Actions for desktop.Tool, or empty
	Decision   string  // allowed or rejected (invalid arguments)
	Before     *Digest // expected content before a write, when known
	Position   int     // the call's position in its reply
	ArgsSHA256 string  // lowercase hex SHA-256 of the raw arguments, or empty
}

// Change is a confirmed workspace change. Path is workspace-relative and
// slash-separated. Before is nil exactly when the file was created.
type Change struct {
	Path    string
	Created bool
	Before  *Digest
	After   Digest
}

// Settlement settles a tool operation. A confirmed local edit carries a
// Change; a confirmed remote edit never populates local file history.
type Settlement struct {
	Outcome             string // ok, error, rejected or cancelled
	Effect              string // none, confirmed, unknown or untracked
	ShellStatus         string // shell exit status category, or empty
	ExitCode            *int
	Change              *Change
	ConfirmedRemoteEdit bool    // confirmed remotely, not a local workspace Change
	Result              *Result // what the model was sent; stored only when the run retains context
}

// GrantRecord is a legacy grant, stored for a run recorded before ADR 0011
// removed grants. A delegated run's grant reads Via "delegation" and names
// the parent's grant in DerivedFrom.
type GrantRecord struct {
	ID, Mode, Scope, Root, Granter, Via, Duration string
	DerivedFrom                                   string // the parent's grant of a delegated run, else ""
	Bounded                                       bool   // false when not bounded by the file-tool scope
	At                                            time.Time
}

// RequestRecord is a stored model request. An unfinished request has an
// empty Outcome, Upstream "unknown" and a zero FinishedAt.
type RequestRecord struct {
	ID                              string
	Number                          int
	StartedAt, FinishedAt           time.Time
	Outcome, Upstream, FinishReason string
	Usage                           Usage
}

// OperationRecord is a stored tool operation. An unsettled operation has an
// empty Outcome, Effect "unknown" and a zero SettledAt. Decision and
// Outcome are read as stored: legacy runs may hold "denied".
type OperationRecord struct {
	ID, RequestID, CallID, Tool, Decision string
	// Parent is the code operation a call made by its script ran under.
	Parent string
	// LegacyGrantID is the legacy grant the operation was decided under,
	// for a run recorded before ADR 0011; empty for later runs.
	LegacyGrantID                string
	StartedAt, SettledAt         time.Time
	Outcome, Effect, ShellStatus string
	ExitCode                     *int
	Before                       *Digest
}

// ChangeRecord is a stored workspace change.
type ChangeRecord struct {
	OperationID, Path string
	Created           bool
	Before            *Digest
	After             Digest
}

// Entry is one record of a run in sequence order. Exactly one of Request,
// Operation and Change is set.
type Entry struct {
	Seq       int64
	Request   *RequestRecord
	Operation *OperationRecord
	Change    *ChangeRecord
}

// RunRecord is the work history of one run.
type RunRecord struct {
	RunID, ConversationID                                                                            string
	InstructionSeq                                                                                   int64 // sequence of the user message in the conversation
	Initiator, AgentID, InstanceID, Computer, Workspace, Provider, Endpoint, Upstream, Model, Effort string
	State                                                                                            string // stored state
	Outcome                                                                                          string // terminal outcome, or "" for an incomplete record
	StartedAt                                                                                        time.Time
	FinishedAt                                                                                       time.Time
	// Tools reports an agent run, offered the workspace tools; false is a
	// text-only run.
	Tools bool
	// LegacyGrant is the grant of a run recorded before ADR 0011, nil for
	// a later run, which had no grant.
	LegacyGrant *GrantRecord
	Entries     []Entry // in sequence order

	Format         int // record format of the run
	Retained       bool
	ClientRequest  string
	FollowsRunID   string
	SideOf         string // the run a side run was started during, or ""
	SideKind       string // SideQuestion or SideFollowUp for a side run, else ""
	SnapshotBytes  int    // the size of a follow-up's snapshot or a handoff record; 0 for other runs
	HandoffOf      string // the conversation the run's conversation was handed off from, or ""
	CancelAccepted bool
	// Live reports that the owning process holds the conversation lock of
	// this unfinished, undecided run.
	Live     bool
	Recovery *Recovery  // the recorded recovery decision, or nil
	Calls    []Call     // derived calls of committed replies, in order
	Steering []Steering // in acceptance order, without text

	// Delegation: DelegatedBy is the parent of a delegated run (Initiator
	// then reads "delegation"), Depth its depth (0 otherwise) and
	// AllowDelegation its own setting. Children are the runs it delegated,
	// in admission order.
	DelegatedBy     string
	Depth           int
	AllowDelegation bool
	Children        []ChildLink
}

// PathChange is one change of a workspace path by a run.
type PathChange struct {
	RunID, ConversationID, OperationID string
	InstructionSeq, Seq                int64
	Created                            bool
	After                              Digest
	At                                 time.Time
}

// insertWork records the run's work record and its storage row in grants
// during acceptance.
func (s *Store) insertWork(ctx context.Context, q *sqldb.Queries, p *Pending, workspace, agent string, instruction int64, o Options, now int64) error {
	err := q.InsertWorkRun(ctx, sqldb.InsertWorkRunParams{
		RunID: p.RunID, AgentID: agent, InstanceID: s.instance, InstructionSeq: instruction,
		RetainContext: boolInt(o.Retain), ClientRequestID: nullString(o.ClientRequest), FollowsRunID: nullString(p.FollowsRunID),
		SideOfRunID: nullString(p.SideOf), SideKind: nullString(p.SideKind),
	})
	if err != nil {
		return err
	}
	seq, err := q.NextRecordSeq(ctx, p.RunID)
	if err != nil {
		return err
	}
	// The scope and bounded values are the ones legacy rows paired with
	// each mode; they describe no restriction.
	mode, scope, bounded := textRunMode, "workspace", int64(1)
	if p.Tools {
		mode, scope, bounded = agentRunMode, "unrestricted", 0
	}
	return q.InsertGrant(ctx, sqldb.InsertGrantParams{
		ID: p.storageRow, RunID: p.RunID, Seq: seq, Mode: mode, Scope: scope, Root: workspace,
		Bounded: bounded, Granter: noGrantGranter, CreatedAt: now,
	})
}

func unknownOperations(ctx context.Context, q *sqldb.Queries, conversation string) ([]UnknownOperation, error) {
	rows, err := q.UnknownOperations(ctx, conversation)
	if err != nil {
		return nil, storageError("read work history", err)
	}
	var out []UnknownOperation
	for _, r := range rows {
		out = append(out, UnknownOperation{RunID: r.RunID, OperationID: r.ID, Tool: r.Tool})
	}
	return out, nil
}

// write runs fn in one transaction for an open turn. Errors wrapping
// ErrInvalid come from this package and are returned as they are.
func (p *Pending) write(ctx context.Context, op string, fn func(q *sqldb.Queries, now int64) error) error {
	if err := p.writable(); err != nil {
		return err
	}
	return p.s.writeTx(ctx, op, fn)
}

// BeginRequest is BeginRequestWith without notices.
func (p *Pending) BeginRequest(ctx context.Context, id string, number int, steering ...string) error {
	return p.BeginRequestWith(ctx, id, number, steering, nil)
}

// Mask names a tool result that a model request is the first to send
// masked: OperationID is the result's operation, Bytes the original size.
type Mask struct {
	OperationID string
	Bytes       int
}

// BeginRequestWith is BeginRequestMasked without masks.
func (p *Pending) BeginRequestWith(ctx context.Context, id string, number int, steering, notices []string) error {
	return p.BeginRequestMasked(ctx, id, number, steering, notices, nil)
}

// BeginRequestMasked records model request id, number n of the run, as
// dispatching, and marks the given pending steering, then the given pending
// notices (by child run ID), delivered by it in the same transaction. It
// must commit before the request is sent. Steering or a notice that is not
// pending for this run fails it with ErrInvalid.
//
// It also records masks: the tool results this request is the first to
// send masked. A mask is an added row that later reconstruction reports as
// Call.MaskedBy; the operation, its retained result and its reply are not
// changed. Each mask must name a settled, not yet masked operation of this
// run's conversation; anything else fails the request with ErrInvalid and
// records nothing.
//
// In a delegation tree it first asks the Policy's Spend with tree totals
// read in the same transaction; a refusal records nothing, does not fail
// the store and wraps ErrLimit and the policy's error.
func (p *Pending) BeginRequestMasked(ctx context.Context, id string, number int, steering, notices []string, masks []Mask) error {
	if err := validRequest(id, number, steering, notices, masks); err != nil {
		return err
	}
	return p.write(ctx, "record request", func(q *sqldb.Queries, now int64) error {
		if err := p.spend(ctx, q); err != nil {
			return err
		}
		seq, err := q.NextRecordSeq(ctx, p.RunID)
		if err != nil {
			return err
		}
		err = q.InsertRequest(ctx, sqldb.InsertRequestParams{ID: id, RunID: p.RunID, Seq: seq, Number: int64(number), StartedAt: now})
		if err != nil {
			return err
		}
		for _, s := range steering {
			n, err := q.DeliverSteering(ctx, sqldb.DeliverSteeringParams{RequestID: nullString(id), Now: nullInt(&now), ID: s, RunID: p.RunID})
			if err != nil {
				return err
			}
			if n != 1 {
				return fmt.Errorf("history: steering is not pending for this run: %w", ErrInvalid)
			}
		}
		if err := p.deliverNotices(ctx, q, id, notices, now); err != nil {
			return err
		}
		return p.insertMasks(ctx, q, id, masks, now)
	})
}

// validRequest checks the IDs of a request record before any write.
func validRequest(id string, number int, steering, notices []string, masks []Mask) error {
	if !isID(id) || number < 1 {
		return fmt.Errorf("history: invalid request: %w", ErrInvalid)
	}
	for _, s := range steering {
		if !isID(s) {
			return fmt.Errorf("history: invalid steering: %w", ErrInvalid)
		}
	}
	for _, n := range notices {
		if !isID(n) {
			return fmt.Errorf("history: invalid notice: %w", ErrInvalid)
		}
	}
	for _, m := range masks {
		if !isID(m.OperationID) || m.Bytes < 1 {
			return fmt.Errorf("history: invalid context mask: %w", ErrInvalid)
		}
	}
	return nil
}

// insertMasks records masks as first sent by request id of this run.
func (p *Pending) insertMasks(ctx context.Context, q *sqldb.Queries, id string, masks []Mask, now int64) error {
	for _, m := range masks {
		n, err := q.InsertContextMask(ctx, sqldb.InsertContextMaskParams{
			RequestID: id, MaskingRunID: p.RunID, Bytes: int64(m.Bytes), MaskedAt: now, OperationID: m.OperationID, ConversationID: p.ID,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("history: a context mask names no settled, unmasked operation of this conversation: %w", ErrInvalid)
		}
	}
	return nil
}

// FinishRequest settles an unfinished request of this run.
func (p *Pending) FinishRequest(ctx context.Context, id string, r RequestResult) error {
	u := r.Usage
	switch {
	case !isID(id), !outcomes[r.Outcome], !upstreams[r.Upstream], !isLabel(r.FinishReason):
		return fmt.Errorf("history: invalid request result: %w", ErrInvalid)
	case negative(u.Input), negative(u.Output), negative(u.CacheRead), negative(u.CacheWrite):
		return fmt.Errorf("history: invalid usage: %w", ErrInvalid)
	}
	if err := r.Reply.validate(); err != nil {
		return err
	}
	var aborted sql.NullInt64
	if r.Reply != nil {
		aborted = sql.NullInt64{Int64: boolInt(r.Reply.Aborted), Valid: true}
	}
	return p.write(ctx, "record request result", func(q *sqldb.Queries, now int64) error {
		n, err := q.FinishRequest(ctx, sqldb.FinishRequestParams{
			FinishedAt: nullInt(&now), Outcome: nullString(r.Outcome), Upstream: nullString(r.Upstream),
			FinishReason: nullString(r.FinishReason), InputTokens: nullInt(u.Input), OutputTokens: nullInt(u.Output),
			CacheReadTokens: nullInt(u.CacheRead), CacheWriteTokens: nullInt(u.CacheWrite), Aborted: aborted, ID: id, RunID: p.RunID,
		})
		if err == nil && n != 1 {
			return fmt.Errorf("history: no unfinished request with that ID in this run: %w", ErrInvalid)
		}
		if err != nil || r.Reply == nil {
			return err
		}
		return p.insertReply(ctx, q, id, r.Reply)
	})
}

func (r *ReplyRecord) validate() error {
	if r == nil {
		return nil
	}
	if r.Aborted && len(r.Calls) > 0 {
		return fmt.Errorf("history: an aborted reply has no calls: %w", ErrInvalid)
	}
	seen := make(map[int]bool, len(r.Calls))
	for _, c := range r.Calls {
		if c.Position < 0 || seen[c.Position] || !isLabel(c.CallID) || c.Tool == "" || !isLabel(c.Tool) {
			return fmt.Errorf("history: invalid reply call: %w", ErrInvalid)
		}
		seen[c.Position] = true
	}
	return nil
}

// storedCall is one call in context_replies.calls. Arguments are kept as a
// string so that arguments that are not valid JSON survive unchanged.
type storedCall struct {
	Position  int64  `json:"position"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// insertReply records the reply's calls and, for a retained run, its text,
// names and arguments.
func (p *Pending) insertReply(ctx context.Context, q *sqldb.Queries, requestID string, r *ReplyRecord) error {
	stored := make([]storedCall, len(r.Calls))
	for i, c := range r.Calls {
		if err := q.InsertReplyCall(ctx, sqldb.InsertReplyCallParams{
			RequestID: requestID, RunID: p.RunID, Position: int64(c.Position), CallID: c.CallID, Tool: c.Tool,
		}); err != nil {
			return err
		}
		stored[i] = storedCall{Position: int64(c.Position), Name: c.Name, Arguments: string(c.Arguments)}
	}
	if !p.retain {
		return nil
	}
	calls, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return q.InsertContextReply(ctx, sqldb.InsertContextReplyParams{
		RequestID: requestID, RunID: p.RunID, Text: r.Text, Aborted: boolInt(r.Aborted), Calls: string(calls),
	})
}

// BeginOperation records an operation intent with its decision. It must
// commit before the handler runs. While
// steering is pending for the run it records nothing and returns an error
// wrapping ErrSteered: the call must not start.
func (p *Pending) BeginOperation(ctx context.Context, op Intent) error {
	if err := op.validate(); err != nil {
		return err
	}
	return p.write(ctx, "record operation", func(q *sqldb.Queries, now int64) error {
		pending, err := q.PendingSteering(ctx, p.RunID)
		if err != nil {
			return err
		}
		if len(pending) > 0 {
			return refuse(fmt.Errorf("history: %w", ErrSteered))
		}
		n, err := q.RequestInRun(ctx, sqldb.RequestInRunParams{ID: op.RequestID, RunID: p.RunID})
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("history: no request with that ID in this run: %w", ErrInvalid)
		}
		if op.Parent != "" {
			n, err = q.OpenCodeOperation(ctx, sqldb.OpenCodeOperationParams{ID: op.Parent, RunID: p.RunID, RequestID: op.RequestID})
			if err != nil {
				return err
			}
			if n != 1 {
				return fmt.Errorf("history: no open code operation with that ID in this request: %w", ErrInvalid)
			}
		}
		return p.insertOperation(ctx, q, op, now)
	})
}

// insertOperation records op, with its action and parent when it has them.
func (p *Pending) insertOperation(ctx context.Context, q *sqldb.Queries, op Intent, now int64) error {
	seq, err := q.NextRecordSeq(ctx, p.RunID)
	if err != nil {
		return err
	}
	sha, size := nullDigest(op.Before)
	err = q.InsertOperation(ctx, sqldb.InsertOperationParams{
		ID: op.ID, RunID: p.RunID, Seq: seq, RequestID: op.RequestID, CallID: op.CallID, Tool: op.Tool,
		Decision: op.Decision, GrantID: p.storageRow, BeforeSha256: sha, BeforeSize: size, StartedAt: now,
		Position: sql.NullInt64{Int64: int64(op.Position), Valid: true}, ArgsSha256: nullString(op.ArgsSHA256),
	})
	if err != nil {
		return err
	}
	if op.Action != "" {
		if err = q.SetOperationAction(ctx, sqldb.SetOperationActionParams{Action: nullString(op.Action), ID: op.ID, RunID: p.RunID}); err != nil {
			return err
		}
	}
	if op.Parent == "" {
		return nil
	}
	// Only a nested call names its parent, in the same transaction.
	return q.SetOperationParent(ctx, sqldb.SetOperationParentParams{ParentID: nullString(op.Parent), ID: op.ID, RunID: p.RunID})
}

func (op Intent) validate() error {
	switch {
	case !isID(op.ID), !isID(op.RequestID), !isLabel(op.CallID), op.Tool == "", !isLabel(op.Tool), !decisions[op.Decision]:
		return fmt.Errorf("history: invalid operation: %w", ErrInvalid)
	case op.Action != "" && (op.Tool != desktop.Tool || !slices.Contains(desktop.Actions, op.Action)):
		return fmt.Errorf("history: invalid operation action: %w", ErrInvalid)
	case op.Before != nil && !op.Before.valid():
		return fmt.Errorf("history: invalid digest: %w", ErrInvalid)
	case op.Position < 0, op.ArgsSHA256 != "" && !(Digest{SHA256: op.ArgsSHA256}).valid(), op.Parent != "" && !isID(op.Parent):
		return fmt.Errorf("history: invalid operation: %w", ErrInvalid)
	}
	return nil
}

// FinishOperation settles an unsettled operation of this run and records
// its workspace change in the same transaction.
func (p *Pending) FinishOperation(ctx context.Context, id string, st Settlement) error {
	if !isID(id) {
		return fmt.Errorf("history: invalid operation: %w", ErrInvalid)
	}
	if err := st.validate(); err != nil {
		return err
	}
	return p.write(ctx, "record operation result", func(q *sqldb.Queries, now int64) error {
		decision, err := q.UnsettledDecision(ctx, sqldb.UnsettledDecisionParams{ID: id, RunID: p.RunID})
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("history: no unsettled operation with that ID in this run: %w", ErrInvalid)
		}
		if err != nil {
			return err
		}
		if decision != "allowed" && (st.Outcome != decision || st.Effect != "none") {
			return fmt.Errorf("history: a refused operation settles as refused with no effect: %w", ErrInvalid)
		}
		var code *int64
		if st.ExitCode != nil {
			c := int64(*st.ExitCode)
			code = &c
		}
		if _, err = q.SettleOperation(ctx, sqldb.SettleOperationParams{
			SettledAt: nullInt(&now), Outcome: nullString(st.Outcome), Effect: nullString(st.Effect),
			ShellStatus: nullString(st.ShellStatus), ExitCode: nullInt(code), ID: id, RunID: p.RunID,
		}); err != nil {
			return err
		}
		if st.Change != nil {
			if err := insertChange(ctx, q, p.RunID, id, st.Change); err != nil {
				return err
			}
		}
		if !p.retain || st.Result == nil {
			return nil
		}
		// A nested result was never sent to the model: nothing to retain.
		if parent, err := q.OperationParent(ctx, sqldb.OperationParentParams{ID: id, RunID: p.RunID}); err != nil || parent.Valid {
			return err
		}
		return q.InsertContextResult(ctx, sqldb.InsertContextResultParams{
			OperationID: id, RunID: p.RunID, Content: st.Result.Content, IsError: boolInt(st.Result.IsError),
		})
	})
}

func insertChange(ctx context.Context, q *sqldb.Queries, runID, opID string, c *Change) error {
	seq, err := q.NextRecordSeq(ctx, runID)
	if err != nil {
		return err
	}
	sha, size := nullDigest(c.Before)
	return q.InsertChange(ctx, sqldb.InsertChangeParams{
		OperationID: opID, RunID: runID, Seq: seq, Path: c.Path, Created: boolInt(c.Created),
		BeforeSha256: sha, BeforeSize: size, AfterSha256: c.After.SHA256, AfterSize: c.After.Size,
	})
}

// Cancel durably records an accepted cancellation: the run is stopping
// and keeps the first acceptance time. It is idempotent and never changes a
// terminal state.
func (p *Pending) Cancel(ctx context.Context) error {
	return p.write(ctx, "record cancellation", func(q *sqldb.Queries, now int64) error {
		return q.AcceptCancel(ctx, sqldb.AcceptCancelParams{Now: nullInt(&now), RunID: p.RunID})
	})
}

func (st Settlement) validate() error {
	invalid := func(what string) error { return fmt.Errorf("history: invalid settlement: %s: %w", what, ErrInvalid) }
	switch {
	case !opOutcomes[st.Outcome], !effects[st.Effect]:
		return invalid("unknown outcome or effect")
	case !isLabel(st.ShellStatus):
		return invalid("shell status")
	case st.ConfirmedRemoteEdit && (st.Effect != "confirmed" || st.Outcome != "ok" || st.Change != nil):
		return invalid("a confirmed remote edit must succeed without a local change record")
	case (st.Effect == "confirmed") != (st.Change != nil || st.ConfirmedRemoteEdit):
		return invalid("a change is required exactly for a confirmed effect")
	case st.Change == nil:
		return nil
	}
	c := st.Change
	switch {
	case !validPath(c.Path):
		return invalid("path")
	case c.Created != (c.Before == nil):
		return invalid("a before digest is required exactly for a replaced file")
	case c.Before != nil && !c.Before.valid(), !c.After.valid():
		return invalid("digest")
	}
	return nil
}

// validPath reports whether p is a clean, slash-separated path inside the
// workspace, as stored in workspace changes.
func validPath(p string) bool {
	return p != "." && path.Clean(p) == p && filepath.IsLocal(filepath.FromSlash(p)) && !hasControl(p)
}

func (d Digest) valid() bool {
	return len(d.SHA256) == 64 && strings.Trim(d.SHA256, "0123456789abcdef") == "" && d.Size >= 0
}

// Inspect returns the work history of a run. runID may be a unique prefix
// of at least four characters. It reads no transcript text.
func (s *Store) Inspect(ctx context.Context, runID string) (RunRecord, error) {
	id, err := s.resolveRun(ctx, runID)
	if err != nil {
		return RunRecord{}, err
	}
	r, err := s.q.GetRunRecord(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return RunRecord{}, fmt.Errorf("history: %w", ErrNoWorkHistory)
	}
	if err != nil {
		return RunRecord{}, storageError("read work history", err)
	}
	if r.Format > supportedFormat {
		return RunRecord{}, newerFormat(id, r.Format)
	}
	rec := RunRecord{
		RunID: r.ID, ConversationID: r.ConversationID, InstructionSeq: r.InstructionSeq,
		Initiator: r.Initiator, AgentID: r.AgentID, InstanceID: r.InstanceID, Computer: r.Computer,
		Workspace: r.Workspace, Provider: r.Provider, Endpoint: r.Endpoint, Upstream: r.Upstream, Model: r.Model, Effort: r.Effort,
		State: r.State, Outcome: r.Outcome.String, StartedAt: time.Unix(0, r.StartedAt), FinishedAt: timeOf(r.FinishedAt),
		Format: int(r.Format), Retained: r.RetainContext == 1, ClientRequest: requestid.Display(r.ClientRequestID.String),
		FollowsRunID: r.FollowsRunID.String, SideOf: r.SideOfRunID.String, SideKind: r.SideKind.String,
		CancelAccepted: r.CancelAcceptedAt.Valid, HandoffOf: r.HandoffOf.String,
	}
	sizes, err := s.q.SnapshotSize(ctx, id)
	if err != nil {
		return RunRecord{}, storageError("read work history", err)
	}
	if len(sizes) == 1 {
		rec.SnapshotBytes = int(sizes[0])
	}
	replies, err := loadReplies(ctx, s.q, id, rec.Retained)
	if err != nil {
		return RunRecord{}, err
	}
	for _, reply := range replies {
		rec.Calls = append(rec.Calls, reply.Calls...)
	}
	if rec.Recovery, err = storedRecovery(ctx, s.q, id, r.ConversationID, replies); err != nil {
		return RunRecord{}, err
	}
	if !r.Outcome.Valid && rec.Recovery == nil {
		if rec.Live, err = s.live(r.ConversationID); err != nil {
			return RunRecord{}, err
		}
	}
	g, err := s.q.GetGrant(ctx, id)
	if err != nil {
		return RunRecord{}, storageError("read work history", err)
	}
	rec.Tools = storedTools(g.Mode)
	if legacyGrant(g.Granter) {
		rec.LegacyGrant = &GrantRecord{
			ID: g.ID, Mode: g.Mode, Scope: g.Scope, Root: g.Root, Granter: g.Granter, Via: g.Via,
			Duration: g.Duration, Bounded: g.Bounded == 1, At: time.Unix(0, g.CreatedAt),
		}
	}
	if err = s.delegationRecord(ctx, &rec, r.Outcome.Valid || rec.Recovery != nil); err != nil {
		return RunRecord{}, err
	}
	if rec.Entries, err = s.entries(ctx, id, rec.LegacyGrant != nil); err != nil {
		return RunRecord{}, err
	}
	steering, err := s.q.RunSteering(ctx, id)
	if err != nil {
		return RunRecord{}, storageError("read steering", err)
	}
	for _, st := range steering {
		rec.Steering = append(rec.Steering, Steering{
			ID: st.ID, RunID: id, Seq: int(st.Seq), State: steeringState(st.DeliveredRequestID, r.Outcome.Valid || rec.Recovery != nil),
			RequestID: st.DeliveredRequestID.String,
		})
	}
	return rec, nil
}

// delegationRecord adds the run's delegation link and children to rec.
func (s *Store) delegationRecord(ctx context.Context, rec *RunRecord, ended bool) error {
	link, err := s.q.GetDelegation(ctx, rec.RunID)
	if err != nil {
		return storageError("read delegations", err)
	}
	if len(link) == 1 {
		d := link[0]
		rec.DelegatedBy, rec.Depth, rec.AllowDelegation = d.ParentRunID, int(d.Depth), d.AllowDelegation == 1
		// The stored initiator keeps its 'user' CHECK value (migration
		// 0006); report that a parent run started the child. A legacy
		// child's grant likewise keeps via 'cli_flag'; report its
		// derivation from the parent's grant.
		rec.Initiator = "delegation"
		if rec.LegacyGrant != nil {
			rec.LegacyGrant.Via, rec.LegacyGrant.DerivedFrom = "delegation", d.ParentGrantID
		}
	}
	rec.Children, err = childLinks(ctx, s.q, rec.RunID, ended)
	return err
}

// entries reads the records of a run; legacy reports a run recorded with a
// legacy grant, whose operations name it.
func (s *Store) entries(ctx context.Context, runID string, legacy bool) ([]Entry, error) {
	reqs, err := s.q.ListRequests(ctx, runID)
	if err != nil {
		return nil, storageError("read work history", err)
	}
	ops, err := s.q.ListOperations(ctx, runID)
	if err != nil {
		return nil, storageError("read work history", err)
	}
	changes, err := s.q.ListChanges(ctx, runID)
	if err != nil {
		return nil, storageError("read work history", err)
	}
	out := make([]Entry, 0, len(reqs)+len(ops)+len(changes))
	for _, r := range reqs {
		out = append(out, Entry{Seq: r.Seq, Request: requestRecord(r)})
	}
	for _, o := range ops {
		out = append(out, Entry{Seq: o.Seq, Operation: operationRecord(o, legacy)})
	}
	for _, c := range changes {
		out = append(out, Entry{Seq: c.Seq, Change: &ChangeRecord{
			OperationID: c.OperationID, Path: c.Path, Created: c.Created == 1,
			Before: digestOf(c.BeforeSha256, c.BeforeSize), After: Digest{SHA256: c.AfterSha256, Size: c.AfterSize},
		}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

func requestRecord(r sqldb.ModelRequest) *RequestRecord {
	upstream := r.Upstream.String
	if !r.Upstream.Valid {
		upstream = "unknown"
	}
	return &RequestRecord{
		ID: r.ID, Number: int(r.Number), StartedAt: time.Unix(0, r.StartedAt), FinishedAt: timeOf(r.FinishedAt),
		Outcome: r.Outcome.String, Upstream: upstream, FinishReason: r.FinishReason.String,
		Usage: Usage{
			Input: intOf(r.InputTokens), Output: intOf(r.OutputTokens),
			CacheRead: intOf(r.CacheReadTokens), CacheWrite: intOf(r.CacheWriteTokens),
		},
	}
}

func operationRecord(o sqldb.Operation, legacy bool) *OperationRecord {
	effect := o.Effect.String
	if !o.Effect.Valid {
		effect = "unknown"
	}
	var code *int
	if o.ExitCode.Valid {
		c := int(o.ExitCode.Int64)
		code = &c
	}
	rec := &OperationRecord{
		ID: o.ID, RequestID: o.RequestID, CallID: o.CallID, Tool: o.Tool, Decision: o.Decision, Parent: o.ParentID.String,
		StartedAt: time.Unix(0, o.StartedAt), SettledAt: timeOf(o.SettledAt),
		Outcome: o.Outcome.String, Effect: effect, ShellStatus: o.ShellStatus.String, ExitCode: code,
		Before: digestOf(o.BeforeSha256, o.BeforeSize),
	}
	if legacy {
		rec.LegacyGrantID = o.GrantID
	}
	return rec
}

// Changes returns the changes of path by runs in workspace, oldest first.
// rel is workspace-relative and slash-separated.
func (s *Store) Changes(ctx context.Context, workspace, rel string) ([]PathChange, error) {
	if workspace == "" || !validPath(rel) {
		return nil, fmt.Errorf("history: invalid path query: %w", ErrInvalid)
	}
	rows, err := s.q.PathChanges(ctx, sqldb.PathChangesParams{Workspace: workspace, Path: rel})
	if err != nil {
		return nil, storageError("read work history", err)
	}
	out := make([]PathChange, len(rows))
	for i, r := range rows {
		out[i] = PathChange{
			RunID: r.RunID, ConversationID: r.ConversationID, OperationID: r.OperationID,
			InstructionSeq: r.InstructionSeq, Seq: r.Seq, Created: r.Created == 1,
			After: Digest{SHA256: r.AfterSha256, Size: r.AfterSize}, At: timeOf(r.SettledAt),
		}
	}
	return out, nil
}

// resolveRun maps a full run ID or unique prefix to a run.
func (s *Store) resolveRun(ctx context.Context, id string) (string, error) {
	id = strings.ToLower(id)
	if len(id) < minPrefix || len(id) > idLen || strings.Trim(id, "0123456789abcdef") != "" {
		return "", fmt.Errorf("history: %w", ErrRunNotFound)
	}
	ids, err := s.q.FindRun(ctx, sqldb.FindRunParams{Low: id, High: id + "g"})
	if err != nil {
		return "", storageError("find run", err)
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("history: %w", ErrRunNotFound)
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("history: %w", ErrRunAmbiguous)
}

func isID(s string) bool {
	return len(s) == idLen && strings.Trim(s, "0123456789abcdef") == ""
}

// isLabel reports whether s is a short identifier without control characters.
func isLabel(s string) bool {
	return len(s) <= maxLabel && !hasControl(s)
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

func negative(v *int64) bool { return v != nil && *v < 0 }

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func nullInt(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

func nullDigest(d *Digest) (sql.NullString, sql.NullInt64) {
	if d == nil {
		return sql.NullString{}, sql.NullInt64{}
	}
	return nullString(d.SHA256), nullInt(&d.Size)
}

func intOf(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

func digestOf(sha sql.NullString, size sql.NullInt64) *Digest {
	if !sha.Valid {
		return nil
	}
	return &Digest{SHA256: sha.String, Size: size.Int64}
}

func timeOf(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.Unix(0, v.Int64)
}
