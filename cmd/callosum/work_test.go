package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
	_ "modernc.org/sqlite" // read-only inspection of the history database
)

func sha(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// workspace makes a temporary current directory and data directory.
func workspace(t *testing.T) (dir, home string) {
	t.Helper()
	dir = t.TempDir()
	t.Chdir(dir)
	home = filepath.Join(shortHome(t), "data")
	t.Setenv("CALLOSUM_HOME", home)
	return dir, home
}

func TestWorkHistoryRoundTrip(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "answer", "broken\n")
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(usagePresent, callBlock("inspect", "read", `{"path":"answer"}`))
		case 1:
			args := fmt.Sprintf(`{"path":"answer","revision":%q,"old":"broken","new":"fixed"}`, revisionOf(t, lastMessage(req)))
			return calls(usageZero, callBlock("repair", "edit", args))
		case 2:
			return calls("", callBlock("proof", "shell", `{"command":"grep -qx fixed answer"}`))
		}
		return answer("repaired", usagePresent)
	})
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "5s", "fix the check"}, &out, &diag); code != 0 || out.String() != "repaired" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	conv, runID := field(t, diag.String(), "conversation="), field(t, diag.String(), "run=")
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}

	lines := workLines(t, dir, home, runID)
	var kinds []string
	for _, l := range lines {
		kinds = append(kinds, strings.Fields(l)[0])
	}
	want := []string{"run", "request", "operation", "request", "operation", "change", "request", "operation", "request", "call", "call", "call", "outcome"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("records in order %v, want %v:\n%s", kinds, want, strings.Join(lines, "\n"))
	}
	if !regexp.MustCompile(`^run ` + runID + ` conversation=` + conv + ` instruction=` + conv + `#\d+ state=completed initiator=user agent=[0-9a-f]{32} instance=[0-9a-f]{32} computer=local `).MatchString(lines[0]) {
		t.Errorf("run line %q", lines[0])
	}
	wantParts(t, lines[0], fmt.Sprintf("workspace=%q", root), `provider=soma upstream="fixture" model="test-model" started=`)
	// A new agent run records its tools and no grant.
	wantParts(t, lines[0], "tools=agent delegated_by=none")
	wantParts(t, lines[1], "number=1 outcome=completed upstream=reported", `finish="tool_calls"`, "input_tokens=12 output_tokens=3 cache_read=4 cache_write=1")
	wantParts(t, lines[3], "number=2 ", "input_tokens=0 output_tokens=0 cache_read=0 cache_write=0")
	wantParts(t, lines[6], "number=3 ", "input_tokens=missing output_tokens=missing cache_read=missing cache_write=missing")
	wantParts(t, lines[8], "number=4 outcome=completed", `finish="stop"`, "input_tokens=12")
	wantParts(t, lines[2], `call="inspect" tool=read decision=allowed outcome=ok effect=none`)
	wantParts(t, lines[4], `call="repair" tool=edit decision=allowed outcome=ok effect=confirmed`)
	wantParts(t, lines[7], `call="proof" tool=shell decision=allowed outcome=ok effect=untracked shell_status=exited exit_code=0`)
	for i, op := range []int{2, 4, 7} {
		if !strings.Contains(lines[op], "request="+strings.Fields(lines[[]int{1, 3, 6}[i]])[1]) {
			t.Errorf("operation %q is not linked to the request before it", lines[op])
		}
	}
	for _, l := range lines {
		if strings.Contains(l, "grant") {
			t.Errorf("a new run records a grant: %q", l)
		}
	}
	edit := strings.Fields(lines[4])[1]
	disk, err := os.ReadFile("answer")
	if err != nil || string(disk) != "fixed\n" {
		t.Fatalf("file %q, %v", disk, err)
	}
	after := fmt.Sprintf("after=sha256:%s/%d", sha(string(disk)), len(disk))
	wantParts(t, lines[5], "change operation="+edit+` path="answer" kind=replaced before=sha256:`+sha("broken\n")+"/7 "+after)
	wantParts(t, lines[0], "live=false follows=none retained=false request_id=", "cancel_accepted=false format=1")
	wantParts(t, lines[9], `call position=0 call="inspect" tool=read state=confirmed operation=`+strings.Fields(lines[2])[1])
	wantParts(t, lines[10], `call position=0 call="repair" tool=edit state=confirmed operation=`+edit+` path="answer"`)
	wantParts(t, lines[11], `call position=0 call="proof" tool=shell state=confirmed operation=`+strings.Fields(lines[7])[1])
	if lines[12] != "outcome completed" {
		t.Errorf("outcome line %q", lines[12])
	}

	byPath := workLines(t, dir, home, "--path", "answer")
	if len(byPath) != 1 || !strings.HasPrefix(byPath[0], runID+" conversation="+conv+" instruction="+conv+"#") {
		t.Fatalf("path query %q", byPath)
	}
	wantParts(t, byPath[0], "operation="+edit+" kind=replaced "+after+" at=")
	if _, diag, code := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "history", "--path", "missing.txt"); code != 0 || !strings.Contains(diag, "No recorded run") {
		t.Errorf("unchanged path: status %d stderr %q", code, diag)
	}
	if _, diag, code := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "history", "0123456789abcdef"); code != 1 || !strings.Contains(diag, "no run with that ID") {
		t.Errorf("unknown run: status %d stderr %q", code, diag)
	}
}

