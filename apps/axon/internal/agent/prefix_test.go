package agent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

// describedTool is a funcTool whose description can change between requests.
type describedTool struct {
	funcTool
	desc string
}

func (t describedTool) Spec() core.ToolSpec {
	s := t.funcTool.Spec()
	s.Description = t.desc
	return s
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// prefixRequests runs two turns and returns the requests sent to the provider.
func prefixRequests(t *testing.T, o Options, between func()) []core.Request {
	t.Helper()
	var reqs []core.Request
	o.Log, o.Provider = asideLog(t), recordProvider{&reqs}
	o.System = func() string { return "stable system" }
	a := New(o)
	for i, p := range []string{"first", "second"} {
		if i == 1 && between != nil {
			between()
		}
		if err := a.Run(context.Background(), userMessage(p)); err != nil {
			t.Fatal(err)
		}
	}
	if len(reqs) != 2 {
		t.Fatalf("requests: %d", len(reqs))
	}
	if reqs[0].System != "stable system" || reqs[1].System != reqs[0].System {
		t.Error("system missing or changed between turns")
	}
	prev, cur := reqs[0].Messages, reqs[1].Messages
	if len(prev) == 0 || len(cur) <= len(prev) || asJSON(t, cur[:len(prev)]) != asJSON(t, prev) {
		t.Errorf("prior messages not repeated unchanged:\n%s\n%s", asJSON(t, prev), asJSON(t, cur))
	}
	return reqs
}

func TestConsecutiveTurnsKeepTheRequestPrefix(t *testing.T) {
	var ts Toolset
	ts.Build([]core.Tool{funcTool{name: "zeta"}, funcTool{name: "look"}, funcTool{name: "alpha"}}, nil, nil)
	reqs := prefixRequests(t, Options{Tools: ts.Tools()}, nil)
	var names []string
	for _, s := range reqs[0].Tools {
		names = append(names, s.Name)
	}
	if want := []string{"alpha", "look", "zeta"}; !slices.Equal(names, want) {
		t.Errorf("tool order %v, want %v", names, want)
	}
	if asJSON(t, reqs[1].Tools) != asJSON(t, reqs[0].Tools) {
		t.Error("tools changed between turns")
	}
}

func TestHostedToolEditChangesOnlyThatTool(t *testing.T) {
	tools := []core.Tool{describedTool{funcTool{name: "alpha"}, "a"}, describedTool{funcTool{name: "zeta"}, "z"}}
	snapshot := func() []core.Tool { return slices.Clone(tools) }
	reqs := prefixRequests(t, Options{Snapshot: snapshot}, func() { tools[1] = describedTool{funcTool{name: "zeta"}, "edited"} })
	before, after := reqs[0].Tools, reqs[1].Tools
	if len(before) != 2 || len(after) != 2 || asJSON(t, after[0]) != asJSON(t, before[0]) ||
		before[1].Description != "z" || after[1].Description != "edited" {
		t.Errorf("want only zeta changed:\n%s\n%s", asJSON(t, before), asJSON(t, after))
	}
}
