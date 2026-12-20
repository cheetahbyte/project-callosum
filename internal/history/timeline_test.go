package history

import (
	"context"
	"testing"
)

// The timeline is bounded, newest first, reports that older runs exist,
// and reads a run in a newer record format as unreadable without failing
// the others.
func TestTimelineIsBoundedAndIsolatesUnreadableRuns(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	var ids []string
	for _, prompt := range []string{"one", "two", "three"} {
		p := begin(t, s, "", prompt, agentRun)
		d := digest("1", 3)
		operation(t, p, request(t, p, 1, Usage{}), "write", "allowed", nil, edit("f.txt", nil, d))
		must(t, p.Finish(ctx, "done", "completed"))
		ids = append(ids, p.RunID)
	}
	closeStore(t, s)
	execAll(t, rawDB(t, dir), stmt{"UPDATE work_runs SET format = 2 WHERE run_id = ?", []any{ids[1]}})
	s = open(t, dir)
	defer closeStore(t, s)

	all, truncated, err := s.Timeline(ctx, "/ws", 10)
	if err != nil || truncated || len(all) != 3 {
		t.Fatalf("timeline = %+v, truncated %v, %v", all, truncated, err)
	}
	if all[0].RunID != ids[2] || all[1].RunID != ids[1] || all[2].RunID != ids[0] {
		t.Errorf("order = %s %s %s, want newest first %v", all[0].RunID, all[1].RunID, all[2].RunID, ids)
	}
	if all[1].Status != StatusUnreadable || all[1].Changes != 0 || all[1].ConversationID == "" {
		t.Errorf("newer-format run = %+v", all[1])
	}
	if all[0].Status != "completed" || all[0].Changes != 1 || len(all[0].Paths) != 1 || all[0].Paths[0] != "f.txt" {
		t.Errorf("readable run = %+v", all[0])
	}

	page, truncated, err := s.Timeline(ctx, "/ws", 2)
	if err != nil || !truncated || len(page) != 2 || page[1].RunID != ids[1] {
		t.Errorf("bounded timeline = %+v, truncated %v, %v", page, truncated, err)
	}
	if none, _, err := s.Timeline(ctx, "/elsewhere", 2); err != nil || len(none) != 0 {
		t.Errorf("other workspace = %+v, %v", none, err)
	}
	if _, _, err := s.Timeline(ctx, "/ws", 0); err == nil {
		t.Error("zero limit accepted")
	}
}
