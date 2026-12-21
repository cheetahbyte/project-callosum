package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Delegation hands a brief to a child run in a new conversation in the same
// workspace and endpoint. Admission, the child's terminal record with its notice, notice
// delivery, the finalization verdict and a subtree stop are each one
// immediate transaction, so they serialize against each other. Rules
// (depth, the delegation setting, shared limits) are not decided here: they come from the caller's Policy, called inside those
// transactions with facts read in them. Only the schema CHECKs on depth and
// the delegation setting remain as a backstop.
//
// Operational rows hold no briefs or results: the brief is the child's user
// message and a notice's summary lives in the transcript-side
// delegation_notices table.
//
// A child is an agent run, offered the same tools as any other (ADR 0011).

// Bounds of delegation payloads.
const (
	MaxBriefBytes  = 16384 // the longest brief a caller should offer; the Policy enforces its own limit
	MaxNoticeBytes = 8192  // the longest notice summary, marker included
)

// noticeCut ends a summary cut to MaxNoticeBytes.
const noticeCut = "\n[truncated: the delegated result exceeded 8192 bytes]"

// Notice states of ChildLink.Notice.
const (
	NoticeNone        = "none"        // the child has not settled
	NoticePending     = "pending"     // recorded, not yet delivered to the live parent
	NoticeDelivered   = "delivered"   // sent to the parent in a model request
	NoticeUndelivered = "undelivered" // the parent ended without receiving it
)

var (
	// ErrLimit refuses a model request beyond the delegation tree's shared
	// limits. Nothing was recorded and the store is not failed.
	ErrLimit = errors.New("the delegation tree reached a shared limit")
	// ErrRefused refuses an admission by policy or because the parent's
	// lifecycle admits no more work. Nothing was recorded and the store is
	// not failed. Its text, "delegation refused: REASON", is safe to show
	// the model; a policy refusal also wraps the policy's own error.
	ErrRefused = errors.New("delegation refused")
)

// AdmissionFacts are what a Policy decides an admission from. They are read
// in the admission transaction.
type AdmissionFacts struct {
	ParentDepth            int  // 0 for the root
	ParentAllowsDelegation bool // true for the root; a child's own allow_delegation
	AllowDelegation        bool // requested for the child
	TreeActive             int  // unsettled descendants in the tree, the root excluded
	TreeChildren           int  // descendants ever admitted in the tree
	TreeRequests           int  // model requests recorded across the tree
	BriefBytes             int
	// Brief is for validation only. It never reaches an error of this
	// package; a policy error must not quote it either.
	Brief string
}

// SpendFacts are what a Policy decides a model request from. They are read
// in the request's transaction.
type SpendFacts struct {
	Depth                  int
	TreeLive, TreeRequests int   // TreeLive counts unsettled runs, the root included
	TreeInput, TreeOutput  int64 // reported tokens across the tree; missing counts as 0
}

// Policy decides; nil errors admit. Both funcs must be pure (no I/O, no
// locks): they run inside an immediate transaction. Their errors must be
// safe to show the model.
type Policy struct {
	Admit func(AdmissionFacts) error
	Spend func(SpendFacts) error
}

// ModelTarget is the upstream, model and reasoning effort of one run.
// An empty effort sends none.
type ModelTarget struct{ Upstream, Model, Effort string }

// ChildRequest is a parent's validated delegation call.
type ChildRequest struct {
	RequestID, CallID, OperationID string // the parent's request, call and operation that asked
	Brief                          string
	AllowDelegation                bool
	// Target is the complete, validated choice, or nil to inherit the parent run's.
	// The endpoint is always the parent run's.
	Target *ModelTarget
}

// Child is an admitted child run.
type Child struct {
	RunID, ConversationID string
	Depth                 int
	Duplicate             bool     // replayed admission: nothing new, Pending is nil
	Pending               *Pending // the child's accepted turn, lock held; inherits the parent's Policy
}

// Notice is a child's terminal notice for its direct parent.
type Notice struct {
	ChildRunID, CallID, Outcome, Summary string
	// Superseded is set as it would be delivered now (PendingNotices,
	// CloseVerdict) or as it was delivered (DeliveredNotice).
	Superseded bool
}

// TurnNotice is a child's notice as a turn of its parent's conversation
// holds it.
type TurnNotice struct {
	Notice
	// State is NoticeDelivered, NoticeUndelivered (the parent ended without
	// receiving it) or NoticePending (the parent is live).
	State string
	// RequestID is the parent's request that delivered it, or "".
	RequestID string
}

