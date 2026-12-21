package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// projectChatStatus exposes only a bounded list of normalized outcomes. No
// stored prompt, answer, task, path or other payload is copied into model input.
func projectChatStatus(ctx context.Context, s *history.Store, workspace, conversation string) (string, error) {
	const maxSessions = 5
	sessions, err := s.ProjectChatSessions(ctx, workspace, conversation, maxSessions)
	if err != nil || len(sessions) == 0 {
		return "", err
	}
	var status strings.Builder
	status.WriteString("Recent separate work sessions from this chat (newest first):\n")
	for i, session := range sessions {
		fmt.Fprintf(&status, "%d. %s\n", i+1, session.Outcome)
	}
	status.WriteByte('\n')
	return status.String(), nil
}
