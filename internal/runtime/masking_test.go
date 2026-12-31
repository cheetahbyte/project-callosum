package runtime_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// The masking policy and context_recall are tested in internal/inference
// and their storage in internal/history. These tests prove the runtime's
// part: masks reach the store with the request that sends them, later runs
// send them masked again and recall the original from the store, and the
// context view reports them, all without a command.

const (
	maskLimit  = 60000
	maskRecall = "quote one.txt again"
)

var (
	maskHandle  = regexp.MustCompile(`context_recall with handle "([0-9a-f]{32})"`)
	recallStart = regexp.MustCompile(`^\[Callosum recall: handle=[0-9a-f]{32} tool=code offset=\d+ bytes=\d+ total_bytes=\d+ (?:next_offset=(\d+)|end=true)\]\n`)
)

// lastPrompt returns the text of the last user message of req and whether
// a tool result follows it.
func lastPrompt(req wire.Request) (string, bool) {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role == "user" {
			var b strings.Builder
			for _, block := range m.Blocks {
				b.WriteString(block.Text)
			}
			return b.String(), i < len(req.Messages)-1
		}
	}
	return "", false
}

// resultOf returns the text of the tool result for callID in req.
func resultOf(req wire.Request, callID string) string {
	for _, m := range req.Messages {
		if m.Role == "tool" && m.CallID == callID && len(m.Blocks) > 0 {
			return m.Blocks[0].Text
		}
	}
	return ""
}

// maskStep reads one 20 KB file per turn ("read N.txt"), then reads the
// first, masked result back page by page.
func maskStep(_ int, req wire.Request) string {
	prompt, afterTool := lastPrompt(req)
	if name, ok := strings.CutPrefix(prompt, "read "); ok {
		if afterTool {
			return answer("read " + name)
		}
		if name == "one.txt" {
			return calls(callBlock("r-one", "code", `{"script":"print(tools.read('one.txt')['content'])"}`))
		}
		return calls(callBlock("r-"+strings.TrimSuffix(name, ".txt"), "read", `{"path":"`+name+`"}`))
	}
	if prompt != maskRecall {
		return answer("ok")
	}
	m := maskHandle.FindStringSubmatch(resultOf(req, "r-one"))
	if m == nil {
		return answer("no handle")
	}
	page := recallStart.FindStringSubmatch(lastText(req))
	switch {
	case !afterTool:
		return calls(callBlock("k0", "context_recall", `{"handle":"`+m[1]+`"}`))
	case page != nil && page[1] != "":
		return calls(callBlock("k"+page[1], "context_recall", `{"handle":"`+m[1]+`","offset":`+page[1]+`}`))
	}
	return answer("recalled")
}

