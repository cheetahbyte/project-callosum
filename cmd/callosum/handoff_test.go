package main

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// Markers of the long conversation. The standing prompt and the steering
// must survive a handoff verbatim; payloads, arguments and earlier answers
// must not reach it.
const (
	standingPrompt = "STANDING-CONSTRAINT: never edit files under vendor/. Read big.txt."
	secondPrompt   = "T2: write src.txt"
	thirdPrompt    = "T3: write unk.txt"
	fourthPrompt   = "T4: report the state"
	steerText      = "STEER-VERBATIM: also keep the changelog untouched"
	bigPayload     = "BIG-PAYLOAD-"
	writeArg       = "WRITE-ARG-SENTINEL"
	unknownArg     = "UNKNOWN-ARG-SENTINEL"
	answerOne      = "ANSWER-1-OMITTED"
	answerTwo      = "ANSWER-2-OMITTED"
	latestAnswer   = "LATEST-ANSWER-STATE: src.txt written, unk.txt unverified"
	handoffPrompt  = "HANDOFF-PROMPT: continue from here"
)

// currentPrompt returns the prompt of the turn a request belongs to (the
// last user message that is not steering) and whether a tool result
// follows it.
func currentPrompt(req wire.Request) (string, bool) {
	sawTool := false
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		switch m.Role {
		case soma.RoleTool:
			sawTool = true
		case soma.RoleUser:
			text := m.Blocks[len(m.Blocks)-1].Text
			if !strings.HasPrefix(text, "[Callosum steering") {
				return text, sawTool
			}
		case soma.RoleAssistant:
		}
	}
	return "", sawTool
}

// longStep scripts the long conversation: a read of big.txt, a confirmed
// write, a write whose process is killed after its effect, and a final
// report. Anything else is answered with "ok".
func longStep(_ int, req wire.Request) string {
	prompt, afterTool := currentPrompt(req)
	switch {
	case prompt == standingPrompt && !afterTool:
		return calls("", callBlock("r1", "read", `{"path":"big.txt"}`))
	case prompt == standingPrompt:
		return answer(answerOne, "")
	case prompt == secondPrompt && !afterTool:
		return calls("", callBlock("w1", "write", `{"path":"src.txt","content":"`+writeArg+`"}`))
	case prompt == secondPrompt:
		return answer(answerTwo, "")
	case prompt == thirdPrompt:
		return calls("", callBlock("w2", "write", `{"path":"unk.txt","content":"`+unknownArg+`"}`))
	case prompt == fourthPrompt:
		return answer(latestAnswer, "")
	}
	return answer("ok", "")
}

// long is a durable conversation with four turns: a read of a large file
// (retained when asked) during which the user steers, a confirmed write, a
// write killed after its effect (unknown) and a final report, which
// recovered the killed run.
type long struct {
	dir, home, conv string
	runs            []string // the four runs in order
	env             []string // provider and data directory
	count           string   // one line per tool handler execution
	p               *scripted
}