// TestWorkHistoryRecordsDecisions: a file-tool path outside the workspace
// and an unknown tool are rejected as invalid arguments, never denied, while
// shell, which may reach outside, is allowed. Nothing records a grant.
func TestWorkHistoryRecordsDecisions(t *testing.T) {
	dir, home := workspace(t)
	absolute := filepath.Join(t.TempDir(), "absolute.txt")
	p := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls("",
				callBlock("out", "read", `{"path":"../outside.txt"}`),
				callBlock("abs", "write", fmt.Sprintf(`{"path":%q,"content":"x"}`, absolute)),
				callBlock("odd", "teleport", `{}`),
				callBlock("sh", "shell", `{"command":"true"}`))
		}
		msgs := req.Messages[len(req.Messages)-4:]
		for _, m := range msgs[:2] {
			if !m.IsError || m.Text() != "rejected: file tools take a path relative to the workspace; use shell for anything outside it" {
				t.Errorf("outside path result = %+v", m)
			}
		}
		if !msgs[2].IsError || msgs[3].IsError {
			t.Errorf("unknown tool and shell results = %+v, %+v", msgs[2], msgs[3])
		}
		return answer("ok", "")
	})
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "5s", "overreach"}, &out, &diag); code != 0 || out.String() != "ok" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	if _, err := os.Stat(absolute); !os.IsNotExist(err) {
		t.Errorf("an absolute file-tool path was written: %v", err)
	}
	lines := workLines(t, dir, home, field(t, diag.String(), "run="))
	wantParts(t, lines[0], "tools=agent")
	wantParts(t, lineFor(t, lines, "operation ", `call="out"`), "tool=read decision=rejected outcome=rejected effect=none")
	wantParts(t, lineFor(t, lines, "operation ", `call="abs"`), "tool=write decision=rejected outcome=rejected effect=none")
	wantParts(t, lineFor(t, lines, "operation ", `call="odd"`), "tool=unknown decision=rejected outcome=rejected effect=none")
	wantParts(t, lineFor(t, lines, "operation ", `call="sh"`), "tool=shell decision=allowed outcome=ok effect=untracked shell_status=exited exit_code=0")
	lineFor(t, lines, "outcome completed", "")
	for _, l := range lines {
		if strings.Contains(l, "grant") || strings.Contains(l, "denied") {
			t.Errorf("history line %q", l)
		}
	}
}

