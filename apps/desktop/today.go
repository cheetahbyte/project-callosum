package main

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	todayName    = "Today"
	untitledChat = "Untitled conversation" // as the runtime names one without a title
	// quietAfter is when silence is worth a look. It is never a failure.
	quietAfter = 10 * time.Minute
)

func todayPage(b *backend) *recordPage {
	outcomes := newRecordSection("Recent outcomes", "No outcomes in the last seven days")
	outcomes.folds = true
	return newRecordPage(todayName, func(ctx context.Context) (recordView, error) {
		view, err := b.runtime(b.home).ReadToday(ctx)
		b.nameInvestigations(ctx, &view)
		return todayRecords(view), err
	},
		newRecordSection("Decisions", "No decisions waiting"),
		newRecordSection("Active", "Nothing is running"),
		outcomes)
}

func todayRecords(view runtime.TodayView) recordView {
	out := recordView{readAt: view.ReadAt, rows: make([][]recordRow, 3), problems: make([]string, 3)}
	for _, d := range view.Decisions {
		row := todayRow(d.ID, d.TodayItem)
		row.title, row.detail = d.Question, joinDetail(row.title, row.detail)
		row.note, row.question, row.look = waitingStatus, d.ID, lookDecision
		if !d.WaitingSince.IsZero() {
			row.when = overviewTime(d.WaitingSince, view.ReadAt)
		}
		if !d.Answerable {
			row.note, row.question, row.look = "Can't be answered: its work ended", "", lookDead
			row.status = row.note
		}
		out.rows[0] = append(out.rows[0], row)
	}
	for _, x := range view.Active {
		row := todayRow(x.RunID, x.TodayItem)
		row.note, row.status, row.look = activeNote(x, view.ReadAt), activity(x), lookRunning
		row.when = elapsed(view.ReadAt.Sub(x.StartedAt))
		if quiet := view.ReadAt.Sub(x.LastActivityAt); quiet >= quietAfter {
			row.status, row.look = "May be stalled, quiet for "+elapsed(quiet), lookQuiet
		}
		out.rows[1] = append(out.rows[1], row)
	}
	for _, x := range view.Outcomes {
		row := todayRow(x.RunID, x.TodayItem)
		row.note, row.look = outcomeNote(x.Outcome), outcomeLook(x.Outcome)
		row.status, row.when = row.note, overviewTime(x.FinishedAt, view.ReadAt)
		out.rows[2] = append(out.rows[2], row)
	}
	for _, e := range view.Errors {
		at := map[string]int{"decisions": 0, "active": 1, "outcomes": 2}[e.Source]
		out.problems[at] = joinDetail(out.problems[at], "Could not read all "+e.Source+": "+e.Message)
	}
	return out
}

func (b *backend) nameInvestigations(ctx context.Context, view *runtime.TodayView) {
	titles := map[string]map[string]string{}
	name := func(item *runtime.TodayItem) {
		if item.Title != untitledChat || item.Workspace == "" {
			return
		}
		if _, known := titles[item.Workspace]; !known {
			titles[item.Workspace] = b.eventTitles(ctx, item.Workspace)
		}
		item.Title = cmp.Or(titles[item.Workspace][item.ConversationID], item.Title)
	}
	for i := range view.Decisions {
		name(&view.Decisions[i].TodayItem)
	}
	for i := range view.Active {
		name(&view.Active[i].TodayItem)
	}
	for i := range view.Outcomes {
		name(&view.Outcomes[i].TodayItem)
	}
}

func todayRow(key string, item runtime.TodayItem) recordRow {
	row := recordRow{
		key: key, title: item.Title, detail: joinDetail(item.Assistant, item.Project),
		recordTarget: recordTarget{conversation: item.ConversationID, run: item.RunID, workspace: item.Workspace, chatTitle: item.Title},
	}
	if item.Title == untitledChat && item.Assistant != "" && item.Project == "" {
		row.title, row.detail = "Chat with "+item.Assistant, ""
	}
	return row
}

func activity(x runtime.TodayActive) string {
	if x.Tool == "" {
		return "Working"
	}
	return step{tool: x.Tool, label: toolLabel(x.Tool), state: "running"}.title()
}

func elapsed(d time.Duration) string {
	minutes := int(d / time.Minute)
	switch {
	case minutes < 1:
		return "Under 1 min"
	case minutes < 60:
		return fmt.Sprintf("%d min", minutes)
	default:
		return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
	}
}

func outcomeLook(outcome string) recordLook {
	switch outcome {
	case outcomeCompleted:
		return lookDone
	case "failed":
		return lookFailed
	default:
		return lookStopped
	}
}

func activeNote(x runtime.TodayActive, now time.Time) string {
	note := joinDetail(activity(x), duration(now.Sub(x.StartedAt)))
	if quiet := now.Sub(x.LastActivityAt); quiet >= quietAfter {
		note = joinDetail(note, "may be stalled, quiet for "+duration(quiet))
	}
	return note
}

func outcomeNote(outcome string) string {
	switch outcome {
	case outcomeCompleted:
		return "Done"
	case "cancelled", "stopped":
		return "Stopped"
	case outcomeUnfinished:
		return "No recorded outcome"
	default:
		return strings.ToUpper(outcome[:min(1, len(outcome))]) + outcome[min(1, len(outcome)):]
	}
}

func joinDetail(parts ...string) string {
	var shown []string
	for _, part := range parts {
		if part != "" {
			shown = append(shown, part)
		}
	}
	return strings.Join(shown, " · ")
}
