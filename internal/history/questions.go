package history

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ErrQuestionUnavailable refuses answers to questions that are no longer waiting.
var ErrQuestionUnavailable = errors.New("this question is no longer waiting for an answer")

// WaitingQuestion is a saved question whose owner is still live.
type WaitingQuestion struct{ ID, Payload string }

// CreateUserQuestion records the question before another client can answer.
func (s *Store) CreateUserQuestion(ctx context.Context, run, origin, payload string) (string, error) {
	id := s.newID()
	return id, s.writeTx(ctx, "save user question", func(q *sqldb.Queries, _ int64) error {
		return q.InsertUserQuestion(ctx, sqldb.InsertUserQuestionParams{ID: id, RunID: run, Origin: origin, Payload: payload})
	})
}

// WaitingUserQuestions lists unanswered questions from live runs.
func (s *Store) WaitingUserQuestions(ctx context.Context) ([]WaitingQuestion, error) {
	rows, err := s.q.WaitingUserQuestions(ctx)
	if err != nil {
		return nil, storageError("read user questions", err)
	}
	var out []WaitingQuestion
	for _, r := range rows {
		live, err := s.live(r.Owner)
		if err != nil {
			return nil, err
		}
		if live {
			out = append(out, WaitingQuestion{r.ID, r.Payload})
		}
	}
	return out, nil
}

// AnswerUserQuestion accepts exactly one validated answer while its run is live.
func (s *Store) AnswerUserQuestion(ctx context.Context, id string, validate func(string) (string, error)) error {
	return s.writeTx(ctx, "answer user question", func(q *sqldb.Queries, _ int64) error {
		r, err := q.WaitingUserQuestion(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return refuse(ErrQuestionUnavailable)
		}
		if err != nil {
			return err
		}
		live, err := s.live(r.Owner)
		if err != nil {
			return refuse(err)
		}
		if !live {
			return refuse(ErrQuestionUnavailable)
		}
		answer, err := validate(r.Payload)
		if err != nil {
			return refuse(err)
		}
		n, err := q.AnswerUserQuestion(ctx, sqldb.AnswerUserQuestionParams{ID: id, Answer: nullString(answer)})
		if err == nil && n != 1 {
			return refuse(ErrQuestionUnavailable)
		}
		return err
	})
}

// UserQuestionAnswer reads the committed response, or empty while unanswered.
func (s *Store) UserQuestionAnswer(ctx context.Context, id string) (string, error) {
	a, err := s.q.UserQuestionAnswer(ctx, id)
	if err != nil {
		return "", storageError("read user answer", err)
	}
	return a.String, nil
}

// CloseUserQuestion makes an unanswered question unavailable.
func (s *Store) CloseUserQuestion(ctx context.Context, id string) error {
	return s.writeTx(ctx, "close user question", func(q *sqldb.Queries, _ int64) error { return q.CloseUserQuestion(ctx, id) })
}
