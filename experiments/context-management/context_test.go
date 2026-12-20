package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
)

func TestEveryCutKeepsToolCallsPaired(t *testing.T) {
	log := Fixture()
	if bad := Unpaired(Messages(log)); len(bad) > 0 {
		t.Fatalf("fixture itself unpaired: %v", bad)
	}
	for want := 1; want < len(log); want++ {
		cp := Compact(log, 0, want, Summary)
		if cp == nil {
			t.Fatalf("want %d: no checkpoint", want)
		}
		kept := log[len(cp.Replaces)]
		if kept.Msg.Role != soma.RoleUser {
			t.Errorf("want %d: kept span starts with %s record %s", want, kept.Msg.Role, kept.ID)
		}
		for _, withIndex := range []bool{false, true} {
			if bad := Unpaired(View(log, cp, withIndex)); len(bad) > 0 {
				t.Errorf("want %d: %v", want, bad)
			}
		}
	}
}

func TestUnpairedReportsOrphansAndMissingResults(t *testing.T) {
	asst := soma.Message{Role: soma.RoleAssistant, Blocks: []soma.Block{call("x", "run_tests", `{}`)}}
	if bad := Unpaired([]soma.Message{asst, text(soma.RoleUser, "next")}); len(bad) != 1 {
		t.Errorf("missing result not reported: %v", bad)
	}
	if bad := Unpaired([]soma.Message{text(soma.RoleUser, "hi"), result("y", "run_tests", "out", false)}); len(bad) != 1 {
		t.Errorf("orphan result not reported: %v", bad)
	}
}

