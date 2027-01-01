package history

import (
	"context"
	"errors"
	"strings"
)

var ErrStaleRevision = errors.New("history: stale conversation revision")

func (s *Store) ConversationRevision(ctx context.Context, workspace, id string) (string, error) {
	if len(id) != idLen || strings.Trim(id, "0123456789abcdef") != "" {
		return "", ErrNotFound
	}
	exact, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return "", err
	}
	latest, err := s.q.LatestRun(ctx, exact)
	if err != nil {
		return "", storageError("read conversation revision", err)
	}
	if len(latest) != 1 {
		return "", ErrNotFound
	}
	return latest[0], nil
}