func longConversation(t *testing.T, retain bool) *long {
	t.Helper()
	dir, home := workspace(t)
	writeFile(t, "big.txt", strings.Repeat(bigPayload, 2000)+"\n")
	l := &long{dir: dir, home: home, count: filepath.Join(t.TempDir(), "count"), p: newScripted(t, longStep)}
	l.env = append(l.p.env(), "CALLOSUM_HOME="+home)
	// These turns count real handlers and inject a gate and a crash at runtime barriers.
	fixtureEnv := runtimeFixtureEnv(append(slices.Clone(l.env), "CALLOSUM_TEST_COUNT="+l.count))
	var retainFlag []string
	if retain {
		retainFlag = []string{"--retain-context"}
	}

	// Turn 1: steer while the read runs; the next request delivers it.
	fifo := mkfifo(t)
	first := spawn(t, dir, append(fixtureEnv, "CALLOSUM_TEST_GATE=before-effect="+fifo), slices.Concat(retainFlag, []string{standingPrompt})...)
	line := first.await(t, "conversation=")
	l.conv = field(t, line, "conversation=")
	l.runs = append(l.runs, field(t, line, "run="))
	held := openGate(t, first, fifo)
	steerOK(t, dir, home, "steer", l.runs[0], steerText)
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if out, diag, code := first.wait(t); code != 0 || out != answerOne {
		t.Fatalf("turn 1: status %d stdout %q:\n%s", code, out, diag)
	}

	_, diag, code := runChild(t, dir, fixtureEnv, slices.Concat(retainFlag, []string{"resume", l.conv, secondPrompt})...)
	if code != 0 {
		t.Fatalf("turn 2: status %d:\n%s", code, diag)
	}
	l.runs = append(l.runs, field(t, diag, "run="))
	_, diag, code = runChild(t, dir, append(fixtureEnv, "CALLOSUM_TEST_BARRIER=after-effect"), "resume", l.conv, thirdPrompt)
	if code != killed {
		t.Fatalf("turn 3: status %d, want killed:\n%s", code, diag)
	}
	l.runs = append(l.runs, field(t, diag, "run="))
	startSessionHost(t, dir, l.env)
	_, diag, code = runChild(t, dir, l.env, "resume", l.conv, fourthPrompt)
	if code != 0 {
		t.Fatalf("turn 4: status %d:\n%s", code, diag)
	}
	wantParts(t, diag, "recovered earlier run "+l.runs[2])
	l.runs = append(l.runs, field(t, diag, "run="))
	if n := countLines(t, l.count); n != 3 {
		t.Fatalf("tool handlers ran %d times, want 3", n)
	}
	return l
}

// offline runs the command without Soma settings.
func (l *long) offline(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return runChild(t, l.dir, []string{"CALLOSUM_HOME=" + l.home}, args...)
}

// contextBytes is what the context limit counts in a request: every text
// block and every tool argument.
func contextBytes(msgs []soma.Message) int {
	n := 0
	for _, m := range msgs {
		for _, b := range m.Blocks {
			n += len(b.Text) + len(b.Args)
		}
	}
	return n
}

// headroom parses the first line of `resume --context`.
type headroom struct{ bytes, limit, room int }

func parseHeadroom(t *testing.T, out string) (headroom, []string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	num := func(key string) int {
		n, err := strconv.Atoi(field(t, lines[0], key))
		if err != nil {
			t.Fatalf("%s in %q: %v", key, lines[0], err)
		}
		return n
	}
	return headroom{bytes: num("context_bytes="), limit: num("limit="), room: num("headroom=")}, lines
}

