package main

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// The policy and the recall operation are tested in internal/inference and
// their storage in internal/history. This file proves only what the command
// adds: flags, wiring and what the user sees.

const (
	maskStanding = "MASK-STANDING: never touch vendor/. Read one.txt."
	maskSecond   = "MASK-T2: read two.txt"
	maskThird    = "MASK-T3: read three.txt"
	maskRecall   = "MASK-T4: quote one.txt again"
	maskLimit    = "50000"
)

var (
	maskHandle  = regexp.MustCompile(`context_recall with handle "([0-9a-f]{32})"`)
	recallStart = regexp.MustCompile(`^\[Callosum recall: handle=[0-9a-f]{32} tool=read offset=\d+ bytes=\d+ total_bytes=\d+ (?:next_offset=(\d+)|end=true)\]\n`)
)

// resultOf returns the text of the tool result for callID in req.
func resultOf(req wire.Request, callID string) string {
	for _, m := range req.Messages {
		if m.Role == soma.RoleTool && m.CallID == callID {
			return m.Blocks[0].Text
		}
	}
	return ""
}

// maskStep scripts three turns that each read a 20 KB file, then a turn in
// which the model reads the first, masked result back page by page.
func maskStep(_ int, req wire.Request) string {
	prompt, afterTool := currentPrompt(req)
	read := func(id, path string) string {
		if afterTool {
			return answer("read "+path, "")
		}
		return calls("", callBlock(id, "read", `{"path":"`+path+`"}`))
	}
	switch prompt {
	case maskStanding:
		return read("r1", "one.txt")
	case maskSecond:
		return read("r2", "two.txt")
	case maskThird:
		return read("r3", "three.txt")
	case maskRecall:
		last := lastMessage(req)
		if last.Role != soma.RoleTool {
			m := maskHandle.FindStringSubmatch(resultOf(req, "r1"))
			if m == nil {
				return answer("no handle", "")
			}
			return calls("", callBlock("k0", "context_recall", `{"handle":"`+m[1]+`"}`))
		}
		if m := recallStart.FindStringSubmatch(last.Blocks[0].Text); m != nil && m[1] != "" {
			handle := maskHandle.FindStringSubmatch(resultOf(req, "r1"))[1]
			return calls("", callBlock("k"+m[1], "context_recall", `{"handle":"`+handle+`","offset":`+m[1]+`}`))
		}
		return answer("recalled", "")
	}
	return answer("ok", "")
}

