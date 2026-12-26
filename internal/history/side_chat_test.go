package history

import (
	"errors"
	"testing"
)

func TestSideChatRefusesAnAgentTurn(t *testing.T) {
	s := open(t, t.TempDir())
	live := retain(t, s, "", "OBJECTIVE", agentRun)
	side, err := s.Begin(t.Context(), bind("/ws"), "", "side", Options{ClientRequest: "side", SideOf: live.RunID, SideKind: SideFollowUp})
	must(t, err)
	must(t, side.Finish(t.Context(), "fine", "completed"))
	closePending(t, side)

	if _, err = s.Begin(t.Context(), bind("/ws"), side.ID, "act", Options{ClientRequest: "act", Tools: true}); !errors.Is(err, ErrSideChatTools) {
		t.Fatalf("agent turn in a side chat = %v", err)
	}
	if turns := show(t, s, "/ws", side.ID); len(turns) != 1 {
		t.Fatalf("turns after refusal = %d", len(turns))
	}
	next, err := s.Begin(t.Context(), bind("/ws"), side.ID, "again", Options{ClientRequest: "again"})
	must(t, err)
	must(t, next.Finish(t.Context(), "ok", "completed"))
	closePending(t, next)
	closePending(t, live)
}
