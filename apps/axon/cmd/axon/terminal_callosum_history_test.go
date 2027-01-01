package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
	"github.com/cheetahbyte/project-callosum/client"
)

func callosumTurns(t *testing.T, raw string) []client.DetailedTurn {
	t.Helper()
	var turns []client.DetailedTurn
	if err := json.Unmarshal([]byte(raw), &turns); err != nil {
		t.Fatal(err)
	}
	return turns
}

func callosumPages(turns []client.DetailedTurn, most int) func(int64, int) (client.TurnsPage, error) {
	return func(before int64, limit int) (client.TurnsPage, error) {
		end := len(turns)
		if before > 0 {
			end = min(end, int(before)-1)
		}
		start := max(0, end-min(limit, most))
		page := client.TurnsPage{Turns: slices.Clone(turns[start:end])}
		for i := range page.Turns {
			page.Turns[i].Position = int64(start + i + 1)
		}
		if start > 0 {
			page.Next = int64(start + 1)
		}
		return page, nil
	}
}

func callosumSourceOf(turns []client.DetailedTurn) *callosumSource {
	return &callosumSource{load: callosumPages(turns, 3)}
}

func loadedCallosum(t *testing.T, turns []client.DetailedTurn) *callosumSource {
	t.Helper()
	h := callosumSourceOf(turns)
	if err := h.ensure(); err != nil {
		t.Fatal(err)
	}
	return h
}

func sampleCallosumTurns(t *testing.T) []client.DetailedTurn {
	t.Helper()
	turns := callosumTurns(t, `[
		{"prompt":"first question","outcome":"completed","answer":"Grüße.Final words.","commentary_ends":[8],
		 "steering":[{"state":"delivered","content":"go left"},{"state":"undelivered","content":"go right"}],
		 "activity_summary":[{"tool":"shell","count":3,"failed":1,"unknown":1},{"tool":"read","count":2}],"changed_paths":["a.go"]},
		{"prompt":"","outcome":"completed","answer":"Unprompted reply."},
		{"prompt":"breaks","outcome":"failed","failure":"no credit","answer":""}]`)
	turns = append(turns, retainedCallosumTurn(t))
	var long []string
	for i := range 40 {
		long = append(long, fmt.Sprintf("paragraph %d", i))
	}
	for i := range 8 {
		turns = append(turns, client.DetailedTurn{Prompt: fmt.Sprintf("question %d", i), Outcome: "completed", Answer: strings.Join(long[:5*(i+1)], "\n\n")})
	}
	return turns
}

func retainedCallosumTurn(t *testing.T) client.DetailedTurn {
	t.Helper()
	return callosumTurns(t, `[{"run_id":"r","prompt":"check it","outcome":"failed","failure":"dropped","answer":"Looking.Half an ans","commentary_ends":[8],
		"retained":true,"steering":[{"state":"delivered","request_id":"q2","content":"be quick"},{"state":"undelivered","content":"too late"}],
		"replies":[
			{"request_id":"q1","text":"Looking.","calls":[
				{"operation_id":"o1","tool":"read","state":"confirmed","outcome":"ok","arguments":"{\"path\":\"a.txt\"}","result":{"content":"{\"path\":\"a.txt\",\"content\":\"alpha\"}","bytes":9000}},
				{"operation_id":"o2","tool":"shell","state":"confirmed","outcome":"ok","exit_code":2,"arguments":"{\"command\":\"make\"}","result":{"content":"{\"status\":\"exited\",\"stdout\":\"built\",\"stderr\":\"broke\"}","bytes":50}}]},
			{"request_id":"q2","calls":[
				{"operation_id":"o3","tool":"shell","state":"unknown","arguments":"{\"command\":\"deploy\"}"},
				{"tool":"write","state":"not_started","arguments_omitted":true}]}]}]`)[0]
}

