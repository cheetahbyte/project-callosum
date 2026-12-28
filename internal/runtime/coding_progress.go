package runtime

import (
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

const (
	codingActive       = "active"
	codingDisconnected = "disconnected"
	codingCancelled    = "cancelled"
)

type codingProgress struct {
	State          string     `json:"state,omitempty"`
	Operation      string     `json:"operation,omitempty"`
	OperationSince *time.Time `json:"operation_since,omitempty"`
	LastActivity   *time.Time `json:"last_activity,omitempty"`
	Failure        string     `json:"failure,omitempty"`
	Unconfirmed    int        `json:"unconfirmed_operations,omitempty"`
	Next           string     `json:"next,omitempty"`
}

func activeProgress(p history.Progress) codingProgress {
	out := codingProgress{State: codingActive, LastActivity: utcTime(p.LastActivity), OperationSince: utcTime(p.OperationSince)}
	switch {
	case p.Tool != "" && p.Action != "":
		out.Operation = p.Tool + " " + p.Action
	case p.Tool != "":
		out.Operation = p.Tool
	case p.Requesting:
		out.Operation = "waiting for the model"
	}
	return out
}

func endedProgress(t history.TranscriptTurn, p history.Progress) codingProgress {
	out := codingProgress{State: t.Outcome, LastActivity: utcTime(p.LastActivity), Failure: t.Failure}
	for _, a := range t.ActivitySummary {
		out.Unconfirmed += a.Unknown
	}
	switch t.Outcome {
	case "completed":
		return out
	case history.OutcomeUnfinished, "interrupted":
		out.State = codingDisconnected
		out.Failure = "the process running this turn ended before it finished"
	case "stopped":
		out.State = codingCancelled
	}
	out.Next = "Saved work is kept. Continue this coding chat when the user asks; it does not replay earlier operations."
	if out.Unconfirmed > 0 {
		out.Next += " Some operations may have taken effect: verify their state before repeating them."
	}
	return out
}

func utcTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}