// TestContextHeadroom shows, without contacting the model, what each turn
// adds to a continuation and how much room is left; the total is exactly
// what the next continuation sends besides its prompt.
func TestContextHeadroom(t *testing.T) {
	l := longConversation(t, true)
	sent := len(l.p.requests())

	out, diag, code := l.offline(t, "resume", "--context", l.conv[:8])
	if code != 0 {
		t.Fatalf("status %d:\n%s", code, diag)
	}
	h, lines := parseHeadroom(t, out)
	wantParts(t, lines[0], "conversation="+l.conv)
	if h.limit != 262144 || h.room != h.limit-h.bytes || h.bytes < 24000 {
		t.Errorf("headroom %+v", h)
	}
	turnLines := lines[1:]
	if len(turnLines) != 4 {
		t.Fatalf("want one line per turn:\n%s", out)
	}
	sum := 0
	for i, want := range []string{
		"turn=1 outcome=completed mode=retained unknown=0 masked=0",
		"turn=2 outcome=completed mode=retained unknown=0 masked=0",
		"turn=3 outcome=interrupted mode=summary unknown=1 masked=0",
		"turn=4 outcome=completed mode=summary unknown=0 masked=0",
	} {
		n, err := strconv.Atoi(field(t, turnLines[i], "bytes="))
		if err != nil {
			t.Fatal(err)
		}
		sum += n
		if got := strings.Replace(turnLines[i], fmt.Sprintf(" bytes=%d", n), "", 1); got != want {
			t.Errorf("turn line %q, want %q with bytes", turnLines[i], want)
		}
	}
	if sum != h.bytes {
		t.Errorf("turn bytes sum to %d, total %d", sum, h.bytes)
	}
	if strings.Contains(out, standingPrompt) || strings.Contains(out, bigPayload) || strings.Contains(out, latestAnswer) {
		t.Errorf("the view shows prompt, payload or answer text:\n%s", out)
	}
	if n := len(l.p.requests()); n != sent {
		t.Fatalf("the view sent %d requests", n-sent)
	}

	// The next continuation sends exactly the reported bytes plus its prompt.
	if _, diag, code = runChild(t, l.dir, l.env, "resume", l.conv, "next"); code != 0 {
		t.Fatalf("continuation: status %d:\n%s", code, diag)
	}
	if got := contextBytes(lastRequest(t, l.p).Messages); got != h.bytes+len("next") {
		t.Errorf("continuation sent %d bytes, view said %d + %d", got, h.bytes, len("next"))
	}

	// Under a smaller limit the view says plainly that nothing fits and
	// names the handoff.
	out, diag, code = l.offline(t, "--max-context-bytes", "1000", "resume", "--context", l.conv)
	if code != 0 {
		t.Fatalf("status %d:\n%s", code, diag)
	}
	h, _ = parseHeadroom(t, out)
	if h.limit != 1000 || h.room != 0 {
		t.Errorf("headroom under 1000: %+v", h)
	}
	wantParts(t, out, "over the limit", "nothing can be sent", `callosum handoff `+l.conv+` "prompt"`)

	for _, args := range [][]string{
		{"resume", "--context", "abcdef12"},
		{"resume", "--context"},
		{"--max-requests", "3", "resume", "--context", l.conv},
		{"--retain-context", "resume", "--context", l.conv},
	} {
		_, diag, code := l.offline(t, args...)
		want := 2
		if args[len(args)-1] == "abcdef12" {
			want = 1
		}
		if code != want {
			t.Errorf("%v: status %d, want %d:\n%s", args, code, want, diag)
		}
	}
}

// TestOverLimitResumeIsNotADeadEnd refuses a continuation that does not
// fit a small limit even with its large tool result masked (0032), with
// the way out and nothing sent; a handoff then starts a new conversation.
func TestOverLimitResumeIsNotADeadEnd(t *testing.T) {
	l := longConversation(t, true)
	sent := len(l.p.requests())
	_, diag, code := runChild(t, l.dir, l.env, "--max-context-bytes", "1000", "resume", l.conv, "next")
	if code != 1 || strings.Contains(diag, "run=") || strings.Contains(diag, "context_masked") {
		t.Fatalf("over the limit: status %d:\n%s", code, diag)
	}
	wantParts(t, diag, "even with 1 more tool results masked, over the context limit of 1000 bytes", "callosum resume --context "+l.conv,
		`callosum handoff `+l.conv+` "prompt"`, "nothing was sent")
	if n := len(l.p.requests()); n != sent {
		t.Fatalf("the refusal sent %d requests", n-sent)
	}
	if got := tablesWith(t, l.home, bigPayload); !slices.Equal(got, []string{"context_results"}) || rowCount(t, l.home, "context_masks") != 0 {
		t.Fatalf("the refusal recorded a mask or moved the payload: %v", got)
	}

	out, diag, code := runChild(t, l.dir, l.env, "--max-context-bytes", "4096", "handoff", l.conv, handoffPrompt)
	if code != 0 || out != "ok" {
		t.Fatalf("handoff: status %d stdout %q:\n%s", code, out, diag)
	}
	reqs := l.p.requests()
	if len(reqs) != sent+1 {
		t.Fatalf("handoff sent %d requests, want 1", len(reqs)-sent)
	}
	if n := contextBytes(reqs[sent].Messages); n > 4096 {
		t.Errorf("handoff request is %d bytes, over its limit", n)
	}
	if field(t, diag, "conversation=") == l.conv {
		t.Errorf("the handoff continued the source conversation:\n%s", diag)
	}
}