// maskFiles writes one.txt, two.txt and three.txt of 20000 bytes each.
func maskFiles(t *testing.T, workspace string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{"one", "two", "three"} {
		body := strings.Repeat(strings.ToUpper(name)+"-", 20000/(len(name)+1)+1)[:20000]
		if err := os.WriteFile(filepath.Join(workspace, name+".txt"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		files[name] = body
	}
	return files
}

// contextEvents returns the context progress of a run.
func contextEvents(seen *events) []inference.ContextInfo {
	var out []inference.ContextInfo
	for _, e := range seen.of(runtime.EventProgress) {
		if e.Progress.Kind == inference.EventContext {
			out = append(out, e.Progress.Context)
		}
	}
	return out
}

// Under pressure a retained conversation masks its oldest large result
// with the request that first sends it masked, reports that as progress,
// records the mask without changing the original, and a later run sends it
// masked again and reads the original back from the store with
// context_recall. The context view counts the mask.
func TestPressureMasksRecordsAndRecallsAcrossRuns(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	files := maskFiles(t, workspace)
	gateway := newScripted(t, maskStep)
	run := func(conv, prompt string) (*events, runtime.Accepted, inference.Result) {
		t.Helper()
		var seen events
		res, err := rt.Run(deadline(t), runtime.Request{
			Prompt: prompt, Model: gateway.model(), Conversation: conv, Retain: true, MaxContextBytes: maskLimit,
		}, seen.observe)
		if err != nil || res.Outcome != inference.OutcomeCompleted {
			t.Fatalf("%s: %+v, %v", prompt, res, err)
		}
		return &seen, seen.accepted(t), res
	}

	seen, first, firstResult := run("", "read one.txt")
	if firstResult.NestedCalls != 1 || firstResult.ToolCalls != 1 {
		t.Fatalf("Code Mode accounting: %+v", firstResult)
	}
	conv := first.ConversationID
	if got := contextEvents(seen); len(got) != 0 {
		t.Fatalf("masked below the limit: %+v", got)
	}
	run(conv, "read two.txt")
	// Two earlier results and a third one exceed the limit while the third
	// turn works: the request after its read masks one.txt.
	seen, third, _ := run(conv, "read three.txt")
	turns, err := rt.Turns(t.Context(), conv)
	if err != nil || len(turns) != 3 {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
	c := turns[0].Replies[0].Calls[0]
	if c.Tool != "code" || c.Result == nil || c.Result.Content != files["one"]+"\n" {
		t.Fatalf("the stored original of one.txt changed: %+v", c)
	}
	original := c.Result.Content
	masks := contextEvents(seen)
	if len(masks) != 1 || masks[0].Masked != 1 || masks[0].MaskedBytes != len(original) || masks[0].Limit != maskLimit ||
		masks[0].ContextBytes > maskLimit*3/4 {
		t.Fatalf("context events = %+v", masks)
	}
	maskingRequest := masks[0].RequestID
	if c.MaskedBy != maskingRequest {
		t.Fatalf("one.txt masked_by %q, want %q", c.MaskedBy, maskingRequest)
	}
	if c := turns[1].Replies[0].Calls[0]; c.MaskedBy != "" {
		t.Fatalf("two.txt was masked too: %q", c.MaskedBy)
	}
	rec, err := rt.RunRecord(t.Context(), first.RunID)
	if err != nil || len(rec.Calls) != 1 || rec.Calls[0].MaskedBy != maskingRequest {
		t.Fatalf("first run record calls = %+v, %v", rec.Calls, err)
	}
	if rec, err = rt.RunRecord(t.Context(), third.RunID); err != nil || len(rec.Calls) != 1 || rec.Calls[0].MaskedBy != "" {
		t.Fatalf("third run record calls = %+v, %v", rec.Calls, err)
	}

	view, err := rt.Context(t.Context(), conv, maskLimit)
	if err != nil {
		t.Fatal(err)
	}
	if view.Limit != maskLimit || view.Masked != 1 || view.MaskedBytes != len(original) || view.Turns[0].Masked != 1 || view.Turns[1].Masked != 0 {
		t.Fatalf("context view = %+v", view)
	}

	sentBefore := len(gateway.requests())
	_, _, res := run(conv, maskRecall)
	if res.Text != "recalled" {
		t.Fatalf("recall answer = %q", res.Text)
	}
	// Recalled pages may push other results out; one.txt keeps its mask.
	if turns, err := rt.Turns(t.Context(), conv); err != nil || turns[0].Replies[0].Calls[0].MaskedBy != maskingRequest {
		t.Fatalf("one.txt lost or changed its mask: %v", err)
	}
	var recalled strings.Builder
	reqs := gateway.requests()[sentBefore:]
	for i, req := range reqs {
		if names := toolNames(req); !slices.Contains(names, "context_recall") || !slices.Contains(names, "code") {
			t.Errorf("request %d offers %v", i, toolNames(req))
		}
		if res := resultOf(req, "r-one"); !strings.HasPrefix(res, "[Callosum: this tool result was masked") || strings.Contains(res, "ONE-ONE") {
			t.Fatalf("request %d sends one.txt as %.120q", i, res)
		}
		if i == 0 {
			continue
		}
		page := lastText(req)
		head := recallStart.FindString(page)
		if head == "" {
			t.Fatalf("request %d recall page starts %.160q", i, page)
		}
		recalled.WriteString(strings.TrimPrefix(page, head))
	}
	if recalled.String() != original {
		t.Fatalf("recalled %d bytes, want the %d-byte original", recalled.Len(), len(original))
	}
	if len(reqs) != 3 { // recall offset 0, offset 16384, answer
		t.Fatalf("recall requests = %d", len(reqs))
	}
}

// A skill can push a continuation over the cap. Admission and inference
// must both account for the skill and mask the same retained result.
func TestSkillPressureMasksRetainedResult(t *testing.T) {
	h := newSkillsHost(t)
	h.gateway = newScripted(t, maskStep)
	maskFiles(t, h.workspace)
	h.put(h.workspace, "review", "REVIEW-RULE\n"+strings.Repeat("s", 6000))
	_, first := lifeComplete(t, h.rt, runtime.Request{Prompt: "read one.txt", Model: h.gateway.model(), Retain: true})

	const limit = 24500
	view, err := h.rt.Context(t.Context(), first.ConversationID, limit)
	if err != nil || view.Bytes+len("review it") > limit {
		t.Fatalf("prior context does not fit without the skill: %+v, %v", view, err)
	}
	res, seen, err := h.run(runtime.Request{Prompt: "review it", Conversation: first.ConversationID, Skills: []string{"review"}, MaxContextBytes: limit})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("review: %+v, %v", res, err)
	}
	if masks := contextEvents(seen); len(masks) != 1 || masks[0].Masked != 1 {
		t.Fatalf("context events = %+v", masks)
	}
	reqs := h.gateway.requests()
	last := reqs[len(reqs)-1]
	if !strings.Contains(last.System, "REVIEW-RULE") || !slices.Contains(toolNames(last), "context_recall") ||
		!strings.HasPrefix(resultOf(last, "r-one"), "[Callosum: this tool result was masked") {
		t.Fatal("review did not send the skill alongside the masked result and recall tool")
	}
}

// A continuation whose earlier turns cannot fit even with every eligible
// result masked is refused before anything is recorded or sent, and the
// context view says so.
func TestPressureThatMaskingCannotRelieveIsRefused(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	maskFiles(t, workspace)
	gateway := newScripted(t, maskStep)
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "read one.txt", Model: gateway.model(), Retain: true})
	sent := len(gateway.requests())

	const tiny = 150
	view, err := rt.Context(t.Context(), first.ConversationID, tiny)
	if err != nil {
		t.Fatal(err)
	}
	if view.Relief.Size <= tiny || view.Relief.Results != 1 || view.Bytes <= view.Relief.Size {
		t.Fatalf("relief = %+v of %d bytes", view.Relief, view.Bytes)
	}
	_, err = rt.Run(deadline(t), runtime.Request{
		Prompt: "go on", Model: gateway.model(), Conversation: first.ConversationID, Retain: true, MaxContextBytes: tiny,
	}, nil)
	refusal := lifeRefusal(t, err, runtime.RefusedContext)
	if refusal.Limit == nil || refusal.Limit.Limit != tiny || !strings.Contains(refusal.Limit.Error(), "even with 1 more tool results masked") {
		t.Fatalf("refusal = %+v", refusal.Limit)
	}
	if got := len(gateway.requests()); got != sent {
		t.Fatalf("requests = %d, want %d", got, sent)
	}
	if turns, err := rt.Turns(t.Context(), first.ConversationID); err != nil || len(turns) != 1 {
		t.Fatalf("turns = %d, %v", len(turns), err)
	}
}

func TestRecoverContextPressure(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	maskFiles(t, workspace)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n < 6 {
			return calls(callBlock("abcdef"[n:n+1], "read", `{"path":"one.txt"}`))
		}
		if resultOf(req, "f") == "" || resultOf(req, "a") != "" {
			return answer("wrong context")
		}
		return answer("done")
	})
	_, accepted := lifeComplete(t, rt, runtime.Request{Prompt: "read", Model: gateway.model(), MaxContextBytes: 800})
	fresh := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
	turns, err := fresh.Turns(t.Context(), accepted.ConversationID)
	if err != nil || len(turns) != 1 || turns[0].Answer != "done" || len(turns[0].Replies) != 7 {
		t.Fatalf("reloaded %d turns: %v", len(turns), err)
	}
}

func TestLargeWindowContext(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, maskStep)
	model := gateway.model()
	model.Model = "claude-opus-5-6"
	prompt := strings.Repeat("a", 264379)
	lifeComplete(t, rt, runtime.Request{Prompt: prompt, Model: model})
	if got, _ := lastPrompt(gateway.requests()[0]); got != prompt {
		t.Fatal("prompt truncated")
	}
}
