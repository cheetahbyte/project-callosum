package history

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// nestedIntent records the intent of a read a code script made under
// parent and returns its ID.
func nestedIntent(t *testing.T, p *Pending, req, parent, callID, decision string, pos int) string {
	t.Helper()
	id := randomID()
	must(t, p.BeginOperation(context.Background(), Intent{
		ID: id, Parent: parent, RequestID: req, CallID: callID, Tool: "read", Decision: decision, Position: pos, ArgsSHA256: strings.Repeat("a", 64),
	}))
	return id
}

func TestNestedOperationsAreRecordedUnderTheirCodeOperation(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	p := retain(t, s, "", "count", true)
	r1 := reply(t, p, 1, ReplyRecord{Text: "", Calls: []ReplyCall{
		call(0, "call_code", "code", `{"script":"..."}`), call(1, "call_b", "read", `{"path":"b"}`),
	}})
	code := intent(t, p, r1, "call_code", "code", "allowed", 0)
	n0 := nestedIntent(t, p, r1, code, "code/x/0", "allowed", 0)
	settle(t, p, n0, ok("NESTED FILE CONTENT"))
	// A nested call never stands for a call of the reply, whatever its ID.
	n1 := nestedIntent(t, p, r1, code, "call_b", "rejected", 1)
	settle(t, p, n1, Settlement{Outcome: "rejected", Effect: "none", Result: &Result{Content: "rejected", IsError: true}})
	settle(t, p, code, ok("2 files"))
	reply(t, p, 2, ReplyRecord{Text: "done"})
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)

	rec := inspect(t, s, p.RunID)
	var got []string
	for _, e := range rec.Entries {
		if o := e.Operation; o != nil {
			parent := "-"
			if o.Parent != "" {
				parent = map[string]string{code: "code"}[o.Parent]
			}
			got = append(got, o.Tool+" "+o.Decision+" "+o.Outcome+" parent="+parent)
		}
	}
	// Entries are in sequence order: the code intent precedes its nested calls.
	want := "code allowed ok parent=-|read allowed ok parent=code|read rejected rejected parent=code"
	if strings.Join(got, "|") != want {
		t.Fatalf("operations = %v", got)
	}
	if states(rec.Calls) != "0:call_code=confirmed 1:call_b=not_started" || rec.Calls[0].OperationID != code || rec.Calls[1].OperationID != "" {
		t.Fatalf("calls = %+v", rec.Calls)
	}
	if rec.Calls[0].Result == nil || rec.Calls[0].Result.Content != "2 files" {
		t.Fatalf("code result = %+v", rec.Calls[0].Result)
	}
	// A retained run keeps what the model was sent, and it was never sent
	// a nested result.
	if dump := dumpTables(t, dir, "context_results"); strings.Contains(dump, "NESTED FILE CONTENT") || !strings.Contains(dump, "2 files") {
		t.Fatalf("context_results:\n%s", dump)
	}
	// The next run of the conversation rebuilds its context from the reply.
	next := begin(t, s, p.ID, "next", true)
	if len(next.Prior) != 1 || len(next.Prior[0].Replies) != 2 || states(next.Prior[0].Replies[0].Calls) != "0:call_code=confirmed 1:call_b=not_started" {
		t.Fatalf("prior = %+v", next.Prior)
	}
}

func TestNestedIntentNeedsAnOpenCodeOperationOfItsRequest(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	p := begin(t, s, "", "count", true)
	r1 := reply(t, p, 1, ReplyRecord{Calls: []ReplyCall{call(0, "a", "code", `{}`), call(1, "b", "read", `{}`), call(2, "c", "code", `{}`)}})
	open1 := intent(t, p, r1, "a", "code", "allowed", 0)
	nested := nestedIntent(t, p, r1, open1, "n", "allowed", 0)
	read := intent(t, p, r1, "b", "read", "allowed", 1)
	settled := intent(t, p, r1, "c", "code", "allowed", 2)
	settle(t, p, settled, ok(""))
	r2 := reply(t, p, 2, ReplyRecord{Calls: []ReplyCall{call(0, "d", "read", `{}`)}})

	for name, in := range map[string]Intent{
		"unknown parent":            {Parent: randomID(), RequestID: r1},
		"malformed parent":          {Parent: "nope", RequestID: r1},
		"parent that is not code":   {Parent: read, RequestID: r1},
		"nested parent":             {Parent: nested, RequestID: r1},
		"settled parent":            {Parent: settled, RequestID: r1},
		"parent of another request": {Parent: open1, RequestID: r2},
	} {
		in.ID, in.CallID, in.Tool, in.Decision = randomID(), "x", "read", "allowed"
		if err := p.BeginOperation(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if n := len(inspect(t, s, p.RunID).Entries); n != 6 { // 2 requests, 4 operations
		t.Fatalf("entries = %d", n)
	}
}

// An interrupted script leaves its code call, not its nested calls, as the
// call whose effect is unknown.
func TestInterruptedScriptIsOneUnknownCall(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	p := begin(t, s, "", "count", true)
	r1 := reply(t, p, 1, ReplyRecord{Calls: []ReplyCall{call(0, "a", "code", `{}`)}})
	code := intent(t, p, r1, "a", "code", "allowed", 0)
	n0 := nestedIntent(t, p, r1, code, "n0", "allowed", 0)
	settle(t, p, n0, ok(""))
	nestedIntent(t, p, r1, code, "n1", "allowed", 1)
	closePending(t, p) // the process died here
	closeStore(t, s)

	s = open(t, dir)
	recs, errs, err := s.Recover(ctx)
	must(t, err)
	next := begin(t, s, p.ID, "next", true)
	if len(next.Unknown) != 1 || next.Unknown[0].OperationID != code {
		t.Fatalf("unknown operations = %+v", next.Unknown)
	}
	if len(errs) != 0 || len(recs) != 1 || recs[0].Unknown != 1 || recs[0].Confirmed != 0 || len(recs[0].Calls) != 1 || recs[0].Calls[0].OperationID != code {
		t.Fatalf("recoveries = %+v, errors = %+v", recs, errs)
	}
}
