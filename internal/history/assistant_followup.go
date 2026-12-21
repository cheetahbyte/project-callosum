package history

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

var (
	// ErrResponsibilityNoConversation means no trigger has admitted a run.
	ErrResponsibilityNoConversation = errors.New("responsibility has no admitted conversation in this workspace")
	// ErrResponsibilityAmbiguous means multiple conversations tie for latest.
	ErrResponsibilityAmbiguous = errors.New("responsibility has multiple equally recent conversations")
	// ErrResponsibilityTargetChanged means the selected conversation or head changed.
	ErrResponsibilityTargetChanged = errors.New("responsibility conversation changed before admission; choose again")
	// ErrResponsibilityOwnershipConflict means a project agent took over.
	ErrResponsibilityOwnershipConflict = errors.New("a project agent is now responsible for the conversation")
)

// AssistantRoute pins the newest attributed conversation and its head at selection.
type AssistantRoute struct {
	ResponsibilityID, ConversationID, HeadRunID, FirstRunID string
}

// AssistantFollowUpTarget selects only durably linked responsibility conversations.
func (s *Store) AssistantFollowUpTarget(ctx context.Context, workspace, id string) (AssistantRoute, error) {
	route, _, err := assistantFollowUpTarget(ctx, s.q, workspace, id)
	if r, ok := errors.AsType[*refusal](err); ok {
		return AssistantRoute{}, r.err
	}
	if err != nil {
		return AssistantRoute{}, storageError("read responsibility conversation", err)
	}
	return route, nil
}

func assistantFollowUpTarget(ctx context.Context, q *sqldb.Queries, workspace, id string) (AssistantRoute, Responsibility, error) {
	r, err := activeResponsibility(ctx, q, workspace, id)
	if err != nil {
		return AssistantRoute{}, r, err
	}
	rows, err := q.AssistantConversationCandidates(ctx, sqldb.AssistantConversationCandidatesParams{
		ResponsibilityID: r.ID, AssistantID: r.AssistantID, Workspace: workspace,
	})
	if err != nil {
		return AssistantRoute{}, r, err
	}
	if len(rows) == 0 {
		return AssistantRoute{}, r, refuse(ErrResponsibilityNoConversation)
	}
	if len(rows) > 1 && rows[0].StartedAt == rows[1].StartedAt {
		return AssistantRoute{}, r, refuse(ErrResponsibilityAmbiguous)
	}
	first := rows[0]
	holders, err := q.ConversationHolder(ctx, nullString(first.ConversationID))
	if err != nil {
		return AssistantRoute{}, r, err
	}
	if len(holders) != 0 {
		return AssistantRoute{}, r, refuse(ErrResponsibilityOwnershipConflict)
	}
	head, err := q.LatestRun(ctx, first.ConversationID)
	if err != nil {
		return AssistantRoute{}, r, err
	}
	if len(head) != 1 {
		return AssistantRoute{}, r, refuse(ErrResponsibilityTargetChanged)
	}
	return AssistantRoute{ResponsibilityID: id, ConversationID: first.ConversationID, HeadRunID: head[0], FirstRunID: first.FirstRunID}, r, nil
}

// AssistantFollowUpReplay checks for an earlier submission before routing to
// the current conversation. A retry never moves to a newer conversation.
func (s *Store) AssistantFollowUpReplay(ctx context.Context, b Binding, id, prompt string, o Options) error {
	o.ClientRequest = requestid.Key(ctx, o.ClientRequest)
	refusal, err := assistantFollowUpDuplicate(ctx, s.q, b, id, prompt, o)
	if err != nil {
		return storageError("check responsibility follow-up request", err)
	}
	return refusal
}

func assistantFollowUpDuplicate(ctx context.Context, q *sqldb.Queries, b Binding, id, prompt string, o Options) (refused, err error) {
	work, err := q.AssistantWorkByRequest(ctx, o.ClientRequest)
	if err != nil {
		return nil, err
	}
	runs, err := q.ClientRequest(ctx, nullString(o.ClientRequest))
	if err != nil {
		return nil, err
	}
	steering, err := q.SteeringRequest(ctx, o.ClientRequest)
	if err != nil {
		return nil, err
	}
	if len(work) == 0 && len(runs) == 0 && len(steering) == 0 {
		return nil, nil
	}
	if len(work) == 1 && len(runs) == 1 {
		w, r := work[0], runs[0]
		if w.ResponsibilityID == id && w.RunID.String == r.ID && r.Seq > 1 && r.Workspace == b.Workspace && r.Prompt == prompt {
			if refused, err := checkRequestModelChoice(ctx, q, r.ID, b.Endpoint, o); err != nil || refused != nil {
				return refused, err
			}
			return &DuplicateError{RunID: r.ID, ConversationID: r.ConversationID, Outcome: turnOutcome(r.Outcome, r.Disposition)}, nil
		}
	}
	return fmt.Errorf("history: %w: %w", ErrRequestReused, ErrInvalid), nil
}

// prepareAssistantWork returns the work ID to link to the admitted run.
func (s *Store) prepareAssistantWork(ctx context.Context, q *sqldb.Queries, workspace string, p *Pending, o Options, now int64) (string, error) {
	if o.AssistantRoute == nil {
		return o.AssistantTriggerID, nil
	}
	return p.RunID, s.acceptAssistantFollowUp(ctx, q, workspace, p, o, now)
}

// acceptAssistantFollowUp checks the exact target again in the acceptance
// transaction, which serializes it with new work and EndResponsibility.
func (s *Store) acceptAssistantFollowUp(ctx context.Context, q *sqldb.Queries, workspace string, p *Pending, o Options, now int64) error {
	route, r, err := assistantFollowUpTarget(ctx, q, workspace, o.AssistantRoute.ResponsibilityID)
	if err != nil {
		return err
	}
	if route != *o.AssistantRoute || route.ConversationID != p.ID || route.HeadRunID != p.FollowsRunID {
		return refuse(ErrResponsibilityTargetChanged)
	}
	a, err := getAssistant(ctx, q, r.AssistantID)
	if err != nil {
		return err
	}
	memory, err := s.scopedAssistantMemory(ctx, q, r)
	if err != nil {
		return err
	}
	// The first prompt was generated by Trigger, not written by the user.
	// Do not replay its old memory brief. Leave the durable transcript and all
	// actual messages intact, including answers that may discuss past memories.
	if len(p.Prior) == 0 || p.Prior[0].RunID != route.FirstRunID {
		return refuse(ErrResponsibilityTargetChanged)
	}
	p.Prior[0].Prompt = "[The user triggered this responsibility. The runtime supplies its current context with the next instruction.]"
	p.assistantContext = assistantFollowUpContext(a, r, memory)
	return q.InsertAssistantWork(ctx, sqldb.InsertAssistantWorkParams{
		ID: p.RunID, AssistantID: r.AssistantID, ResponsibilityID: r.ID, RequestID: o.ClientRequest, TriggeredAt: now,
	})
}

func assistantFollowUpContext(a Assistant, r Responsibility, memory []Memory) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Current responsibility context for persistent assistant %q (ID %s):\nResponsibility %s: %s\n", a.Name, a.ID, r.ID, r.Objective)
	if len(memory) == 0 {
		b.WriteString("No current memory entries.")
		return b.String()
	}
	b.WriteString("The user explicitly saved these memory entries:\n")
	for _, m := range memory {
		scope := "assistant"
		if m.ResponsibilityID != "" {
			scope = "this responsibility"
		}
		fmt.Fprintf(&b, "- (%s, memory %s) %q\n", scope, m.ID, m.Text)
	}
	return b.String()
}