// handoff hands off l's conversation with args before the subcommand and
// returns the single request it sent and its stderr.
func (l *long) handoff(t *testing.T, flags ...string) (wire.Request, string) {
	t.Helper()
	sent := len(l.p.requests())
	out, diag, code := runChild(t, l.dir, l.env, slices.Concat(flags, []string{"handoff", l.conv, handoffPrompt})...)
	if code != 0 || out != "ok" {
		t.Fatalf("handoff %v: status %d stdout %q:\n%s", flags, code, out, diag)
	}
	reqs := l.p.requests()
	if len(reqs) != sent+1 {
		t.Fatalf("handoff sent %d requests, want 1", len(reqs)-sent)
	}
	return reqs[sent], diag
}

// handoffRecord returns the record of a handoff's first request, which is
// one user message: the record, then the prompt.
func handoffRecord(t *testing.T, req wire.Request) string {
	t.Helper()
	if len(req.Messages) != 1 || len(req.Messages[0].Blocks) != 2 || req.Messages[0].Blocks[1].Text != handoffPrompt {
		t.Fatalf("handoff request:\n%s", strings.Join(describeAll(req.Messages), "\n"))
	}
	return req.Messages[0].Blocks[0].Text
}

// TestHandoffCarriesInstructionsAndEffectsWithoutPayloads hands off the
// long conversation with and without retention: the one request carries
// the standing prompt and delivered steering verbatim, the changed path,
// the unknown effect and the latest answer, and never a saved payload,
// argument or earlier answer. Nothing runs again.
func TestHandoffCarriesInstructionsAndEffectsWithoutPayloads(t *testing.T) {
	for _, retain := range []bool{true, false} {
		t.Run(fmt.Sprintf("retain=%t", retain), func(t *testing.T) {
			l := longConversation(t, retain)
			if retain {
				if got := tablesWith(t, l.home, bigPayload); !slices.Equal(got, []string{"context_results"}) {
					t.Fatalf("the retained read result is stored in %v", got)
				}
			} else if dataContains(t, l.home, bigPayload) {
				t.Fatal("a run without retention stored its read result")
			}
			req, diag := l.handoff(t)
			record := handoffRecord(t, req)
			wantParts(t, record,
				"[Callosum handoff record of conversation "+l.conv,
				"It covers 4 earlier turn(s)",
				fmt.Sprintf("Assistant answers other than the latest (%d bytes)", len(answerOne)+len(answerTwo)),
				"This record is history only, and nothing from the earlier conversation will run again. Verify the current workspace state",
				"Earlier turn 1 [completed]\nuser: "+standingPrompt+"\nsteer: "+steerText+"\n- tool=read state=confirmed",
				"Earlier turn 2 [completed]\nuser: "+secondPrompt+"\n"+`- tool=write state=confirmed changed "src.txt"`,
				"Earlier turn 3 [interrupted]\nuser: "+thirdPrompt+"\n- tool=write state=unknown: "+unknownWording+"\n"+endingNote("interrupted"),
				"Earlier turn 4 [completed]\nuser: "+fourthPrompt,
				"Latest answer (turn 4, completed):\n"+latestAnswer)
			wantNone(t, "handoff record", record, bigPayload, writeArg, unknownArg, answerOne, answerTwo, `"path"`, `"content"`, "grant")
			wantParts(t, diag, fmt.Sprintf("handoff_of=%s record_bytes=%d", l.conv, len(record)),
				"callosum: earlier run "+l.runs[2]+" operation ", " tool=write effect=unknown; it may have taken effect, verify before retrying")
			if n := countLines(t, l.count); n != 3 {
				t.Errorf("tool handlers ran %d times, want the source's 3", n)
			}
		})
	}
}

// rows renders every row of every table of the history database.
func rows(t *testing.T, home string) map[string][]string {
	t.Helper()
	db := openDB(t, home)
	out := map[string][]string{}
	for _, table := range tableNames(t, db) {
		out[table] = tableRows(t, db, table)
	}
	return out
}

