package runtime

import (
	"errors"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

func validateSessionStart(s *inference.SessionStart) error {
	s.Instructions = strings.TrimSpace(s.Instructions)
	if !validText(s.Instructions, MaxInstruction) {
		return errors.New("provide non-empty task instructions within the length limit")
	}
	if s.Name != "" && !validName(s.Name) {
		return errors.New("provide a printable session name without surrounding space")
	}
	if !s.Worktree && (s.Revision != "" || s.Branch != "") {
		return errors.New("branch and revision require a new worktree")
	}
	return nil
}

func sessionRunOptions(s inference.SessionStart, model inference.Config) AgentRunOptions {
	if s.Upstream != "" {
		model.Upstream = s.Upstream
	}
	if s.Model != "" {
		model.Model = s.Model
	}
	if s.Effort != "" {
		model.Effort = s.Effort
	}
	return AgentRunOptions{codingConversation: true, Model: model, Name: s.Name, Machine: s.Machine, Placement: SessionPlacement{Worktree: s.Worktree, Revision: s.Revision, Branch: s.Branch}}
}
