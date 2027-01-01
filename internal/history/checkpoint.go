package history

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

const OutcomeCompacted = "compacted"

var ErrNothingToCompact = errors.New("nothing new to compact: the conversation has no turn after its last compaction")

const checkpointHeader = "[Callosum checkpoint: the earlier turns of this conversation were compacted into the model-written summary below. " +
	"Nothing from them will run again. Verify the current workspace state instead of assuming it.]"

type TransferSource struct {
	ConversationID, ThroughRunID string
	Turns                        []Turn
	Unknown                      string
}

func (s *Store) TransferSource(ctx context.Context, workspace, id string) (TransferSource, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return TransferSource{}, err
	}
	release, err := s.lockSource(ctx, id)
	if err != nil {
		return TransferSource{}, err
	}
	defer release()
	src := TransferSource{ConversationID: id}
	err = s.writeTx(ctx, "read the conversation to summarize", func(q *sqldb.Queries, now int64) (err error) {
		if _, err = s.recoverDead(ctx, q, id, now); err != nil {
			return err
		}
		all, err := turns(ctx, q, id)
		if err != nil {
			return refuseRunError(err)
		}
		if len(all) == 0 {
			return refuse(fmt.Errorf("history: %w", ErrNoWorkHistory))
		}
		if err = settledDescendants(ctx, q, all); err != nil {
			return err
		}
		src.ThroughRunID, src.Unknown = all[len(all)-1].RunID, unknownCalls(all)
		src.Turns, err = compacted(ctx, q, id, all)
		return err
	})
	return src, err
}

func (s *Store) SaveCheckpoint(ctx context.Context, src TransferSource, summary string) error {
	return s.writeTx(ctx, "save the compacted context", func(q *sqldb.Queries, now int64) error {
		saved, err := q.Checkpoints(ctx, src.ConversationID)
		if err != nil {
			return err
		}
		for _, c := range saved {
			if c.ThroughRunID == src.ThroughRunID {
				return refuse(ErrNothingToCompact)
			}
		}
		return q.InsertCheckpoint(ctx, sqldb.InsertCheckpointParams{
			ConversationID: src.ConversationID, ThroughRunID: src.ThroughRunID, Summary: summary, CreatedAt: now,
		})
	})
}

func (s *Store) ContextTurns(ctx context.Context, workspace, id string) ([]Turn, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	all, err := turns(ctx, s.q, id)
	if err != nil {
		return nil, err
	}
	out, err := compacted(ctx, s.q, id, all)
	if err != nil {
		return nil, storageError("read the compacted context", err)
	}
	return out, nil
}

func (s *Store) CompactedRuns(ctx context.Context, id string) (map[string]bool, error) {
	saved, err := s.q.Checkpoints(ctx, id)
	if err != nil {
		return nil, storageError("read the compacted context", err)
	}
	out := make(map[string]bool, len(saved))
	for _, c := range saved {
		out[c.ThroughRunID] = true
	}
	return out, nil
}

func CheckpointTurn(src TransferSource, summary string) Turn {
	return Turn{RunID: src.ThroughRunID, Outcome: OutcomeCompacted, Checkpoint: checkpointHeader + "\n\n" + summary}
}

func compacted(ctx context.Context, q *sqldb.Queries, id string, all []Turn) ([]Turn, error) {
	saved, err := q.Checkpoints(ctx, id)
	if err != nil || len(saved) == 0 {
		return all, err
	}
	last := saved[len(saved)-1]
	for i, t := range all {
		if t.RunID == last.ThroughRunID {
			head := CheckpointTurn(TransferSource{ThroughRunID: t.RunID}, last.Summary)
			return append([]Turn{head}, all[i+1:]...), nil
		}
	}
	return all, nil
}

func unknownCalls(all []Turn) string {
	var lines []string
	for _, t := range all {
		for _, r := range t.Replies {
			if r.Aborted {
				continue
			}
			for _, c := range r.Calls {
				if c.State == CallUnknown {
					lines = append(lines, handoffCall(c))
				}
			}
		}
	}
	return strings.Join(lines, "\n")
}

func settledDescendants(ctx context.Context, q *sqldb.Queries, all []Turn) error {
	for _, t := range all {
		unsettled, err := q.UnsettledDescendants(ctx, t.RunID)
		if err != nil {
			return err
		}
		if len(unsettled) > 0 {
			return refuse(fmt.Errorf("history: %w", ErrHandoffDelegating))
		}
	}
	return nil
}