func TestWorkHistoryUnknownAfterCrash(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "note", "one\n")
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls("", callBlock("look", "read", `{"path":"note"}`))
		case 1:
			args := fmt.Sprintf(`{"path":"note","revision":%q,"old":"one","new":"two"}`, revisionOf(t, lastMessage(req)))
			return calls("", callBlock("change", "edit", args))
		case 2:
			want := []string{
				"user: edit the note",
				"assistant: " + summaryHeader + "\n- tool=read state=confirmed\n- tool=edit state=unknown: " + unknownWording + " | " + endingNote("interrupted"),
				"user: next",
			}
			// The continuation is an agent run again.
			wantTools(t, req, durableTools...)
			if got := describeAll(req.Messages); !slices.Equal(got, want) {
				t.Errorf("continuation sent\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			return answer("fine", "")
		}
		t.Error("unexpected request")
		return answer("no", "")
	})
	env := runtimeFixtureEnv(append(p.env(), "CALLOSUM_HOME="+home))
	_, diag, code := runChild(t, dir, append(env, "CALLOSUM_TEST_BARRIER=after-effect#2"), "--timeout", "5s", "edit the note")
	if code != killed {
		t.Fatalf("crashing child exited %d: %s", code, diag)
	}
	conv, runID := field(t, diag, "conversation="), field(t, diag, "run=")

	lines := workLines(t, dir, home, runID)
	if !strings.Contains(lines[0], ` state="incomplete record" `) || lines[len(lines)-1] != `outcome "incomplete record"` {
		t.Errorf("run is not an incomplete record:\n%s", strings.Join(lines, "\n"))
	}
	wantParts(t, lineFor(t, lines, "operation ", `call="look"`), "outcome=ok effect=none")
	edit := lineFor(t, lines, "operation ", `call="change"`)
	wantParts(t, edit, "decision=allowed", "outcome=unsettled effect=unknown")
	for _, l := range lines {
		if strings.HasPrefix(l, "change ") {
			t.Errorf("unconfirmed change recorded: %q", l)
		}
	}

	out, diag, code := runChild(t, dir, env, "resume", conv, "next")
	warning := fmt.Sprintf("earlier run %s operation %s tool=edit effect=unknown; it may have taken effect, verify before retrying", runID, strings.Fields(edit)[1])
	if code != 0 || out != "fine" || !strings.Contains(diag, warning) {
		t.Fatalf("resume: status %d stdout %q stderr %q", code, out, diag)
	}
	if got, err := os.ReadFile("note"); err != nil || string(got) != "two\n" {
		t.Errorf("file %q, %v; want the edit applied exactly once", got, err)
	}
	if n := len(p.requests()); n != 3 {
		t.Errorf("provider requests = %d, want 3", n)
	}
}

func TestWorkHistoryCancelAfterEdit(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "color", "red\n")
	seams.WrapCall = func(next runtime.ToolCall) runtime.ToolCall {
		return func(ctx context.Context, name string, args json.RawMessage) (string, error) {
			res, err := next(ctx, name, args)
			if name != "edit" || err != nil {
				return res, err
			}
			// The rename happened; interrupt the run and block until it stops.
			self, findErr := os.FindProcess(os.Getpid())
			if findErr == nil {
				findErr = self.Signal(os.Interrupt)
			}
			if findErr != nil {
				t.Error(findErr)
			}
			<-ctx.Done()
			return "", ctx.Err()
		}
	}
	t.Cleanup(func() { seams.WrapCall = nil })
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls("", callBlock("look", "read", `{"path":"color"}`))
		case 1:
			args := fmt.Sprintf(`{"path":"color","revision":%q,"old":"red","new":"blue"}`, revisionOf(t, lastMessage(req)))
			return calls("", callBlock("swap", "edit", args))
		}
		t.Error("request after cancellation")
		return answer("no", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	// The interrupt seam must run in the process that owns the tool.
	if code := runWithSavedChat([]string{"--timeout", "5s", "change color"}, &out, &diag, standaloneChatCommand); code != 130 {
		t.Fatalf("status %d stderr %q", code, diag.String())
	}
	lines := workLines(t, dir, home, field(t, diag.String(), "run="))
	wantParts(t, lineFor(t, lines, "operation ", `call="swap"`), "outcome=cancelled effect=unknown")
	lineFor(t, lines, "outcome cancelled", "")
	if got, _ := os.ReadFile("color"); string(got) != "blue\n" {
		t.Errorf("file %q", got)
	}
}

func TestFailedEditThatLeftTheFileUnchangedHasNoEffect(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "color", "red\n")
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("",
				callBlock("stale", "edit", `{"path":"color","revision":"fabricated","old":"red","new":"blue"}`),
				callBlock("exists", "write", `{"path":"color","content":"green"}`))
		}
		return answer("gave up", "")
	})
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "5s", "change color"}, &out, &diag); code != 0 {
		t.Fatalf("status %d stderr %q", code, diag.String())
	}
	lines := workLines(t, dir, home, field(t, diag.String(), "run="))
	wantParts(t, lineFor(t, lines, "operation ", `call="stale"`), "outcome=error effect=none")
	wantParts(t, lineFor(t, lines, "operation ", `call="exists"`), "outcome=error effect=none")
}

