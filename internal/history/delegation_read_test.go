package history

import (
	"maps"
	"testing"
)

func TestConversationDelegationsDistinguishesDeadAndRecoveredChildren(t *testing.T) {
	s := open(t, t.TempDir())
	p := root(t, s, allowAll())
	dead := admit(t, p, 1, false)
	stopped := admit(t, p, 2, false)
	live := admit(t, p, 3, false)
	cancelled := admit(t, p, 4, false)
	must(t, stopped.Pending.Cancel(t.Context()))
	must(t, cancelled.Pending.Finish(t.Context(), "", "cancelled"))
	abandon(t, dead.Pending)
	abandon(t, stopped.Pending)

	check := func(want map[string]string) {
		t.Helper()
		rows, err := s.ConversationDelegations(t.Context(), p.ID)
		must(t, err)
		got := make(map[string]string, len(rows))
		for _, row := range rows {
			got[row.RunID] = row.Status
		}
		if !maps.Equal(got, want) {
			t.Fatalf("roster statuses = %v, want %v", got, want)
		}
	}
	check(map[string]string{dead.RunID: "unknown", stopped.RunID: "unknown", live.RunID: "running", cancelled.RunID: "cancelled"})
	recs, failed := recoverAll(t, s)
	if len(recs) != 2 || len(failed) != 0 {
		t.Fatalf("recovery = %+v, failures %+v, want two recovered children", recs, failed)
	}
	check(map[string]string{dead.RunID: "interrupted", stopped.RunID: "stopped", live.RunID: "running", cancelled.RunID: "cancelled"})
}
