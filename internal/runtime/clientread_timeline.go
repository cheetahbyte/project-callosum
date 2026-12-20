package runtime

import (
	"context"
	"time"
)

// TimelineLimit is the number of runs a TimelineView holds at most.
const TimelineLimit = 200

type (
	// TimelineView lists the saved runs of the workspace across all its
	// conversations, most recently started first, at most TimelineLimit.
	// Truncated reports that older runs exist. It reads the stored runs,
	// not what a client has seen.
	TimelineView struct {
		Version   int            `json:"version"`
		Runs      []TimelineItem `json:"runs"`
		Truncated bool           `json:"truncated"`
	}
	// TimelineItem is one run. Status is a run outcome, a recovery
	// disposition, "unfinished" (Live tells whether it still runs) or
	// "unreadable" for a run in a newer record format, whose other counts
	// are then zero. Unknown counts operations whose effect is unknown or
	// never settled, which are neither failures nor successes. Changes
	// counts confirmed file changes and Paths names up to five of them.
	TimelineItem struct {
		RunID          string     `json:"run_id"`
		ConversationID string     `json:"conversation_id"`
		StartedAt      time.Time  `json:"started_at"`
		FinishedAt     *time.Time `json:"finished_at"`
		Status         string     `json:"status"`
		Live           bool       `json:"live"`
		Tools          bool       `json:"tools"`
		SideKind       string     `json:"side_kind"`
		DelegatedBy    string     `json:"delegated_by"`
		Changes        int        `json:"changes"`
		Unknown        int        `json:"unknown"`
		Paths          []string   `json:"paths"`
	}
)

// ReadTimeline lists the saved runs of the workspace across its
// conversations as a client read view. It reads the store only and
// contacts no model.
func (rt *Runtime) ReadTimeline(ctx context.Context) (TimelineView, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return TimelineView{}, err
	}
	defer func() { _ = store.Close() }()
	runs, truncated, err := store.Timeline(ctx, workspace, TimelineLimit)
	if err != nil {
		return TimelineView{}, err
	}
	view := TimelineView{Version: ReadVersion, Runs: make([]TimelineItem, len(runs)), Truncated: truncated}
	for i, r := range runs {
		item := TimelineItem{
			RunID: r.RunID, ConversationID: r.ConversationID, StartedAt: r.StartedAt.UTC(), Status: r.Status, Live: r.Live,
			Tools: r.Tools, SideKind: r.SideKind, DelegatedBy: r.DelegatedBy, Changes: r.Changes, Unknown: r.Unknown,
			Paths: append([]string{}, r.Paths...),
		}
		if !r.FinishedAt.IsZero() {
			at := r.FinishedAt.UTC()
			item.FinishedAt = &at
		}
		view.Runs[i] = item
	}
	return view, nil
}