func tableRows(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	r, err := db.QueryContext(t.Context(), `SELECT * FROM "`+table+`"`) //nolint:gosec // G202: table names come from sqlite_master.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	cols, err := r.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for r.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := r.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%q", vals))
	}
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestHandoffLeavesSourceIntact hands off the long conversation: every
// stored row and the transcript of the source stay as they were and it can
// still be continued with its retained payloads; the new conversation is
// listed and linked, and after the source moved on a continuation in a new
// process sends the stored record again, not a rebuilt one.
func TestHandoffLeavesSourceIntact(t *testing.T) {
	l := longConversation(t, true)
	transcript, _, _ := l.offline(t, "resume", l.conv)
	before := rows(t, l.home)

	req, diag := l.handoff(t)
	conv, run := field(t, diag, "conversation="), field(t, diag, "run=")
	if got, _, _ := l.offline(t, "resume", l.conv); got != transcript {
		t.Errorf("source transcript changed:\n%s\nwant\n%s", got, transcript)
	}
	after := rows(t, l.home)
	for table, kept := range before {
		for _, row := range kept {
			if !slices.Contains(after[table], row) {
				t.Errorf("%s row changed or removed by the handoff: %s", table, row)
			}
		}
	}
	list, _, _ := l.offline(t, "resume")
	if !strings.Contains(list, conv) || !strings.Contains(list, l.conv) || strings.Count(list, "\n") != 2 {
		t.Errorf("listing:\n%s", list)
	}
	record := handoffRecord(t, req)
	wantParts(t, workLines(t, l.dir, l.home, run)[0], "conversation="+conv, "follows=none", fmt.Sprintf("snapshot_bytes=%d", len(record)), "handoff_of="+l.conv)
	wantParts(t, workLines(t, l.dir, l.home, l.runs[3])[0], "handoff_of=none")

	if _, diag, code := runChild(t, l.dir, l.env, "resume", l.conv, "source again"); code != 0 {
		t.Fatalf("continue the source: status %d:\n%s", code, diag)
	}
	if again := lastRequest(t, l.p); !slices.ContainsFunc(again.Messages, func(m soma.Message) bool {
		return m.Role == soma.RoleTool && strings.Contains(m.Text(), bigPayload)
	}) {
		t.Error("the source's continuation lost its retained read result")
	}

	// The source has a fifth turn now; the new conversation still sends the
	// record it was started with, from storage.
	if _, diag, code := runChild(t, l.dir, l.env, "resume", conv, "after the handoff"); code != 0 {
		t.Fatalf("continue the new conversation: status %d:\n%s", code, diag)
	}
	wantMessages(t, lastRequest(t, l.p).Messages, []string{describe(req.Messages[0]), "assistant: ok", "user: after the handoff"})
}

// TestHandoffIsAnAgentRun hands off a conversation without any flag: the
// new run is offered the full durable toolset and its history records
// tools=agent and no grant.
func TestHandoffIsAnAgentRun(t *testing.T) {
	l := longConversation(t, false)
	req, diag := l.handoff(t)
	wantTools(t, req, durableTools...)
	lines := workLines(t, l.dir, l.home, field(t, diag, "run="))
	wantParts(t, lines[0], "handoff_of="+l.conv, "tools=agent")
	for _, line := range lines {
		if strings.Contains(line, "grant") {
			t.Errorf("the handoff run records a grant: %q", line)
		}
	}
}