// Closing is the finalization verdict of a final reply. At most one of
// Steering and Notices is set; then the run must make another request.
type Closing struct {
	Steering    []Steering
	Notices     []Notice
	Outstanding int  // unsettled direct children
	Closed      bool // acceptance closed: the reply completes the run
}

// ChildLink describes a child of a run, without brief or summary text.
type ChildLink struct {
	RunID, RequestID, CallID, Outcome, Notice, DeliveredRequest string
	// LegacyMode is the legacy grant mode of a child recorded before ADR
	// 0011 (none or read_only); empty for a later child.
	LegacyMode                  string
	Depth, ObjectiveRev         int
	AllowDelegation, Superseded bool
}

// Delegate admits a child run for the brief r asks for, in one immediate
// transaction: the child's conversation, run, user message (the brief),
// work record as an agent run and its link to the parent's request, call
// and operation. The child's conversation lock
// is taken before the commit and held by the returned Pending.
//
// The same (request, call) again returns the original child with Duplicate
// set when the brief, allow_delegation and target match, and fails with ErrInvalid
// otherwise. A lifecycle or policy refusal wraps ErrRefused.
func (p *Pending) Delegate(ctx context.Context, r ChildRequest) (Child, error) {
	switch {
	case p.lock == nil:
		return Child{}, fmt.Errorf("history: turn already closed: %w", ErrInvalid)
	case p.policy == nil:
		return Child{}, fmt.Errorf("history: the run is not part of a delegation tree: %w", ErrInvalid)
	case !isID(r.RequestID), !isID(r.OperationID), r.CallID == "", !isLabel(r.CallID):
		return Child{}, fmt.Errorf("history: invalid delegation request: %w", ErrInvalid)
	case r.Target != nil && (r.Target.Upstream == "" || r.Target.Model == ""):
		return Child{}, fmt.Errorf("history: incomplete delegated target: %w", ErrInvalid)
	}
	sum := sha256.Sum256([]byte(r.Brief))
	brief := hex.EncodeToString(sum[:])
	child := &Pending{
		ID: p.s.newID(), RunID: randomID(), storageRow: randomID(), s: p.s, retain: p.retain,
		AllowsDelegation: r.AllowDelegation, ParentRunID: p.RunID, Tools: true, policy: p.policy,
	}
	// Held from before the commit, so no recovery sweep can see the child
	// without its owner.
	lock, err := lockTry(p.s.root, "turns/"+child.ID+".lock")
	if err != nil {
		return Child{}, err
	}
	child.lock = lock
	var dup *Child
	err = p.s.writeTx(ctx, "admit delegation", func(q *sqldb.Queries, now int64) error {
		parent, readErr := q.AdmissionParent(ctx, p.RunID)
		if readErr != nil {
			return readErr
		}
		target := ModelTarget{Upstream: parent.Upstream, Model: parent.Model, Effort: parent.Effort}
		if r.Target != nil {
			target = *r.Target
		}
		if dup, readErr = replay(ctx, q, p.RunID, r, brief, target); readErr != nil || dup != nil {
			return readErr
		}
		return p.admit(ctx, q, child, r, brief, parent, target, now)
	})
	if err != nil || dup != nil {
		_ = lock.Close() // nothing of the new child was committed
		if err != nil {
			return Child{}, err
		}
		return *dup, nil
	}
	return Child{RunID: child.RunID, ConversationID: child.ID, Depth: child.Depth, Pending: child}, nil
}

// replay returns the original child of an admission with r's key, or
// ErrInvalid when that key was admitted with other input.
func replay(ctx context.Context, q *sqldb.Queries, parent string, r ChildRequest, brief string, target ModelTarget) (*Child, error) {
	rows, err := q.DelegationByKey(ctx, sqldb.DelegationByKeyParams{ParentRunID: parent, RequestID: r.RequestID, CallID: r.CallID})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	d := rows[0]
	if d.BriefSha256 != brief || (d.AllowDelegation == 1) != r.AllowDelegation ||
		target != (ModelTarget{Upstream: d.Upstream, Model: d.Model, Effort: d.Effort}) {
		return nil, fmt.Errorf("history: that delegation was already admitted with other input: %w", ErrInvalid)
	}
	return &Child{RunID: d.ChildRunID, ConversationID: d.ConversationID, Depth: int(d.Depth), Duplicate: true}, nil
}

