package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/project-callosum/client"
)

func TestCallosumUsageFooter(t *testing.T) {
	a := attachUI{segments: []string{"cost", "cache"}}
	a.state.Usage = core.Usage{Input: 36, CacheWrite: 10, CacheRead: 54}
	if line := a.statusLine(120); !strings.Contains(line, "$0.000") || !strings.Contains(line, "cache 54%") {
		t.Fatalf("native footer %q", line)
	}
	a.target.callosum = true
	if line := a.statusLine(120); !strings.Contains(line, "cost n/a") || !strings.Contains(line, "session cache 54%") {
		t.Fatalf("Callosum footer %q", line)
	}
}

func TestCallosumReportedCost(t *testing.T) {
	a := attachUI{segments: []string{"cost"}, target: sessionTarget{callosum: true}}
	r := callosumRun{send: func(n terminalapi.Notification) { a.state.Usage.Add(*n.Event.Message.Usage) }}
	cost := 0.125
	if outcome, err := r.end(&client.RunState{Result: &client.Result{Outcome: "completed", Usage: &client.Usage{Cost: &cost}}}); err != nil || outcome != "completed" {
		t.Fatalf("outcome %s, error %v", outcome, err)
	}
	if line := a.statusLine(120); !strings.Contains(line, "est 0.125") {
		t.Fatal(line)
	}
}