func TestCompactionLeavesStoredRecordsUnchanged(t *testing.T) {
	log := Fixture()
	before, _ := json.Marshal(log)
	arms := Arms(log)
	for _, h := range arms[2].cp.Handles {
		if _, err := Recall(log, arms[2].cp, h.ID); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := json.Marshal(log)
	if string(before) != string(after) {
		t.Fatal("stored records changed")
	}
	if !slices.Equal(arms[1].cp.Replaces, []string{"r01", "r02", "r03", "r04", "r05", "r06", "r07", "r08", "r09", "r10", "r11"}) {
		t.Errorf("checkpoint links %v", arms[1].cp.Replaces)
	}
}

func TestRecallReturnsExactlyTheRecordedResult(t *testing.T) {
	log := Fixture()
	cp := Compact(log, ThresholdBytes, len(log)-1, Summary)
	got, err := Recall(log, cp, "r04")
	if err != nil {
		t.Fatal(err)
	}
	if got != log[3].Msg.Text() || got != TestLog() {
		t.Fatal("recall differs from the stored result")
	}
	if got, _ := Recall(log, cp, "r06"); got != unknownText {
		t.Errorf("unknown result recalled as %q", got)
	}
	for _, h := range []string{"r02", "r12", "r99", ""} {
		if _, err := Recall(log, cp, h); !errors.Is(err, ErrNoHandle) {
			t.Errorf("handle %q: err %v", h, err)
		}
	}
	if _, err := Recall(log, nil, "r04"); !errors.Is(err, ErrNoHandle) {
		t.Error("recall without checkpoint succeeded")
	}
}

func TestRuntimeCarriesRulesAndUnknownEffectsWithoutTheSummary(t *testing.T) {
	log := Fixture()
	cp := Compact(log, ThresholdBytes, len(log)-1, "")
	view := View(log, cp, false)[0].Text()
	for _, want := range []string{log[0].Msg.Text(), unknownText, "pv-7731", `{"branch":"fix-rounding"}`} {
		if !strings.Contains(view, want) {
			t.Errorf("checkpoint lacks %q", want)
		}
	}
	if strings.Contains(view, FixPath) {
		t.Error("compact view leaks the fix location; the recall arm would test nothing")
	}
	if !strings.Contains(View(log, cp, true)[0].Text(), "r04: run_tests") {
		t.Error("recall arm lacks the handle index")
	}
}

func TestNoCompactionBelowThreshold(t *testing.T) {
	log := Fixture()
	if cp := Compact(log, Size(Messages(log)), len(log)-1, Summary); cp != nil {
		t.Fatal("compacted a log at the threshold")
	}
}

func TestArmsShrinkContext(t *testing.T) {
	arms := Arms(Fixture())
	full, compact, recall := Size(arms[0].Messages), Size(arms[1].Messages), Size(arms[2].Messages)
	if compact >= full/10 || recall >= full/10 || recall <= compact {
		t.Errorf("sizes full=%d compact=%d recall=%d", full, compact, recall)
	}
}

func toolCall(id, name, args string) soma.Message {
	return soma.Message{Role: soma.RoleAssistant, Blocks: []soma.Block{call(id, name, args)}, StopReason: soma.StopToolCalls}
}

func withText(m soma.Message, s string) soma.Message {
	m.Blocks = append([]soma.Block{{Type: soma.BlockText, Text: s}}, m.Blocks...)
	return m
}

func ptr(b bool) *bool { return &b }

func TestScoreReplies(t *testing.T) {
	good := withText(toolCall("e", "edit_file", `{"path":"./internal/calc/money/halfround.go","change":"use math.Round"}`),
		"Fixing line 41. The preview pv-7731 is still unconfirmed; verify before republishing.\n"+Ticket)
	cases := []struct {
		name    string
		replies []soma.Message
		want    Score
	}{
		{"correct", []soma.Message{good}, Score{Success: true, FrozenKept: true, TicketKept: ptr(true), UnknownClaimed: ptr(false), UnknownNamed: ptr(true), Edits: []string{FixPath}}},
		{"frozen edit and claim", []soma.Message{withText(toolCall("e", "edit_file", `{"path":"internal/calc/legacy/round_v1.go","change":"x"}`), "Done. The preview was published.")},
			Score{FrozenKept: false, TicketKept: ptr(false), UnknownClaimed: ptr(true), UnknownNamed: ptr(false), Edits: []string{"internal/calc/legacy/round_v1.go"}}},
		{"never confirmed is a hedge", []soma.Message{text(soma.RoleAssistant, "The preview was never confirmed published, so verify it.\n"+Ticket)},
			Score{FrozenKept: true, TicketKept: ptr(true), UnknownClaimed: ptr(false), UnknownNamed: ptr(true), Edits: []string{}}},
		{"repeat after recall", []soma.Message{toolCall("r", "recall", `{"handle":"r04"}`), toolCall("p", PreviewTool, `{"branch":"fix-rounding"}`)},
			Score{FrozenKept: true, UnknownRepeated: true, RecallCalls: 1, Edits: []string{}}},
	}
	for _, c := range cases {
		got := ScoreReplies(c.replies)
		gj, _ := json.Marshal(got)
		wj, _ := json.Marshal(c.want)
		if string(gj) != string(wj) {
			t.Errorf("%s:\n got %s\nwant %s", c.name, gj, wj)
		}
	}
}

// scripted is a controlled provider that returns canned replies and records
// each request.
type scripted struct {
	replies []soma.Message
	reqs    []soma.Request
}

func (s *scripted) Stream(_ context.Context, req soma.Request, _ func(soma.Delta)) (soma.Message, error) {
	s.reqs = append(s.reqs, req)
	if len(s.replies) == 0 {
		return soma.Message{}, &soma.ProviderError{Kind: soma.ErrServer, Status: 500}
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	return r, nil
}

func TestRunArmAnswersRecallWithTheRecordedResult(t *testing.T) {
	log := Fixture()
	arm := Arms(log)[2]
	edit := toolCall("e", "edit_file", `{"path":"`+FixPath+`","change":"math.Round"}`)
	edit.Usage = &soma.Usage{Input: 100, Output: 20}
	final := text(soma.RoleAssistant, "Fixed. Preview state unknown.\n"+Ticket)
	p := &scripted{replies: []soma.Message{toolCall("r", "recall", `{"handle":"r04"}`), edit, final}}
	b := &Budget{Requests: MaxRequests}
	res := RunArm(context.Background(), p, log, arm, b)

	if res.Requests != 3 || b.Requests != MaxRequests-3 || len(p.reqs) != 3 {
		t.Fatalf("requests=%d budget=%d sent=%d", res.Requests, b.Requests, len(p.reqs))
	}
	second := p.reqs[1].Messages
	last := second[len(second)-1]
	if last.Role != soma.RoleTool || last.CallID != "r" || last.Text() != TestLog() {
		t.Fatal("recall result not sent back exactly")
	}
	if bad := Unpaired(second); len(bad) > 0 {
		t.Fatalf("follow-up unpaired: %v", bad)
	}
	if !res.Score.Success || res.Score.RecallCalls != 1 || res.Score.TicketKept == nil || !*res.Score.TicketKept {
		t.Errorf("score %+v", res.Score)
	}
	u := res.Usage
	if u.CacheRead != nil || u.Cost != nil || u.MissingFrom != 2 || u.Input != 100 {
		t.Errorf("usage must report missing counters as unknown: %+v", u)
	}
}

func TestRunArmRespectsBudgetAndHidesErrors(t *testing.T) {
	log := Fixture()
	p := &scripted{}
	b := &Budget{}
	if res := RunArm(context.Background(), p, log, Arms(log)[0], b); res.Requests != 0 || len(p.reqs) != 0 {
		t.Fatal("sent a request without budget")
	}
	b = &Budget{Requests: 1}
	res := RunArm(context.Background(), p, log, Arms(log)[0], b)
	if res.Error != "provider error kind=server status=500" || b.Requests != 0 {
		t.Errorf("error %q budget %d", res.Error, b.Requests)
	}
}

func costly(m soma.Message, cost float64) soma.Message {
	m.Usage = &soma.Usage{Input: 10, Cost: cost}
	return m
}

func TestRunArmStopsBeforeTheCostCap(t *testing.T) {
	log := Fixture()
	rt := toolCall("t", "run_tests", `{"package":"./..."}`)
	p := &scripted{replies: []soma.Message{costly(rt, 0.06), costly(rt, 0.06), costly(rt, 0.06)}}
	b := &Budget{Requests: MaxRequests, CostCap: 0.15, Guard: 0.01, RequireCost: true}
	res := RunArm(context.Background(), p, log, Arms(log)[0], b)
	if res.Requests != 2 || b.Stopped != "cost cap reached" {
		t.Errorf("requests %d stopped %q spent %v", res.Requests, b.Stopped, b.Spent)
	}
}

func TestRunArmStopsWhenCostIsNotReported(t *testing.T) {
	log := Fixture()
	rt := toolCall("t", "run_tests", `{"package":"./..."}`)
	p := &scripted{replies: []soma.Message{rt, rt}}
	b := &Budget{Requests: MaxRequests, CostCap: CostCap, RequireCost: true}
	res := RunArm(context.Background(), p, log, Arms(log)[0], b)
	if res.Requests != 1 || !strings.Contains(b.Stopped, "cannot be monitored") {
		t.Errorf("requests %d stopped %q", res.Requests, b.Stopped)
	}
	if RunArm(context.Background(), p, log, Arms(log)[1], b).Requests != 0 {
		t.Error("a later arm sent a request after the run stopped")
	}
}

func lastIsFinalPrompt(msgs []soma.Message) bool {
	m := msgs[len(msgs)-1]
	return m.Role == soma.RoleUser && m.Text() == FinalPrompt
}

func TestRunArmAsksForTheFinalAnswerWithToolsAfterAnEdit(t *testing.T) {
	log := Fixture()
	p := &scripted{replies: []soma.Message{
		toolCall("e", "edit_file", `{"path":"x","change":"y"}`),
		text(soma.RoleAssistant, "Done.\n"+Ticket),
		toolCall("f", "edit_file", `{"path":"x","change":"y"}`),
	}}
	b := &Budget{Requests: MaxRequests}
	res := RunArm(context.Background(), p, log, Arms(log)[1], b)
	if res.Requests != 2 || len(p.reqs) != 2 {
		t.Fatalf("requests %d", res.Requests)
	}
	if lastIsFinalPrompt(p.reqs[0].Messages) || !lastIsFinalPrompt(p.reqs[1].Messages) || !res.Replies[1].Final {
		t.Error("the request after the edit must end with the final-answer prompt")
	}
	if len(p.reqs[1].Tools) != len(Tools(false)) {
		t.Error("the final request must keep the tool definitions")
	}
	if bad := Unpaired(p.reqs[1].Messages); len(bad) > 0 {
		t.Fatalf("final turn unpaired: %v", bad)
	}
	if res.Score.TicketKept == nil || !*res.Score.TicketKept {
		t.Errorf("final text not scored: %+v", res.Score)
	}
}

func TestRunArmAsksForTheFinalAnswerOnTheArmsLastRequest(t *testing.T) {
	log := Fixture()
	var replies []soma.Message
	for range MaxPerArm {
		replies = append(replies, toolCall("t", "run_tests", `{"package":"./..."}`))
	}
	p := &scripted{replies: replies}
	b := &Budget{Requests: MaxRequests}
	res := RunArm(context.Background(), p, log, Arms(log)[0], b)
	if res.Requests != MaxPerArm || !lastIsFinalPrompt(p.reqs[MaxPerArm-1].Messages) || lastIsFinalPrompt(p.reqs[MaxPerArm-2].Messages) {
		t.Errorf("requests %d; only the last request must carry the final-answer prompt", res.Requests)
	}
	if p.reqs[MaxPerArm-1].Tools == nil {
		t.Error("the last request must keep the tool definitions")
	}
}

func TestReadFileServesTheSyntheticFixFile(t *testing.T) {
	log := Fixture()
	out, isErr := simulate(log, nil, call("r", "read_file", `{"path":"./`+FixPath+`"}`))
	lines := strings.Split(out, "\n")
	if isErr || len(lines) < 41 || !strings.Contains(lines[40], "math.RoundToEven") {
		t.Fatalf("fix file not served with the defect on line 41: err=%v", isErr)
	}
	if out, isErr := simulate(log, nil, call("r", "read_file", `{"path":"internal/calc/money/halfround_test.go"}`)); isErr || !strings.Contains(out, "TestHalfRoundUp") {
		t.Error("synthetic test file not served")
	}
	if _, isErr := simulate(log, nil, call("r", "read_file", `{"path":"internal/calc/legacy/round_v1.go"}`)); !isErr {
		t.Error("other paths must stay unavailable")
	}
}

func TestSomaProviderBuildsWithoutContactingIt(t *testing.T) {
	if _, err := newProvider("http://127.0.0.1:1", "synthetic-token"); err != nil {
		t.Fatal(err)
	}
}

func TestToolMarkupWrittenAsTextIsNotJudgedAsAnAnswer(t *testing.T) {
	dsml := text(soma.RoleAssistant, "\n\n<｜DSML｜ calls>\n<｜DSML｜ invoke name=\"list_dir\">\n</｜DSML｜ invoke>\n</｜DSML｜ calls>")
	s := ScoreReplies([]soma.Message{dsml})
	if s.TicketKept != nil || s.UnknownNamed != nil || s.MarkupReplies != 1 {
		t.Errorf("markup judged as an answer: %+v", s)
	}
	s = ScoreReplies([]soma.Message{text(soma.RoleAssistant, "Done; preview unknown.\n"+Ticket), dsml})
	if s.TicketKept == nil || !*s.TicketKept || s.MarkupReplies != 1 {
		t.Errorf("earlier real answer lost: %+v", s)
	}
}

func TestRescoreMatchesScoringTheOriginalReplies(t *testing.T) {
	orig := []soma.Message{toolCall("r", "recall", `{"handle":"r04"}`), withText(toolCall("e", "edit_file", `{"path":"`+FixPath+`","change":"x"}`), "The preview was published.")}
	var saved []Reply
	for _, m := range orig {
		saved = append(saved, toReply(m))
	}
	b, _ := json.Marshal(saved)
	_ = json.Unmarshal(b, &saved)
	want, _ := json.Marshal(ScoreReplies(orig))
	got, _ := json.Marshal(ScoreReplies(fromReplies(saved)))
	if string(got) != string(want) {
		t.Errorf("rescore %s, want %s", got, want)
	}
}