// admit checks the parent's lifecycle and the policy, then records child.
func (p *Pending) admit(ctx context.Context, q *sqldb.Queries, child *Pending, r ChildRequest, brief string,
	parent sqldb.AdmissionParentRow, target ModelTarget, now int64,
) error {
	switch {
	case parent.Outcome.Valid || parent.Decided:
		return refuse(fmt.Errorf("%w: the parent run has ended", ErrRefused))
	case parent.CancelAcceptedAt.Valid:
		return refuse(fmt.Errorf("%w: the parent run is stopping", ErrRefused))
	case parent.ClosingAt.Valid:
		return refuse(fmt.Errorf("%w: the parent run is finishing", ErrRefused))
	}
	stopping, err := q.CancelledAncestors(ctx, p.RunID)
	if err != nil {
		return err
	}
	if stopping > 0 {
		return refuse(fmt.Errorf("%w: an ancestor run is stopping", ErrRefused))
	}
	n, err := q.DelegateOperation(ctx, sqldb.DelegateOperationParams{ID: r.OperationID, RunID: p.RunID, RequestID: r.RequestID, CallID: r.CallID})
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("history: no unsettled allowed operation for that request and call in this run: %w", ErrInvalid)
	}
	link, err := q.GetDelegation(ctx, p.RunID)
	if err != nil {
		return err
	}
	depth, allows, root := 0, true, p.RunID
	if len(link) == 1 {
		depth, allows, root = int(link[0].Depth), link[0].AllowDelegation == 1, link[0].RootRunID
	}
	tree, err := q.TreeCounts(ctx, root)
	if err != nil {
		return err
	}
	if refused := p.policy.Admit(AdmissionFacts{
		ParentDepth: depth, ParentAllowsDelegation: allows,
		AllowDelegation: r.AllowDelegation, TreeActive: int(tree.Active), TreeChildren: int(tree.Children),
		TreeRequests: int(tree.Requests), BriefBytes: len(r.Brief), Brief: r.Brief,
	}); refused != nil {
		return refuse(fmt.Errorf("%w: %w", ErrRefused, refused))
	}
	rev, err := q.DeliveredSteeringCount(ctx, p.RunID)
	if err != nil {
		return err
	}
	activity, err := q.NextActivity(ctx)
	if err != nil {
		return err
	}
	if err := q.InsertConversation(ctx, sqldb.InsertConversationParams{
		ID: child.ID, Workspace: parent.Workspace, Endpoint: parent.Endpoint, Upstream: target.Upstream, Model: target.Model,
		CreatedAt: now, UpdatedAt: now, Activity: activity,
	}); err != nil {
		return err
	}
	child.Depth, child.root = depth+1, root
	o := Options{Tools: true, Retain: p.retain}
	if err := p.s.insertRun(ctx, q, child, parent.Workspace, r.Brief, randomID(), o, now); err != nil {
		return err
	}
	if err := recordModelTarget(ctx, q, child.RunID, target, nil, ""); err != nil {
		return err
	}
	return q.InsertDelegation(ctx, sqldb.InsertDelegationParams{
		ChildRunID: child.RunID, ParentRunID: p.RunID, RootRunID: root, Depth: int64(child.Depth),
		AllowDelegation: boolInt(r.AllowDelegation), RequestID: r.RequestID, CallID: r.CallID, OperationID: r.OperationID,
		// The parent's storage row in grants, which the schema requires.
		ParentGrantID: parent.GrantID, BriefSha256: brief, ObjectiveRev: rev, AcceptedAt: now,
	})
}

func recordModelTarget(ctx context.Context, q *sqldb.Queries, run string, target ModelTarget, choice *ModelTarget, expectedRunID string) error {
	row := sqldb.InsertRunModelTargetParams{RunID: run, Upstream: target.Upstream, Model: target.Model, Effort: target.Effort}
	if choice != nil {
		row.RequestedUpstream = sql.NullString{String: choice.Upstream, Valid: true}
		row.RequestedModel = sql.NullString{String: choice.Model, Valid: true}
		row.RequestedEffort = sql.NullString{String: choice.Effort, Valid: true}
		row.ExpectedRunID = sql.NullString{String: expectedRunID, Valid: true}
	}
	return q.InsertRunModelTarget(ctx, row)
}

// spend asks the policy whether p may record one more model request.
func (p *Pending) spend(ctx context.Context, q *sqldb.Queries) error {
	if p.policy == nil {
		return nil
	}
	tree, err := q.TreeCounts(ctx, p.root)
	if err != nil {
		return err
	}
	if err := p.policy.Spend(SpendFacts{
		Depth: p.Depth, TreeLive: int(tree.Active + tree.RootLive), TreeRequests: int(tree.Requests),
		TreeInput: tree.InputTokens, TreeOutput: tree.OutputTokens,
	}); err != nil {
		return refuse(fmt.Errorf("history: %w: %w", ErrLimit, err))
	}
	return nil
}