func rowCount(t *testing.T, home, table string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "history.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestShrinkingHeadroomMasksOlderResultsAndRecallReadsThemBack is the
// scripted command-line proof of automatic context management: headroom
// shrinks turn by turn, the request that would exceed the limit masks the
// older results and says so, and a later process reads a masked
// result back exactly through context_recall.
func TestShrinkingHeadroomMasksOlderResultsAndRecallReadsThemBack(t *testing.T) {
	dir, home := workspace(t)
	for _, name := range []string{"one", "two", "three"} {
		writeFile(t, name+".txt", strings.Repeat(strings.ToUpper(name)+"-PAYLOAD-", 20000/(len(name)+9))+"\n")
	}
	p := newScripted(t, maskStep)
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	offline := []string{"CALLOSUM_HOME=" + home}
	view := func(conv string) (headroom, string) {
		t.Helper()
		out, diag, code := runChild(t, dir, offline, "--max-context-bytes", maskLimit, "resume", "--context", conv)
		if code != 0 {
			t.Fatalf("resume --context: status %d:\n%s", code, diag)
		}
		h, _ := parseHeadroom(t, out)
		return h, out
	}

	// Turns 1 and 2 stay within the limit: nothing is masked, the tool is
	// not offered, and the headroom shrinks.
	_, diag, code := runChild(t, dir, env, "--max-context-bytes", maskLimit, "--retain-context", maskStanding)
	if code != 0 || strings.Contains(diag, "context_masked") {
		t.Fatalf("turn 1: status %d:\n%s", code, diag)
	}
	conv, firstRun := field(t, diag, "conversation="), field(t, diag, "run=")
	original := resultOf(lastRequest(t, p), "r1")
	if len(original) < 20000 || !strings.Contains(original, "ONE-PAYLOAD-") {
		t.Fatalf("turn 1 did not send the read result: %d bytes", len(original))
	}
	h1, _ := view(conv)
	_, diag, code = runChild(t, dir, env, "--max-context-bytes", maskLimit, "--retain-context", "resume", conv, maskSecond)
	if code != 0 || strings.Contains(diag, "context_masked") {
		t.Fatalf("turn 2: status %d:\n%s", code, diag)
	}
	h2, out := view(conv)
	if h1.room <= h2.room || h2.room <= 0 || h2.room > 10000 || !strings.Contains(out, "masked=0 masked_bytes=0") {
		t.Fatalf("headroom did not shrink within the limit: %+v then %+v\n%s", h1, h2, out)
	}
	for _, req := range p.requests() {
		for _, s := range req.Tools {
			if s.Name == "context_recall" {
				t.Fatal("context_recall was offered before anything was masked")
			}
		}
	}

	// Turn 3 reads a third file: its second request would exceed the limit,
	// so the two older results are masked in one batch and the newest stays.
	_, diag, code = runChild(t, dir, env, "--max-context-bytes", maskLimit, "--retain-context", "resume", conv, maskThird)
	if code != 0 {
		t.Fatalf("turn 3: status %d:\n%s", code, diag)
	}
	masked := lineFor(t, strings.Split(diag, "\n"), "context_masked ", "results=2")
	sentBytes := contextBytes(lastRequest(t, p).Messages) + len(lastRequest(t, p).System)
	wantParts(t, masked, "limit="+maskLimit, fmt.Sprintf("context_bytes=%d", sentBytes), fmt.Sprintf("headroom=%d", 50000-sentBytes))
	if hidden, _ := strconv.Atoi(field(t, masked, " bytes=")); hidden < 40000 {
		t.Errorf("the masks hide %d bytes: %s", hidden, masked)
	}
	req := lastRequest(t, p)
	if r1, r2, r3 := resultOf(req, "r1"), resultOf(req, "r2"), resultOf(req, "r3"); !maskHandle.MatchString(r1) || !maskHandle.MatchString(r2) ||
		!strings.Contains(r3, "THREE-PAYLOAD-") || strings.Contains(r1+r2, "PAYLOAD") {
		t.Fatalf("turn 3 results: %.200q / %.200q / %d bytes", r1, r2, len(r3))
	}
	if req.Messages[0].Blocks[0].Text != maskStanding {
		t.Errorf("the standing prompt was not sent first: %q", req.Messages[0].Blocks[0].Text)
	}
	if strings.Contains(diag, "PAYLOAD") {
		t.Errorf("stderr shows payload text:\n%s", diag)
	}

	// Offline: the view counts the masks, the history names the request,
	// and the stored originals are all still there.
	h3, out := view(conv)
	t.Logf("headroom per turn: %d, %d, then %d after masking\n%s\n%s", h1.room, h2.room, h3.room, masked, out)
	if h3.room <= h2.room || !strings.Contains(out, "masked=2 masked_bytes=") ||
		!strings.Contains(out, "mode=retained unknown=0 masked=1\n") || strings.Contains(out, "PAYLOAD") {
		t.Fatalf("view after masking: %+v\n%s", h3, out)
	}
	wantParts(t, lineFor(t, workLines(t, dir, home, firstRun), "call ", `call="r1"`), "tool=read state=confirmed", "masked_by="+field(t, masked, "request="))
	if n := rowCount(t, home, "context_masks"); n != 2 {
		t.Fatalf("%d masks recorded, want 2", n)
	}
	if rowCount(t, home, "context_results") != 3 || !dataContains(t, home, "ONE-PAYLOAD-") {
		t.Fatal("a stored original is missing")
	}

	// Turn 4, a new process: the masks are sent again,
	// none is added, and the model pages through the first result.
	before := len(p.requests())
	stdout, diag, code := runChild(t, dir, env, "--max-context-bytes", maskLimit, "resume", conv, maskRecall)
	if code != 0 || stdout != "recalled" || strings.Contains(diag, "context_masked") {
		t.Fatalf("turn 4: status %d stdout %q:\n%s", code, stdout, diag)
	}
	reqs := p.requests()[before:]
	if len(reqs) != 3 || len(reqs[0].Tools) == 0 || reqs[0].Tools[len(reqs[0].Tools)-1].Name != "context_recall" {
		t.Fatalf("turn 4 sent %d requests with tools %+v", len(reqs), reqs[0].Tools)
	}
	final := reqs[len(reqs)-1]
	var pages strings.Builder
	for _, m := range final.Messages {
		if m.Role == soma.RoleTool && m.ToolName == "context_recall" {
			text := m.Blocks[0].Text
			head := recallStart.FindString(text)
			if head == "" || len(text)-len(head) > 16384 || m.IsError {
				t.Fatalf("recall page: %.200q", text)
			}
			pages.WriteString(text[len(head):])
		}
	}
	if pages.String() != original {
		t.Fatalf("the recalled pages are %d bytes and differ from the %d-byte original", pages.Len(), len(original))
	}
	if n := rowCount(t, home, "context_masks"); n != 2 {
		t.Fatalf("turn 4 recorded masks: %d rows", n)
	}
	wantParts(t, diag, "tool=context_recall phase=finished outcome=ok")
}
