package runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

func TestEndedCodingProgressDistinguishesHowWorkStopped(t *testing.T) {
	at := history.Progress{LastActivity: time.Unix(100, 0)}
	for outcome, want := range map[string]string{
		"completed": "completed", "failed": "failed", "cancelled": "cancelled", "stopped": "cancelled",
		"interrupted": "disconnected", history.OutcomeUnfinished: "disconnected",
	} {
		got := endedProgress(history.TranscriptTurn{Outcome: outcome}, at)
		if got.State != want || got.LastActivity == nil || !got.LastActivity.Equal(at.LastActivity) {
			t.Errorf("%s = %+v, want state %s", outcome, got, want)
		}
		if (got.Next == "") != (outcome == "completed") {
			t.Errorf("%s next = %q", outcome, got.Next)
		}
		if want == "disconnected" && got.Failure == "" {
			t.Errorf("%s has no reason", outcome)
		}
	}
}

func TestEndedCodingProgressWarnsAboutUnconfirmedOperations(t *testing.T) {
	turn := history.TranscriptTurn{Outcome: "interrupted"}
	turn.ActivitySummary = append(turn.ActivitySummary, history.ToolActivity{Tool: "computer_shell", Count: 2, Unknown: 1})
	got := endedProgress(turn, history.Progress{})
	if got.Unconfirmed != 1 || !strings.Contains(got.Next, "verify their state before repeating") {
		t.Fatalf("progress = %+v", got)
	}
}
