package main

import (
	"cmp"
	"context"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const feedbackName = "Feedback"

func feedbackPage(b *backend) *recordPage {
	roadblocks := newRecordSection("Roadblocks", "No reported roadblocks")
	roadblocks.folds = true
	p := newRecordPage(feedbackName, func(ctx context.Context) (recordView, error) {
		view, err := b.runtime(b.home).ReadFeedback(ctx, "")
		out := feedbackRecords(view)
		if err == nil {
			b.nameSources(ctx, out.rows[0])
		}
		return out, err
	}, roadblocks)
	p.filter = ui.NewSignal("")
	return p
}

func feedbackRecords(view runtime.FeedbackView) recordView {
	now := time.Now()
	rows := make([]recordRow, len(view.Entries))
	for i, f := range view.Entries {
		note, look := "Agent blocked", lookAgent
		if f.Kind == "user" {
			note, look = "User blocked", lookUser
		}
		row := recordRow{
			key: f.ID, title: f.Problem, workaround: f.Workaround, suggestion: f.Suggestion, note: note, look: look,
			detail: joinDetail(note, f.Assistant), when: overviewTime(f.RecordedAt, now), session: "Open session",
			recordTarget: recordTarget{conversation: f.ConversationID, run: f.RunID, workspace: f.Workspace},
		}
		if !f.SessionAvailable {
			row.note, row.status, row.session, row.blocked = "Session unavailable", "Session unavailable", "", true
		}
		rows[i] = row
	}
	return recordView{readAt: now, rows: [][]recordRow{rows}, problems: []string{""}}
}

// nameSources gives each report the names its session and workspace have in
// the overview of their project. A folder made by the runtime has only a
// random name, which is never shown.
func (b *backend) nameSources(ctx context.Context, rows []recordRow) {
	places, sessions := map[string]string{"": ""}, map[string]string{}
	home, managed := resolved(b.home), resolved(filepath.Join(b.dataDir, "workspaces"))
	for i := range rows {
		row := &rows[i]
		if _, known := places[row.workspace]; !known {
			places[row.workspace] = filepath.Base(row.workspace)
			switch {
			case row.workspace == home:
				places[row.workspace] = "Assistant chat"
			case row.workspace == b.looseDir():
				places[row.workspace] = "No project"
			case filepath.Dir(row.workspace) == managed:
				places[row.workspace] = "Removed workspace"
			}
			if row.workspace != home {
				b.nameProject(ctx, row.workspace, places, sessions)
			}
		}
		row.place = places[row.workspace]
		if !row.blocked {
			row.session = cmp.Or(sessions[row.conversation], row.session)
		}
	}
}

func (b *backend) nameProject(ctx context.Context, workspace string, places, sessions map[string]string) {
	view, err := b.runtime(workspace).ReadProjectOverview(ctx, runtime.OverviewOptions{})
	if err != nil {
		return
	}
	for _, x := range view.Sessions {
		sessions[x.ID] = x.Title
	}
	for _, at := range view.Workspaces {
		if branch := revision(at); branch != "" {
			places[at.Path] = joinDetail(view.Name, branch)
		}
	}
}

func resolved(dir string) string {
	if path, err := filepath.EvalSymlinks(dir); err == nil {
		return path
	}
	return dir
}
