package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestGradeRequiresEveryPatternAndNoRejections(t *testing.T) {
	t.Parallel()
	c := task{Match: []string{"^fix:", "offline"}, Reject: []string{"AX-42"}}
	for answer, want := range map[string]int{"fix: offline": 0, "fix: login": 1, "offline AX-42": 2} {
		if got := c.failures(answer); len(got) != want {
			t.Errorf("%q: %v", answer, got)
		}
	}
}

func TestSuiteRejectsUngradableCases(t *testing.T) {
	t.Parallel()
	valid := `{"target":"test","cases":[{"id":"one","prompt":"hello","trigger":false,"match":["yes"]}]}`
	for _, bad := range []string{strings.Replace(valid, "trigger", "typo", 1), strings.Replace(valid, "false", "null", 1), strings.Replace(valid, "yes", "[", 1), valid + valid} {
		if _, err := parse([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestScoreSeparatesRoutingFromQualityAndExcludesIncompletePairs(t *testing.T) {
	t.Parallel()
	var v score
	v.add(result{Expected: true, Triggered: true}, result{Pass: true})
	v.add(result{Pass: true, Triggered: true}, result{})
	v.add(result{Pass: true, Expected: true}, result{Error: "timeout"})
	v.add(result{Error: "timeout"}, result{})
	want := score{done: 3, pass: 2, errors: 1, hits: 1, pos: 2, falseHits: 1, neg: 1, pairs: 2, wins: 1, losses: 1}
	if v != want {
		t.Errorf("got %+v want %+v", v, want)
	}
}

// Ask for the same file even when its name isn't advertised.
type reader struct{}

func (reader) Stream(_ context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	last := req.Messages[len(req.Messages)-1]
	b := core.Block{Type: core.BlockToolCall, CallID: "1", Name: "read", Args: json.RawMessage(`{"path":"/skills/release-note/SKILL.md"}`)}
	if last.Role == core.RoleTool {
		b = core.Block{Type: core.BlockText, Text: last.Text()}
	}
	return core.Message{Role: core.RoleAssistant, Blocks: []core.Block{b}}, nil
}

func TestBaselineCannotReadTargetEvenByGuessingPath(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	data, err := os.ReadFile("testdata/suite.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	arms, _, err := prepare(data, "testdata/skills", s)
	if err != nil {
		t.Fatal(err)
	}
	if len(arms) != 3 {
		t.Fatal(len(arms))
	}
	for _, a := range arms {
		var r result
		if err := trial(t.Context(), reader{}, "m", "test", a, &r); err != nil {
			t.Fatal(err)
		}
		visible := a.name != "without"
		if strings.Contains(a.system, s.Target) != visible || r.Triggered != visible || strings.Contains(r.Answer, "Customer impact:") != visible || !strings.Contains(a.system, "commit-title") {
			t.Errorf("%s: unexpected visibility %+v", a.name, r)
		}
		if strings.Contains(a.system, s.Candidate) != (a.name == "candidate") {
			t.Errorf("%s: wrong description", a.name)
		}
	}
}