// deliverNotices marks the named pending notices of p's children delivered
// by request id, with superseded as of now.
func (p *Pending) deliverNotices(ctx context.Context, q *sqldb.Queries, id string, notices []string, now int64) error {
	if len(notices) == 0 {
		return nil
	}
	steered, err := q.DeliveredSteeringCount(ctx, p.RunID)
	if err != nil {
		return err
	}
	for _, child := range notices {
		link, err := q.GetDelegation(ctx, child)
		if err != nil {
			return err
		}
		if len(link) != 1 || link[0].ParentRunID != p.RunID {
			return fmt.Errorf("history: notice is not pending for this run: %w", ErrInvalid)
		}
		superseded := boolInt(steered > link[0].ObjectiveRev)
		n, err := q.DeliverNotice(ctx, sqldb.DeliverNoticeParams{
			RequestID: nullString(id), Now: nullInt(&now), Superseded: nullInt(&superseded), ChildRunID: child, ParentRunID: p.RunID,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("history: notice is not pending for this run: %w", ErrInvalid)
		}
	}
	return nil
}

// PendingNotices returns the undelivered notices of the run's children in
// record order.
func (p *Pending) PendingNotices(ctx context.Context) ([]Notice, error) {
	if err := p.writable(); err != nil {
		return nil, err
	}
	out, err := pendingNotices(ctx, p.s.q, p.RunID)
	if err != nil {
		return nil, storageError("read notices", err)
	}
	return out, nil
}

// pendingNotices reads the undelivered notices of a live run's children. A
// run with an outcome or a recovery decision has none.
func pendingNotices(ctx context.Context, q *sqldb.Queries, run string) ([]Notice, error) {
	rows, err := q.PendingNotices(ctx, run)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	steered, err := q.DeliveredSteeringCount(ctx, run)
	if err != nil {
		return nil, err
	}
	out := make([]Notice, len(rows))
	for i, r := range rows {
		out[i] = Notice{ChildRunID: r.ChildRunID, CallID: r.CallID, Outcome: r.Outcome, Summary: r.Summary, Superseded: steered > r.ObjectiveRev}
	}
	return out, nil
}

// DeliveredNotice returns the notice of childRunID when it is a direct
// child of this run and its notice was delivered to this run. Any other ID
// reports false, alike.
func (p *Pending) DeliveredNotice(ctx context.Context, childRunID string) (Notice, bool, error) {
	if !isID(childRunID) {
		return Notice{}, false, nil
	}
	rows, err := p.s.q.DeliveredNotice(ctx, sqldb.DeliveredNoticeParams{ChildRunID: childRunID, ParentRunID: p.RunID})
	if err != nil {
		return Notice{}, false, storageError("read notices", err)
	}
	if len(rows) == 0 {
		return Notice{}, false, nil
	}
	r := rows[0]
	return Notice{ChildRunID: r.ChildRunID, CallID: r.CallID, Outcome: r.Outcome, Summary: r.Summary, Superseded: r.Superseded.Int64 == 1}, true, nil
}

// CloseVerdict is called when a final reply would complete the run. In one
// transaction it returns, without changing anything: the pending steering;
// else the undelivered notices; else, unless force, the number of
// unsettled direct children. Otherwise it closes acceptance (Closed), after
// which Steer refuses the run and Delegate refuses it as parent. Finish is
// still required.
func (p *Pending) CloseVerdict(ctx context.Context, force bool) (Closing, error) {
	var c Closing
	err := p.write(ctx, "close acceptance", func(q *sqldb.Queries, now int64) error {
		c = Closing{}
		rows, err := q.PendingSteering(ctx, p.RunID)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			c.Steering = p.pending(rows)
			return nil
		}
		if c.Notices, err = pendingNotices(ctx, q, p.RunID); err != nil || len(c.Notices) > 0 {
			return err
		}
		n, err := q.UnsettledChildren(ctx, p.RunID)
		if err != nil {
			return err
		}
		c.Outstanding = int(n)
		if n > 0 && !force {
			return nil
		}
		c.Closed = true
		return q.CloseAcceptance(ctx, sqldb.CloseAcceptanceParams{Now: nullInt(&now), RunID: p.RunID})
	})
	if err != nil {
		return Closing{}, err
	}
	return c, nil
}