func TestStoreFailureBeforeAcceptanceSendsNothing(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, "keep", "same")
	home := filepath.Join(t.TempDir(), "file")
	writeFile(t, home, "not a directory")
	t.Setenv("CALLOSUM_HOME", home)
	p := newScripted(t, func(int, wire.Request) string {
		t.Error("request sent without a store")
		return answer("no", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "5s", "write something"}, &out, &diag); code == 0 || out.Len() != 0 {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "keep" || len(p.requests()) != 0 {
		t.Fatalf("workspace %v (%v), requests %d", entries, err, len(p.requests()))
	}
}

func TestWorkHistoryStoresNoPayloads(t *testing.T) {
	_, home := workspace(t)
	const (
		prompt  = "PROMPT-SENTINEL-1a"
		file    = "FILE-SENTINEL-2b"
		oldText = "OLD-SENTINEL-3c"
		newText = "NEW-SENTINEL-4d"
		command = "CMD-SENTINEL-5e"
		output  = "OUT-SENTINEL-6f"
		failure = "ERR-SENTINEL-7g"
	)
	writeFile(t, "secret.txt", oldText+" "+file+"\n")
	p := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls("", callBlock("r", "read", `{"path":"secret.txt"}`))
		case 1:
			args := fmt.Sprintf(`{"path":"secret.txt","revision":%q,"old":%q,"new":%q}`, revisionOf(t, lastMessage(req)), oldText, newText)
			return calls("", callBlock("e", "edit", args))
		case 2:
			return calls("", callBlock("s", "shell", fmt.Sprintf(`{"command":"printf %s%s; : %s"}`, output[:4], output[4:], command)))
		case 3:
			if !strings.Contains(lastMessage(req).Text(), output) {
				t.Errorf("shell output did not reach the model: %+v", lastMessage(req))
			}
			return answer("done", "")
		}
		return "error:" + failure
	})
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "5s", "please " + prompt}, &out, &diag); code != 0 || out.String() != "done" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	conv := field(t, diag.String(), "conversation=")
	if code := run([]string{"resume", conv, "again"}, &out, &diag); code != 1 {
		t.Fatalf("failing continuation: status %d stderr %q", code, diag.String())
	}

	var all []byte
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
			return err
		}
		b, err := os.ReadFile(path) //nolint:gosec // Reads files under the test's own temporary data directory.
		all = append(all, b...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(all, []byte(prompt)) {
		t.Fatal("prompt sentinel not found: the scan reads nothing")
	}
	for _, s := range []string{file, oldText, newText, command, output, failure} {
		if bytes.Contains(all, []byte(s)) {
			t.Errorf("data directory contains %s", s)
		}
	}
	assertPromptOnlyInTranscript(t, filepath.Join(home, "history.db"), prompt)
}

// assertPromptOnlyInTranscript checks every column of every table: the
// prompt appears in messages and nowhere else.
func assertPromptOnlyInTranscript(t *testing.T, path, prompt string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var tables []string
	rows, err := db.QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, table := range tables {
		found[table] = tableContains(t, db, table, prompt)
	}
	for table, ok := range found {
		if ok != (table == "messages") {
			t.Errorf("table %s contains prompt: %t", table, ok)
		}
	}
}