func TestCallosumHistoryShowsRetainedCallsAndResults(t *testing.T) {
	records, _, err := callosumSourceOf([]client.DetailedTurn{retainedCallosumTurn(t)}).From(0, math.MaxInt64, math.MaxInt)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range records {
		line := string(r.Message.Role) + ": " + r.Message.Text()
		for _, b := range r.Message.Blocks {
			if b.Type == core.BlockToolCall {
				line += " [" + b.CallID + " " + b.Name + string(b.Args) + "]"
			}
		}
		if r.Message.Role == core.RoleTool {
			line += fmt.Sprintf(" <%s error=%t>", r.Message.CallID, r.Message.IsError)
		}
		if r.Boundary == (r.Message.Role == core.RoleTool) {
			t.Errorf("a page may start at %q: %t", line, r.Boundary)
		}
		got = append(got, line)
	}
	want := []string{
		"user: check it",
		`assistant: Looking. [r/o1 read{"path":"a.txt"}] [r/o2 bash{"command":"make"}]`,
		"tool: alpha <r/o1 error=false>",
		"tool: built\nbroke\nExit code 2 <r/o2 error=true>",
		"user: be quick",
		`assistant:  [r/o3 bash{"command":"deploy"}] [r/q2/1 write]`,
		"tool: The outcome of this call is unknown. <r/o3 error=true>",
		"tool: This call never started. <r/q2/1 error=true>",
		"user: too late",
		"assistant: *The message above was not delivered.*",
		"assistant: Half an ans",
		"assistant: *Run failed.* dropped",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("records:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func callosumTexts(t *testing.T, h historySource, from int64) []string {
	t.Helper()
	records, _, err := h.From(from, math.MaxInt64, math.MaxInt)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, r := range records {
		texts = append(texts, string(r.Message.Role)+": "+r.Message.Text())
	}
	return texts
}

func TestCallosumHistoryShowsWhatTheTurnsSaved(t *testing.T) {
	got := callosumTexts(t, callosumSourceOf(sampleCallosumTurns(t)[:3]), 0)
	want := []string{
		"user: first question",
		"user: go left",
		"user: go right",
		"assistant: *The message above was not delivered.*",
		"assistant: Tools: `shell` ×3 (1 failed, 1 with unknown effect), `read` ×2, changed paths: 1",
		"assistant: Grüße.",
		"assistant: Final words.",
		"assistant: Unprompted reply.",
		"user: breaks",
		"assistant: *Run failed.* no credit",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("records:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCallosumHistoryShowsNotificationsApartFromUserCorrections(t *testing.T) {
	const steering = `"steering":[
		{"request_id":"q1","state":"delivered","content":"job notice","notification":true},
		{"request_id":"q1","state":"delivered","content":"user correction"},
		{"state":"undelivered","content":"late notice","notification":true},
		{"state":"undelivered","content":"late correction"}]`
	for name, tt := range map[string]struct {
		raw  string
		want []string
	}{
		"summary": {
			raw: `[{"prompt":"go","outcome":"completed","answer":"Done.",` + steering + `}]`,
			want: []string{
				"user: go", "assistant: job notice", "user: user correction",
				"assistant: late notice", "assistant: *The message above was not delivered.*",
				"user: late correction", "assistant: *The message above was not delivered.*", "assistant: Done.",
			},
		},
		"retained": {
			raw: `[{"prompt":"go","outcome":"completed","answer":"Done.","retained":true,"replies":[{"request_id":"q1","text":"Done."}],` + steering + `}]`,
			want: []string{
				"user: go", "assistant: job notice", "user: user correction", "assistant: Done.",
				"assistant: late notice", "assistant: *The message above was not delivered.*",
				"user: late correction", "assistant: *The message above was not delivered.*",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			turns := callosumTurns(t, tt.raw)
			if got := callosumTexts(t, callosumSourceOf(turns), 0); !slices.Equal(got, tt.want) {
				t.Fatalf("records:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			page, err := testView().tailPage(callosumSourceOf(turns), 100)
			if err != nil {
				t.Fatal(err)
			}
			for text, user := range map[string]bool{"job notice": false, "late notice": false, "user correction": true, "late correction": true} {
				row := slices.IndexFunc(page.Lines, func(l tui.PageLine) bool { return strings.Contains(tui.PlainText(l.Text), text) })
				if row < 0 || page.Lines[row].User != user {
					t.Errorf("%q is on row %d; want it shown with user = %t", text, row, user)
				}
			}
		})
	}
}

func TestCallosumHistoryShowsATurnStartedByANotificationApartFromUserPrompts(t *testing.T) {
	for _, outcome := range []string{"completed", "unfinished"} {
		turns := callosumTurns(t, `[{"prompt":"job notice","outcome":"completed","answer":"Seen."},
			{"prompt":"job notice","notification":true,"outcome":"`+outcome+`","answer":""}]`)
		want := []string{"user: job notice", "assistant: Seen.", "assistant: job notice"}
		if got := callosumTexts(t, callosumSourceOf(turns), 0); !slices.Equal(got, want) {
			t.Errorf("%s: records = %q, want %q", outcome, got, want)
		}
	}
}

// Every page is read from a source of its own, as the terminal reads them.
func TestCallosumHistoryPagesMatchTheWholeRendering(t *testing.T) {
	turns, hv := sampleCallosumTurns(t), testView()
	whole := loadedCallosum(t, turns)
	want := fullRender(t, whole, hv)
	limit := tui.HistPos{Off: whole.End()}

	var got string
	at := limit
	for range 1000 {
		p, err := hv.olderPage(callosumSourceOf(turns), at)
		if err != nil || p.End != at || len(p.Lines) > hv.maxRows {
			t.Fatalf("older page %+v..%+v of %d lines for %+v: %v", p.Start, p.End, len(p.Lines), at, err)
		}
		got = joined(p.Lines) + got
		if at = p.Start; at == (tui.HistPos{}) {
			break
		}
	}
	if at != (tui.HistPos{}) || got != want {
		t.Fatalf("paged backward to %+v:\n%s\nwhole:\n%s", at, got, want)
	}

	got = ""
	for range 1000 {
		p, err := hv.newerPage(callosumSourceOf(turns), at, limit)
		if err != nil || p.Start != at || len(p.Lines) > hv.maxRows {
			t.Fatalf("newer page %+v..%+v of %d lines for %+v: %v", p.Start, p.End, len(p.Lines), at, err)
		}
		got += joined(p.Lines)
		if at = p.End; at == limit {
			break
		}
	}
	if at != limit || got != want {
		t.Fatalf("paged forward to %+v:\n%s\nwhole:\n%s", at, got, want)
	}
}

func oneCallosumUnit(records []terminalapi.HistoryRecord) bool {
	return records[0].Boundary && !slices.ContainsFunc(records[1:], func(r terminalapi.HistoryRecord) bool { return r.Boundary })
}

func TestCallosumHistoryReadsAreBoundedAndContiguous(t *testing.T) {
	h := loadedCallosum(t, sampleCallosumTurns(t))
	var forward, backward []int64
	for at := h.Start(); at < h.End(); {
		records, next, err := h.From(at, h.End(), 1)
		if err != nil || len(records) == 0 || !oneCallosumUnit(records) || next <= at {
			t.Fatalf("From(%d) = %d records, next %d, %v", at, len(records), next, err)
		}
		forward, at = append(forward, records[0].Pos), next
	}
	for at := h.End(); at > h.Start(); {
		records, start, err := h.Before(at, 1)
		if err != nil || len(records) == 0 || !oneCallosumUnit(records) || start >= at {
			t.Fatalf("Before(%d) = %d records, start %d, %v", at, len(records), start, err)
		}
		backward, at = append([]int64{records[0].Pos}, backward...), start
	}
	if fmt.Sprint(forward) != fmt.Sprint(backward) {
		t.Fatalf("forward %v, backward %v", forward, backward)
	}
	limit := forward[3]
	records, next, err := h.From(forward[0], limit, math.MaxInt)
	if err != nil || len(records) != 3 || next != limit {
		t.Fatalf("From up to %d = %d records, next %d, %v", limit, len(records), next, err)
	}
}

func TestCallosumHistoryLeavesTheUnfinishedTurnToTheLiveRun(t *testing.T) {
	turns := callosumTurns(t, `[{"prompt":"old","outcome":"completed","answer":"done"},
		{"prompt":"running","outcome":"unfinished","answer":"partial","steering":[{"state":"pending","content":"hurry"}]}]`)
	h := loadedCallosum(t, turns)
	end := h.End()
	if got := strings.Join(callosumTexts(t, h, 0), "|"); got != "user: old|assistant: done|user: running" {
		t.Fatalf("history during the run: %q", got)
	}

	turns[1].Outcome, turns[1].Answer = "completed", "whole"
	turns[1].Steering[0].State = "delivered"
	if got := strings.Join(callosumTexts(t, callosumSourceOf(turns), end), "|"); got != "user: hurry|assistant: whole" {
		t.Fatalf("after the run ended, the history continues with %q", got)
	}
}

func TestCallosumHistoryTailLoadsOnce(t *testing.T) {
	turns, loads := sampleCallosumTurns(t), 0
	h := &callosumSource{load: func(before int64, limit int) (client.TurnsPage, error) {
		loads++
		return callosumPages(turns, limit)(before, limit)
	}}
	p, err := testView().tailPage(h, 60)
	if err != nil {
		t.Fatal(err)
	}
	if loads != 1 || len(p.Lines) == 0 || !strings.Contains(tui.PlainText(joined(p.Lines)), "paragraph 39") {
		t.Fatalf("%d loads for a tail of %d lines", loads, len(p.Lines))
	}
}

func TestCallosumHistoryOfANewConversationIsEmpty(t *testing.T) {
	h := callosumHistory(context.Background(), nil, "")
	p, err := testView().tailPage(h, 10)
	if err != nil || len(p.Lines) != 0 || h.Start() != h.End() {
		t.Fatalf("new conversation: %d lines, %d..%d, %v", len(p.Lines), h.Start(), h.End(), err)
	}
}

func TestCallosumHistoryReportsAFailedLoad(t *testing.T) {
	failure := errors.New("gone")
	h := &callosumSource{load: func(int64, int) (client.TurnsPage, error) { return client.TurnsPage{}, failure }}
	if _, err := testView().tailPage(h, 10); !errors.Is(err, failure) {
		t.Fatalf("tail: %v", err)
	}
	if _, _, err := h.From(0, math.MaxInt64, 1); !errors.Is(err, failure) {
		t.Fatalf("forward: %v", err)
	}
}

func TestResolveCallosumResumeEmptyIsNew(t *testing.T) {
	id, err := resolveCallosumResume(context.Background(), nil, "/does/not/exist", "")
	if id != "" || err != nil {
		t.Fatalf("got %q, %v", id, err)
	}
}

func TestFindCallosumConversation(t *testing.T) {
	pages := map[string]client.ConversationsPage{
		"":  {Next: "9"},
		"9": {Conversations: []client.ConversationSummary{{ID: "foreign", Workspace: "/other"}, {ID: "aside", Workspace: "/work", SideOf: "new"}, {ID: "new", Workspace: "/work"}}, Next: "5"},
		"5": {Conversations: []client.ConversationSummary{{ID: "old", Workspace: "/work"}}},
	}
	list := func(after string) (client.ConversationsPage, error) { return pages[after], nil }
	for _, tt := range []struct{ id, want string }{{"last", "new"}, {"old", "old"}, {"aside", "aside"}, {"foreign", ""}, {"ol", ""}} {
		got, err := findCallosumConversation("/work", tt.id, list)
		if got != tt.want || (err != nil) != (tt.want == "") {
			t.Errorf("resume %q = %q, %v; want %q", tt.id, got, err, tt.want)
		}
	}
	if _, err := findCallosumConversation("/empty", "last", list); err == nil {
		t.Error("resuming the last conversation of a workspace without any succeeded")
	}
	stuck := func(string) (client.ConversationsPage, error) { return client.ConversationsPage{Next: "1"}, nil }
	if _, err := findCallosumConversation("/work", "last", stuck); err == nil {
		t.Error("a list that does not advance ended without an error")
	}
}
