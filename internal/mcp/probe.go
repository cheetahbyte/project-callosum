package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type ProbeStatus string

const (
	ProbeOK             ProbeStatus = "ok"
	ProbeUnusable       ProbeStatus = "unusable"
	ProbeLoginRequired  ProbeStatus = "login_required"
	ProbeHeaderRejected ProbeStatus = "header_rejected"
	ProbeTimedOut       ProbeStatus = "timed_out"
	ProbeFailed         ProbeStatus = "failed"
)

type ProbeResult struct {
	Status     ProbeStatus
	Reason     string
	Tools      []string
	Incomplete bool
	CheckedAt  time.Time
}

func Probe(ctx context.Context, def Definition) (ProbeResult, error) {
	if def.Unavailable != "" {
		return ProbeResult{Status: ProbeUnusable, Reason: def.Unavailable, CheckedAt: time.Now().UTC()}, nil
	}
	client := New(def)
	defer client.Close()
	result := ProbeResult{Status: ProbeOK, Tools: []string{}}
	for offset := 0; ; {
		out, err := client.Handle(ctx, ToolList, fmt.Appendf(nil, `{"offset":%d}`, offset))
		if stopped := ctx.Err(); stopped != nil {
			return ProbeResult{}, stopped
		}
		var report Report
		if err != nil || json.Unmarshal([]byte(out), &report) != nil {
			return ProbeResult{}, errors.New("could not discover MCP tools")
		}
		if report.Status != StatusOK {
			status, reason := startFailure(client.startErr)
			return ProbeResult{Status: status, Reason: reason, CheckedAt: time.Now().UTC()}, nil
		}
		for _, tool := range report.Tools {
			result.Tools = append(result.Tools, tool.Name)
		}
		if offset = report.NextOffset; offset == 0 {
			result.Incomplete, result.Reason, result.CheckedAt = report.Incomplete, report.Message, time.Now().UTC()
			return result, nil
		}
	}
}

func startFailure(err error) (ProbeStatus, string) {
	if err == nil {
		return ProbeFailed, "it could not be checked"
	}
	var refused *notRunError
	switch {
	case errors.As(err, &refused) && refused.probe != "":
		return refused.probe, refused.reason
	case errors.Is(err, context.DeadlineExceeded):
		return ProbeTimedOut, "it did not answer in time"
	}
	return ProbeFailed, err.Error()
}