func tableContains(t *testing.T, db *sql.DB, table, s string) bool {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT * FROM "`+table+`"`) //nolint:gosec // Table names come from sqlite_master of the test's own database.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	contains := false
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			contains = contains || strings.Contains(fmt.Sprint(v), s)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return contains
}

func TestEphemeralToolRunsLeaveNoData(t *testing.T) {
	_, home := workspace(t)
	p := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return calls("", callBlock("w", "write", `{"path":"new.txt","content":"x"}`))
		case 1:
			return answer("written", "")
		}
		return "error:boom"
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--ephemeral", "--timeout", "5s", "write"}, &out, &diag); code != 0 || out.String() != "written" {
		t.Fatalf("status %d stdout %q stderr %q", code, out.String(), diag.String())
	}
	if code := run([]string{"--ephemeral", "--timeout", "5s", "fail"}, &out, &diag); code != 1 {
		t.Fatalf("failing run: status %d stderr %q", code, diag.String())
	}
	if got, err := os.ReadFile("new.txt"); err != nil || string(got) != "x" {
		t.Errorf("file %q, %v", got, err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("ephemeral runs touched the data directory: %v", err)
	}
}

// TestWorkFlagsAreRejectedOutsideWork: limit and work flags are rejected for
// commands that start no agent run (listing, inspection, history, ask,
// steer), work flags for ephemeral runs, and out-of-range values are usage
// errors that touch no data.
func TestWorkFlagsAreRejectedOutsideWork(t *testing.T) {
	home := filepath.Join(t.TempDir(), "data")
	t.Setenv("CALLOSUM_HOME", home)
	for _, args := range [][]string{
		{"--max-requests", "3", "resume", "abcd"},
		{"--max-calls", "3", "resume"},
		{"--max-calls", "3", "resume", "--context", "abcd"},
		{"--max-requests", "3", "ask", "abcd", "question"},
		{"--max-calls", "3", "steer", "abcd", "message"},
		{"--retain-context", "resume"},
		{"--request-id", "r1", "resume", "abcd"},
		{"--max-context-bytes", "10", "history", "abcd"},
		{"--retain-context", "history", "abcd"},
		{"--ephemeral", "--retain-context", "prompt"},
		{"--ephemeral", "--request-id", "r1", "prompt"},
		{"--ephemeral", "--max-context-bytes", "10", "prompt"},
		{"--max-context-bytes", "0", "prompt"},
		{"--max-context-bytes", "4194305", "prompt"},
		{"--request-id", " ", "prompt"},
		{"--request-id", "a\tb", "prompt"},
		{"--request-id", strings.Repeat("r", 257), "prompt"},
		{"--max-requests", "3", "history", "abcd"},
		{"history"},
		{"history", "--path"},
		{"history", "a", "b"},
		{"history", "--path", " "},
	} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 2 || !strings.Contains(diag.String(), "Usage:") {
			t.Errorf("%q: status %d stderr %q", args, code, diag.String())
		}
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("usage errors touched the data directory: %v", err)
	}
}

// TestHistoryShowsLegacyGrants rewrites a finished delegation tree's stored
// rows as a run recorded before ADR 0011 would have them: history then shows
// each legacy grant as history, names it on the run's operations and its
// child link, and reports the child's grant as derived from its parent's.
func TestHistoryShowsLegacyGrants(t *testing.T) {
	dir, home := workspace(t)
	writeFile(t, "notes.txt", "hello\n")
	p := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case from(req, "CHILD-LEGACY"):
			return answer("child done", "")
		case replies(req) == 0:
			return calls("", callBlock("r1", "read", `{"path":"notes.txt"}`), delegateBlock("d1", map[string]any{"brief": "CHILD-LEGACY"}))
		case hasNotice(req, ""):
			return answer("root done", "")
		}
		return answer("waiting", "")
	})
	startSessionHost(t, dir, append(p.env(), "CALLOSUM_HOME="+home))
	_, diag, code := runChild(t, dir, append(p.env(), "CALLOSUM_HOME="+home), rootTask)
	if code != 0 {
		t.Fatalf("root: status %d:\n%s", code, diag)
	}
	rootRun, childRun := field(t, diag, "run="), field(t, diag, "delegation child=")
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	legacy := func(run, mode, granter string) string {
		t.Helper()
		var id string
		if scanErr := db.QueryRowContext(t.Context(), `SELECT id FROM grants WHERE run_id = ?`, run).Scan(&id); scanErr != nil {
			t.Fatal(scanErr)
		}
		if _, execErr := db.ExecContext(t.Context(), `UPDATE grants SET mode = ?, scope = 'workspace', bounded = 1, granter = ? WHERE id = ?`, mode, granter, id); execErr != nil {
			t.Fatal(execErr)
		}
		return id
	}
	rootGrant := legacy(rootRun, "allow_write", "alice")
	childGrant := legacy(childRun, "read_only", "run:"+rootRun)
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}

	lines := workLines(t, dir, home, rootRun)
	wantParts(t, lines[0], "tools=agent delegated_by=none")
	if want := fmt.Sprintf(`legacy_grant %s mode=allow_write scope=workspace root=%q bounded=true granter="alice" via=cli_flag duration=run`, rootGrant, root); lines[1] != want {
		t.Errorf("legacy grant line\n%s\nwant\n%s", lines[1], want)
	}
	wantParts(t, lineFor(t, lines, "operation ", `call="r1"`), "tool=read decision=allowed legacy_grant="+rootGrant+" outcome=ok effect=none")
	wantParts(t, lineFor(t, lines, "delegation child=", childRun), "depth=1 legacy_grant=read_only allow_delegation=false")
	child := workLines(t, dir, home, childRun)
	wantParts(t, child[0], "tools=agent", "delegated_by="+rootRun)
	wantParts(t, child[1], "legacy_grant "+childGrant+" mode=read_only", `granter="run:`+rootRun+`" via=delegation duration=run derived_from=`+rootGrant)
}
