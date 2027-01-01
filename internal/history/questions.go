package history

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

var ErrQuestionUnavailable = errors.New("this question is no longer waiting for an answer")

type WaitingQuestion struct{ ID, Payload string }

func (s *Store) CreateUserQuestion(ctx context.Context, run, origin, payload string) (string, error) {
	id := s.newID()
	return id, s.writeTx(ctx, "save user question", func(q *sqldb.Queries, _ int64) error {
		return q.InsertUserQuestion(ctx, sqldb.InsertUserQuestionParams{ID: id, RunID: run, Origin: origin, Payload: payload})
	})
}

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

func (s *Store) UserQuestionAnswer(ctx context.Context, id string) (string, error) {
	a, err := s.q.UserQuestionAnswer(ctx, id)
	if err != nil {
		return "", storageError("read user answer", err)
	}
	return a.String, nil
}

func (s *Store) CloseUserQuestion(ctx context.Context, id string) error {
	return s.writeTx(ctx, "close user question", func(q *sqldb.Queries, _ int64) error { return q.CloseUserQuestion(ctx, id) })
}
