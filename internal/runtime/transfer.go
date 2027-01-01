package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const maxTransferInstructions = 16 << 10

var (
	ErrNothingToCompact  = history.ErrNothingToCompact
	ErrConversationInUse = errors.New("the conversation is still working or waits for delegated work; try again when it has finished")
)

type (
	CompactionView struct {
		Version      int    `json:"version"`
		ID           string `json:"id"`
		ThroughRunID string `json:"through_run_id"`
		Summary      string `json:"summary"`
		BeforeBytes  int    `json:"before_bytes"`
		AfterBytes   int    `json:"after_bytes"`
	}
	HandoffSummaryView struct {
		Version int    `json:"version"`
		ID      string `json:"id"`
		Summary string `json:"summary"`
	}
)

func (rt *Runtime) CompactConversation(ctx context.Context, id, instructions string) (CompactionView, error) {
	view := CompactionView{Version: ReadVersion}
	err := rt.withConversation(ctx, id, func(store *history.Store, root string) error {
		src, err := transferSource(ctx, store, root, id)
		if err != nil {
			return err
		}
		if len(src.Turns) == 1 && src.Turns[0].Checkpoint != "" {
			return ErrNothingToCompact
		}
		summary, err := rt.summarize(ctx, store, root, src, instructions)
		if err != nil {
			return err
		}
		before, err := contextBytes(store, src.Turns)
		if err != nil {
			return err
		}
		after, err := contextBytes(store, []history.Turn{history.CheckpointTurn(src, summary)})
		if err != nil {
			return err
		}
		if after >= before {
			return &inference.SummaryError{Message: fmt.Sprintf("the summary would take %d bytes, no less than the %d bytes of the conversation", after, before)}
		}
		if err = store.SaveCheckpoint(ctx, src, summary); err != nil {
			return err
		}
		view.ID, view.ThroughRunID, view.Summary, view.BeforeBytes, view.AfterBytes = src.ConversationID, src.ThroughRunID, summary, before, after
		return nil
	})
	return view, err
}

func (rt *Runtime) SummarizeHandoff(ctx context.Context, id, instructions string) (HandoffSummaryView, error) {
	view := HandoffSummaryView{Version: ReadVersion}
	err := rt.withConversation(ctx, id, func(store *history.Store, root string) error {
		src, err := transferSource(ctx, store, root, id)
		if err != nil {
			return err
		}
		view.ID = src.ConversationID
		view.Summary, err = rt.summarize(ctx, store, root, src, instructions)
		return err
	})
	return view, err
}

func transferSource(ctx context.Context, store *history.Store, root, id string) (history.TransferSource, error) {
	src, err := store.TransferSource(ctx, root, id)
	if errors.Is(err, history.ErrHandoffLive) || errors.Is(err, history.ErrHandoffDelegating) {
		err = ErrConversationInUse
	}
	return src, err
}

func (rt *Runtime) summarize(ctx context.Context, store *history.Store, root string, src history.TransferSource, instructions string) (string, error) {
	if instructions != "" && !validText(instructions, maxTransferInstructions) {
		return "", &inference.InputError{Field: "instructions", Message: "the instructions must be at most 16 KiB of text"}
	}
	req := Request{Conversation: src.ConversationID, Prompt: "Summarize"}
	eff, err := rt.loadSettings(req.Model)
	if err != nil {
		return "", err
	}
	kept, _, err := savedTarget(ctx, store, root, eff, admission{Request: req})
	if err != nil {
		return "", err
	}
	cfg, err := rt.target(ctx, kept.Effective, req)
	if refused, ok := errors.AsType[*RefusalError](err); ok {
		err = &inference.InputError{Field: "model", Message: refused.Detail}
	}
	if err != nil {
		return "", err
	}
	summary, err := inference.Summarize(ctx, cfg, priorTurns(store, src.Turns), instructions)
	if err == nil && src.Unknown != "" {
		summary += "\n\nRecorded by Callosum:\n" + src.Unknown
	}
	return summary, err
}

func contextBytes(store *history.Store, turns []history.Turn) (int, error) {
	sizes, err := inference.MeasureContext(priorTurns(store, turns))
	total := 0
	for _, s := range sizes {
		total += s.Bytes
	}
	return total, err
}