func TestHandoffContextLimitBreaksOutProjectGuidance(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "AGENTS.md", "Prefer tabs. "+guidanceSentinel+"\n")
	p := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	_, diag, code := runChild(t, dir, env, "first")
	if code != 0 {
		t.Fatalf("source: status %d: %s", code, diag)
	}
	conv := field(t, diag, "conversation=")

	_, diag, code = runChild(t, dir, env, "handoff", conv, handoffPrompt)
	if code != 0 {
		t.Fatalf("handoff: status %d: %s", code, diag)
	}
	req := lastRequest(t, p)
	wantParts(t, req.System, guidanceSentinel)
	record := handoffRecord(t, req)
	wantNone(t, "handoff record", record, guidanceSentinel)
	size := contextBytes(req.Messages) + len(req.System)
	limit := size - 1 // Fits without the labeled system prompt.
	sent := len(p.requests())

	_, diag, code = runChild(t, dir, env, "--max-context-bytes", strconv.Itoa(limit), "handoff", conv, handoffPrompt)
	if code != 1 || len(p.requests()) != sent || strings.Contains(diag, "run=") {
		t.Fatalf("over-limit handoff: status %d, %d new requests: %s", code, len(p.requests())-sent, diag)
	}
	wantParts(t, diag, fmt.Sprintf("would be %d bytes, over the context limit of %d bytes", size, limit),
		fmt.Sprintf("new prompt %d, project guidance %d)", len(handoffPrompt), len(req.System)), "nothing was sent")
	wantNone(t, "handoff refusal", diag, guidanceSentinel)
}

// TestHandoffRefusals refuses, before anything is accepted or sent, a
// record over the limit (with its sizes), unknown and foreign
// sources and --ephemeral; a missing prompt is a usage error.
func TestHandoffRefusals(t *testing.T) {
	l := longConversation(t, false)
	sent := len(l.p.requests())
	list, _, _ := l.offline(t, "resume")
	other := t.TempDir()
	startSessionHost(t, other, l.env)
	for _, tc := range []struct {
		name string
		dir  string
		env  []string
		args []string
		code int
		want []string
	}{
		{"over the limit", l.dir, l.env, []string{"--max-context-bytes", "300", "handoff", l.conv, handoffPrompt}, 1, []string{
			"cannot hand off conversation " + l.conv + ": the handoff record and prompt would be ", "over the context limit of 300 bytes",
			fmt.Sprintf("earlier prompts and steering %d, earlier context 0, ", len(standingPrompt)+len(steerText)+len(secondPrompt)+len(thirdPrompt)+len(fourthPrompt)),
			fmt.Sprintf("latest answer %d, ", len(latestAnswer)), fmt.Sprintf("new prompt %d)", len(handoffPrompt)),
			"a handoff record is never cut", "nothing was sent",
		}},
		{"unknown", l.dir, l.env, []string{"handoff", "abcdef12", handoffPrompt}, 1, []string{"no conversation with that ID", "nothing was sent"}},
		{"other workspace", other, l.env, []string{"handoff", l.conv, handoffPrompt}, 1, []string{"no conversation with that ID", "nothing was sent"}},
		{"ephemeral", l.dir, l.env, []string{"--ephemeral", "handoff", l.conv, handoffPrompt}, 1, []string{"--ephemeral saves nothing", "nothing was sent"}},
		{"no prompt", l.dir, l.env, []string{"handoff", l.conv}, 2, []string{"Usage:"}},
		{"no target", l.dir, l.env, []string{"handoff"}, 2, []string{"Usage:"}},
	} {
		_, diag, code := runChild(t, tc.dir, tc.env, tc.args...)
		if code != tc.code || strings.Contains(diag, "run=") {
			t.Errorf("%s: status %d, want %d:\n%s", tc.name, code, tc.code, diag)
		}
		wantParts(t, diag, tc.want...)
	}
	if n := len(l.p.requests()); n != sent {
		t.Errorf("refusals sent %d requests", n-sent)
	}
	if got, _, _ := l.offline(t, "resume"); got != list {
		t.Errorf("refusals changed the listing:\n%s\nwant\n%s", got, list)
	}
}

