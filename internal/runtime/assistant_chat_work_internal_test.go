package runtime

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

func TestChatWorkStartsLimitsProjectsPerTurn(t *testing.T) {
	s := &chatWorkStarts{}
	for i := range MaxChatWorkStarts + 1 {
		s.projects = append(s.projects, history.AssistantProject{ID: fmt.Sprintf("id%d", i), Name: fmt.Sprintf("p%d", i)})
	}
	for i := range MaxChatWorkStarts {
		if err := s.request(inference.SessionStart{Project: fmt.Sprintf("p%d", i), Instructions: "task"}); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if err := s.request(inference.SessionStart{Project: fmt.Sprintf("id%d", MaxChatWorkStarts), Instructions: "task"}); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("fifth start = %v", err)
	}
	if err := s.request(inference.SessionStart{Project: "p0", Instructions: "again"}); err == nil || !strings.Contains(err.Error(), "already requested") {
		t.Fatalf("repeated project = %v", err)
	}
	if err := s.request(inference.SessionStart{Project: "p0", Instructions: "  "}); err == nil {
		t.Fatal("blank instructions accepted")
	}
	if got := len(s.list()); got != MaxChatWorkStarts {
		t.Fatalf("starts = %d", got)
	}
}

func TestChatWorkStartsAllowsTwoWorktreesInTheSameProject(t *testing.T) {
	s := &chatWorkStarts{projects: []history.AssistantProject{{ID: "p", Name: "project"}}}
	for _, branch := range []string{"first", "second"} {
		if err := s.request(inference.SessionStart{Project: "project", Instructions: "task", Worktree: true, Branch: branch}); err != nil {
			t.Fatalf("worktree %s: %v", branch, err)
		}
	}
	if err := s.request(inference.SessionStart{Project: "p", Instructions: "task"}); err == nil {
		t.Fatal("parallel start accepted without isolation")
	}
}
