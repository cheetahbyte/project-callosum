package runtime

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

func TestChatWorkStartsLimitsProjectsPerTurn(t *testing.T) {
	s := &chatWorkStarts{}
	for i := range MaxChatWorkStarts + 1 {
		s.projects = append(s.projects, history.AssistantProject{ID: fmt.Sprintf("id%d", i), Name: fmt.Sprintf("p%d", i)})
	}
	for i := range MaxChatWorkStarts {
		if err := s.request(fmt.Sprintf("p%d", i), "task"); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if err := s.request(fmt.Sprintf("id%d", MaxChatWorkStarts), "task"); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("fifth start = %v", err)
	}
	if err := s.request("p0", "again"); err == nil || !strings.Contains(err.Error(), "already requested") {
		t.Fatalf("repeated project = %v", err)
	}
	if err := s.request("p0", "  "); err == nil {
		t.Fatal("blank instructions accepted")
	}
	if got := len(s.list()); got != MaxChatWorkStarts {
		t.Fatalf("starts = %d", got)
	}
}