// A different client setting does not rebind the host. Restart the host on
// the same checkout and store with a different endpoint to exercise that refusal.
func TestHandoffRefusesDifferentHostEndpoint(t *testing.T) {
	dir, home := workspace(t)
	first := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	other := newScripted(t, func(int, wire.Request) string { return answer("unexpected", "") })
	var conv string
	if !t.Run("seed", func(t *testing.T) {
		env := append(first.env(), "CALLOSUM_HOME="+home)
		startSessionHost(t, dir, env)
		_, diag, code := runChild(t, dir, env, "first")
		if code != 0 {
			t.Fatalf("source: status %d: %s", code, diag)
		}
		conv = field(t, diag, "conversation=")
	}) {
		return
	}
	env := append(other.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	before, _, _ := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume")
	_, diag, code := runChild(t, dir, env, "handoff", conv, handoffPrompt)
	if code != 1 || strings.Contains(diag, "run=") {
		t.Errorf("different endpoint: status %d: %s", code, diag)
	}
	wantParts(t, diag, "different endpoint", "nothing was sent")
	if len(first.requests()) != 1 || len(other.requests()) != 0 {
		t.Errorf("requests: original endpoint %d, new endpoint %d", len(first.requests()), len(other.requests()))
	}
	if after, _, _ := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume"); after != before {
		t.Errorf("refusal changed the listing:\n%s\nwant\n%s", after, before)
	}
}

// TestHandoffOfLiveConversationIsRefused refuses to hand off a conversation
// whose run is blocked in a model request, naming the run to steer.
func TestHandoffOfLiveConversationIsRefused(t *testing.T) {
	dir, home := workspace(t)
	g := newGate()
	p := gatedScripted(t, g, func(_ int, req wire.Request) string {
		if lastMessage(req).Text() == primaryTask {
			g.hold()
			return answer("primary done", "")
		}
		return answer("ok", "")
	})
	env := append(p.env(), "CALLOSUM_HOME="+home)
	startSessionHost(t, dir, env)
	primary := spawn(t, dir, env, primaryTask)
	line := primary.await(t, "conversation=")
	conv, run := field(t, line, "conversation="), field(t, line, "run=")
	primary.until(t, g.arrived)

	_, diag, code := runChild(t, dir, env, "handoff", conv, handoffPrompt)
	if code != 1 || strings.Contains(diag, "run=") {
		t.Errorf("handoff while live: status %d:\n%s", code, diag)
	}
	wantParts(t, diag, "cannot hand off conversation "+conv+": it is working in run "+run, `callosum steer `+run+` "message"`, "nothing was sent")
	if n := len(requestsWith(p.requests(), handoffPrompt)); n != 0 {
		t.Errorf("the refused handoff sent %d requests", n)
	}
	if list, _, _ := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "resume"); strings.Count(list, "\n") != 1 {
		t.Errorf("listing:\n%s", list)
	}
	g.open()
	if out, pdiag, code := primary.wait(t); code != 0 || out != "primary done" {
		t.Fatalf("primary: status %d stdout %q:\n%s", code, out, pdiag)
	}
}

// TestHandoffRequestIDDeduplicates resends a handoff: the original is
// reported and nothing new starts; the same ID for other input is refused.
func TestHandoffRequestIDDeduplicates(t *testing.T) {
	l := longConversation(t, false)
	_, diag := l.handoff(t, "--request-id", "handoff-1")
	conv, run := field(t, diag, "conversation="), field(t, diag, "run=")
	sent := len(l.p.requests())

	_, diag, code := runChild(t, l.dir, l.env, "--request-id", "handoff-1", "handoff", l.conv[:8], handoffPrompt)
	want := fmt.Sprintf("request ID was already accepted as run %s in conversation %s (outcome completed); nothing was sent", run, conv)
	if code != 0 || !strings.Contains(diag, want) || strings.Contains(diag, "conversation=") {
		t.Errorf("resend: status %d:\n%s", code, diag)
	}
	for _, args := range [][]string{
		{"--request-id", "handoff-1", "handoff", l.conv, "other prompt"},
		{"--request-id", "handoff-1", "resume", l.conv, handoffPrompt},
		{"--request-id", "handoff-1", handoffPrompt},
	} {
		if _, diag, code := runChild(t, l.dir, l.env, args...); code != 1 || !strings.Contains(diag, "already used for other input") {
			t.Errorf("%v: status %d:\n%s", args, code, diag)
		}
	}
	if n := len(l.p.requests()); n != sent {
		t.Errorf("resends sent %d requests", n-sent)
	}
	if list, _, _ := l.offline(t, "resume"); strings.Count(list, "\n") != 2 {
		t.Errorf("listing:\n%s", list)
	}
}