// StopSubtree records an accepted cancellation for every unsettled
// descendant of runID, at any depth, in one transaction and returns their
// run IDs. It works whether or not runID itself has finished, is
// idempotent and never touches a run with an outcome or recovery decision.
func (s *Store) StopSubtree(ctx context.Context, runID string) ([]string, error) {
	if !isID(runID) {
		return nil, fmt.Errorf("history: invalid run ID: %w", ErrInvalid)
	}
	var stopped []string
	err := s.writeTx(ctx, "stop subtree", func(q *sqldb.Queries, now int64) error {
		ids, err := q.UnsettledDescendants(ctx, runID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := q.AcceptCancel(ctx, sqldb.AcceptCancelParams{Now: nullInt(&now), RunID: id}); err != nil {
				return err
			}
		}
		stopped = ids
		return nil
	})
	if err != nil {
		return nil, err
	}
	return stopped, nil
}

// noticeSummary is a child's notice text: its capped answer when it
// completed, else a safe line from its outcome and failure message, never
// partial text.
func noticeSummary(outcome, answer, failure string) string {
	switch {
	case outcome == "completed" && answer == "":
		return "The delegated run completed without an answer."
	case outcome == "completed":
		return capNotice(answer)
	case failure == "":
		return "The delegated run ended with outcome=" + outcome + "."
	}
	return capNotice("The delegated run ended with outcome=" + outcome + ": " + failure)
}

// recoverySummary is the notice text of a child recovered after its owner
// died: its disposition and call counts.
func recoverySummary(rec Recovery) string {
	why := "its process ended before it finished"
	if rec.Disposition == "stopped" {
		why = "its process ended after its cancellation was accepted"
	}
	return fmt.Sprintf("The delegated run ended with outcome=%s: %s. Operations: %d confirmed, %d unknown, %d not started. Nothing was replayed.",
		rec.Disposition, why, rec.Confirmed, rec.Unknown, rec.NotStarted)
}

// capNotice cuts s to MaxNoticeBytes on a rune boundary, with a marker.
func capNotice(s string) string {
	if len(s) <= MaxNoticeBytes {
		return s
	}
	cut := MaxNoticeBytes - len(noticeCut)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + noticeCut
}

// conversationNotices reads the notices of the children of every run of a
// conversation, by parent run. Superseded is as delivered, or, for a
// notice not delivered, as it would be delivered now: whether the parent
// delivered steering after the brief was issued. steering holds the
// conversation's steering by run; ended whether each run has ended.
func conversationNotices(ctx context.Context, q *sqldb.Queries, conversation string, steering map[string][]Steering, ended map[string]bool) (map[string][]TurnNotice, error) {
	rows, err := q.ConversationNotices(ctx, conversation)
	if err != nil {
		return nil, err
	}
	steered := map[string]int64{}
	for run, list := range steering {
		for _, s := range list {
			if s.State == SteeringDelivered {
				steered[run]++
			}
		}
	}
	out := map[string][]TurnNotice{}
	for _, r := range rows {
		superseded := steered[r.ParentRunID] > r.ObjectiveRev
		if r.DeliveredRequestID.Valid {
			superseded = r.Superseded.Int64 == 1
		}
		out[r.ParentRunID] = append(out[r.ParentRunID], TurnNotice{
			Notice: Notice{ChildRunID: r.ChildRunID, CallID: r.CallID, Outcome: r.Outcome, Summary: r.Summary, Superseded: superseded},
			State:  noticeState(sql.NullInt64{Valid: true}, r.DeliveredRequestID, ended[r.ParentRunID]), RequestID: r.DeliveredRequestID.String,
		})
	}
	return out, nil
}

// childLinks reads the children of a run whose end (an outcome or recovery
// decision) is ended.
func childLinks(ctx context.Context, q *sqldb.Queries, run string, ended bool) ([]ChildLink, error) {
	rows, err := q.ChildLinks(ctx, run)
	if err != nil {
		return nil, storageError("read delegations", err)
	}
	var out []ChildLink
	for _, r := range rows {
		out = append(out, ChildLink{
			RunID: r.ChildRunID, RequestID: r.RequestID, CallID: r.CallID,
			Outcome: turnOutcome(r.Outcome, r.Disposition), Notice: noticeState(r.NoticeAt, r.DeliveredRequestID, ended),
			DeliveredRequest: r.DeliveredRequestID.String, Depth: int(r.Depth), ObjectiveRev: int(r.ObjectiveRev),
			AllowDelegation: r.AllowDelegation == 1, Superseded: r.Superseded.Int64 == 1,
		})
		if legacyGrant(r.Granter) {
			out[len(out)-1].LegacyMode = r.Mode
		}
	}
	return out, nil
}

func noticeState(recorded sql.NullInt64, delivered sql.NullString, parentEnded bool) string {
	switch {
	case !recorded.Valid:
		return NoticeNone
	case delivered.Valid:
		return NoticeDelivered
	case parentEnded:
		return NoticeUndelivered
	}
	return NoticePending
}
