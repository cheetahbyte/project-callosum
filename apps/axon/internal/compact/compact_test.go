package compact

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
)

func text(role core.Role, s string) core.Message {
	return core.Message{Role: role, Blocks: []core.Block{{Type: core.BlockText, Text: s}}}
}

func user(chars int) core.Message { return text(core.RoleUser, strings.Repeat("u", chars)) }

func result(chars int) core.Message {
	m := text(core.RoleTool, strings.Repeat("r", chars))
	m.CallID, m.ToolName = "c", "t"
	return m
}

func callMsg(name, args string) core.Message {
	return core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "c", Name: name, Args: json.RawMessage(args)}}}
}

func withUsage(m core.Message, total int) core.Message {
	m.Usage = &core.Usage{Input: total - 10, Output: 10}
	return m
}

func TestEstimate(t *testing.T) {
	if got := EstimateMessage(user(400)); got != 100 {
		t.Errorf("400 characters = %d tokens, want 100", got)
	}
	if got := EstimateMessage(user(401)); got != 101 {
		t.Errorf("401 characters = %d tokens, want 101", got)
	}
	if got := EstimateMessage(callMsg("echo", `{"text":"abcd"}`)); got != 5 {
		t.Errorf("echo call = %d tokens, want ceil(19/4) = 5", got)
	}
	img := core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockImage, MIME: "image/png", Blob: "x"}}}
	if got := EstimateMessage(img); got != 1200 {
		t.Errorf("image = %d tokens, want 1200", got)
	}
	thinking := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockThinking, Text: strings.Repeat("t", 40)}, {Type: core.BlockText, Text: strings.Repeat("a", 40)}}}
	if got := EstimateMessage(thinking); got != 20 {
		t.Errorf("thinking and text = %d tokens, want 20", got)
	}
	if got := EstimateMessage(text(core.RoleUser, strings.Repeat("é", 8))); got != 2 {
		t.Errorf("8 two-byte characters = %d tokens, want 2", got)
	}

}

func isTool(m core.Message) bool { return m.Role == core.RoleTool }

func TestCompactCutNeverSplitsCallAndResult(t *testing.T) {
	// Every message is 100 tokens: user, assistant(call), result, result,
	// assistant(call), result, user, assistant.
	call := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "c", Name: "t", Args: json.RawMessage(strings.Repeat(" ", 399))}}}
	msgs := []core.Message{user(400), call, result(400), result(400), call, result(400), user(400), text(core.RoleAssistant, strings.Repeat("a", 400))}
	for i, m := range msgs {
		if got := EstimateMessage(m); got != 100 {
			t.Fatalf("message %d is %d tokens, want 100", i, got)
		}
	}
	// The cut for the budget reached at index i: the first valid point at or after i.
	want := []int{0, 1, 4, 4, 4, 6, 6, 7}
	for reach := range msgs {
		cut := CutPoint(msgs, 0, (len(msgs)-reach)*100)
		if cut != want[reach] {
			t.Errorf("budget reached at %d: cut %d, want %d", reach, cut, want[reach])
		}
		if isTool(msgs[cut]) {
			t.Errorf("budget reached at %d: cut %d is a tool result", reach, cut)
		}
	}
}

func TestCompactCutFallsBackToAssistant(t *testing.T) {
	msgs := []core.Message{user(40), callMsg("t", `{}`), callMsg("t", `{}`), result(20000)}
	if got := CutPoint(msgs, 0, 600); got != 2 {
		t.Errorf("cut = %d, want 2, the assistant message before the trailing result", got)
	}
	summary := text(core.RoleUser, "summary")
	msgs = []core.Message{summary, callMsg("t", `{}`), result(20000)}
	if got := CutPoint(msgs, 1, 600); got != 1 {
		t.Errorf("cut = %d, want start 1: nothing to compact", got)
	}
}

func TestCompactCutKeepsRecentTokens(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	sizes := []int{1200, 80, 2000, 400, 40, 3600, 120, 800, 1600, 200, 60, 2400}
	var msgs []core.Message
	for i, n := range sizes {
		switch i % 3 {
		case 0:
			msgs = append(msgs, user(n))
		case 1:
			m := callMsg("t", `{}`)
			m.Blocks = append(m.Blocks, core.Block{Type: core.BlockText, Text: strings.Repeat("a", n)})
			msgs = append(msgs, m)
		default:
			msgs = append(msgs, result(n))
		}
	}
	total := 0
	for _, m := range msgs {
		total += EstimateMessage(m)
	}
	for keep := 10; keep <= total; keep += 37 {
		cut := CutPoint(msgs, 0, keep)
		sum, reached := 0, -1
		for i := len(msgs) - 1; i >= 0; i-- {
			sum += EstimateMessage(msgs[i])
			if sum >= keep {
				reached = i
				break
			}
		}
		want := reached
		for want < len(msgs) && isTool(msgs[want]) {
			want++
		}
		if want == len(msgs) {
			want = reached - 1
			for isTool(msgs[want]) {
				want--
			}
		}
		if cut != want {
			t.Fatalf("keep %d: cut %d, want %d (budget reached at %d)", keep, cut, want, reached)
		}
		if !isTool(msgs[reached]) {
			kept := 0
			for _, m := range msgs[cut:] {
				kept += EstimateMessage(m)
			}
			if kept < keep {
				t.Fatalf("keep %d: kept only %d tokens", keep, kept)
			}
		}
	}
	if got := CutPoint(msgs, 0, total+1); got != 0 {
		t.Errorf("conversation smaller than keepRecent: cut = %d, want 0", got)
	}
	if got := CutPoint(msgs, 3, total+1); got != 3 {
		t.Errorf("conversation smaller than keepRecent after start: cut = %d, want 3", got)
	}
}

func TestSelectCollapse(t *testing.T) {
	msgs := []core.Message{user(10)}
	var big []int
	for r := 0; r < 5; r++ {
		msgs = append(msgs, callMsg("t", `{}`))
		big = append(big, len(msgs))
		msgs = append(msgs, result(3*1024), result(1024))
	}
	none := func(int) bool { return false }
	if got := SelectCollapse(msgs, none, 0, 4, 2048); !slices.Equal(got, big[:1]) {
		t.Errorf("SelectCollapse = %v, want %v", got, big[:1])
	}
	if got := SelectCollapse(msgs, none, 0, 2, 2048); !slices.Equal(got, big[:3]) {
		t.Errorf("keepTurns 2: %v, want %v", got, big[:3])
	}
	if got := SelectCollapse(msgs, func(i int) bool { return i == big[0] }, 0, 2, 2048); !slices.Equal(got, big[1:3]) {
		t.Errorf("already collapsed: %v, want %v", got, big[1:3])
	}
	if got := SelectCollapse(msgs, none, big[1], 2, 2048); !slices.Equal(got, big[1:3]) {
		t.Errorf("start: %v, want %v", got, big[1:3])
	}
	if got := SelectCollapse(msgs, none, 0, 5, 2048); len(got) != 0 {
		t.Errorf("only five replies: %v, want none", got)
	}
	if got := SelectCollapse(msgs, none, 0, 4, 3*1024); len(got) != 0 {
		t.Errorf("a result of exactly minBytes is not larger: %v", got)
	}
	img := core.Message{Role: core.RoleTool, CallID: "c", ToolName: "read", Blocks: []core.Block{{Type: core.BlockImage, MIME: "image/png", Blob: "x"}}}
	withImage := append([]core.Message{user(10), callMsg("t", `{}`), img}, msgs[1:]...)
	if got := SelectCollapse(withImage, none, 0, 5, 4096); !slices.Equal(got, []int{2}) {
		t.Errorf("image result: %v, want [2]", got)
	}
}

func TestSerialize(t *testing.T) {
	asst := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
		{Type: core.BlockThinking, Text: "secret thoughts"},
		{Type: core.BlockText, Text: "Let me look."},
		{Type: core.BlockToolCall, CallID: "1", Name: "read", Args: json.RawMessage(`{"path":"a.go"}`)},
		{Type: core.BlockToolCall, CallID: "2", Name: "bash", Args: json.RawMessage(`{"command":"ls"}`)},
	}}
	long := strings.Repeat("0123456789", 250)
	msgs := []core.Message{text(core.RoleUser, "Fix the bug."), asst, text(core.RoleTool, long)}
	want := "[User]: Fix the bug.\n\n[Assistant]: Let me look.\n\n[Assistant tool calls]: read(path=\"a.go\"); bash(command=\"ls\")\n\n[Tool result]: " +
		long[:2000] + "\n\n[... 500 more characters truncated]"
	if got := Serialize(msgs); got != want {
		t.Errorf("Serialize =\n%q\nwant\n%q", got, want)
	}

	order := callMsg("edit", `{"path": "b.go", "edits": [{"oldText":"a","newText":"b"}], "n": 2}`)
	empty := text(core.RoleTool, "")
	if got := Serialize([]core.Message{order, empty, text(core.RoleUser, "")}); got != `[Assistant tool calls]: edit(path="b.go", edits=[{"oldText":"a","newText":"b"}], n=2)` {
		t.Errorf("key order and empty messages: %q", got)
	}
}

func TestFileLists(t *testing.T) {
	msgs := []core.Message{
		callMsg("read", `{"path":"a"}`),
		callMsg("read", `{"path":"b"}`),
		callMsg("write", `{"path":"b","content":"x"}`),
		callMsg("edit", `{"path":"c","edits":[]}`),
		callMsg("bash", `{"path":"d"}`),
		callMsg("read", `{"offset":3}`),
	}
	read, modified := FileLists(msgs, []string{"z"}, []string{"y"})
	if !slices.Equal(read, []string{"a", "z"}) || !slices.Equal(modified, []string{"b", "c", "y"}) {
		t.Errorf("read %v, modified %v", read, modified)
	}
	read, modified = FileLists(nil, nil, nil)
	if len(read) != 0 || len(modified) != 0 {
		t.Errorf("no operations: %v %v", read, modified)
	}
	if got := fileSections([]string{"a"}, []string{"b", "c"}); got != "\n\n<read-files>\na\n</read-files>\n\n<modified-files>\nb\nc\n</modified-files>" {
		t.Errorf("fileSections = %q", got)
	}
	if got := fileSections(nil, []string{"b"}); got != "\n\n<modified-files>\nb\n</modified-files>" {
		t.Errorf("fileSections without reads = %q", got)
	}
	if fileSections(nil, nil) != "" {
		t.Error("fileSections of nothing is not empty")
	}
}

func TestPromptsAreVerbatim(t *testing.T) {
	for name, p := range map[string]string{"SystemPrompt": SystemPrompt, "SummarizationPrompt": SummarizationPrompt, "UpdateSummarizationPrompt": UpdateSummarizationPrompt} {
		if strings.Contains(p, "\r") || strings.TrimSpace(p) != p {
			t.Errorf("%s has stray whitespace", name)
		}
	}
	if !strings.HasPrefix(SystemPrompt, "You are a context summarization assistant.") ||
		!strings.HasPrefix(UpdateSummarizationPrompt, "The messages above are NEW conversation messages") ||
		!strings.HasSuffix(SummarizationPrompt, "Preserve exact file paths, function names, and error messages.") {
		t.Error("prompts do not match Pi's")
	}
}

func TestKeepRecent(t *testing.T) {
	def := config.ContextSettings{}.WithDefaults()
	for _, c := range []struct{ window, want int }{
		{200000, 20000},
		{66384, 20000},
		{40000, 9446},
		{16384, 0},
		{8000, 0},
	} {
		if got := KeepRecent(def, c.window); got != c.want {
			t.Errorf("KeepRecent(defaults, %d) = %d, want %d", c.window, got, c.want)
		}
	}
	small := config.ContextSettings{KeepRecentTokens: 600, ReserveTokens: 1000}
	if got := KeepRecent(small, 6000); got != 600 {
		t.Errorf("KeepRecent(600 of 6000 - 1000) = %d, want the setting", got)
	}
}

func TestSerializeErrorsArgTruncationAndBudget(t *testing.T) {
	bigArg := strings.Repeat("x", 1500)
	asst := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
		{Type: core.BlockToolCall, CallID: "c1", Name: "write", Args: json.RawMessage(`{"path":"a.go","content":"` + bigArg + `"}`)},
	}}
	toolErr := core.Message{Role: core.RoleTool, CallID: "c1", ToolName: "write", IsError: true, Blocks: []core.Block{{Type: core.BlockText, Text: "permission denied"}}}
	got := Serialize([]core.Message{asst, toolErr})
	if !strings.Contains(got, "[Tool error]: permission denied") {
		t.Errorf("missing [Tool error] marker: %q", got)
	}
	if !strings.Contains(got, "more characters truncated") {
		t.Errorf("oversized tool arg not truncated: %q", got)
	}

	// FileLists skips failed tool calls.
	read, mod := FileLists([]core.Message{asst, toolErr}, nil, nil)
	if len(read) != 0 || len(mod) != 0 {
		t.Errorf("failed write should not appear in FileLists: read=%v mod=%v", read, mod)
	}

	// SerializeBudgeted drops oldest parts when over maxChars.
	msgs := []core.Message{user(300), user(300), text(core.RoleUser, "LATEST")}
	budgeted := SerializeBudgeted(msgs, 100)
	if !strings.Contains(budgeted, "LATEST") || !strings.Contains(budgeted, "older message parts omitted") {
		t.Errorf("SerializeBudgeted = %q", budgeted)
	}
}

func TestTodoWriteTool(t *testing.T) {
	tool := todoTool{}
	res := tool.Run(t.Context(), core.ToolEnv{}, json.RawMessage(`{"todos":[{"id":"1","content":"Read code","status":"completed"},{"id":"2","content":"Fix bug","status":"in_progress"}]}`))
	if res.IsError {
		t.Fatalf("unexpected error: %v", res)
	}
	want := "Updated task list:\n- [x] (1) Read code\n- [~] (2) Fix bug"
	if res.Blocks[0].Text != want {
		t.Fatalf("got %q, want %q", res.Blocks[0].Text, want)
	}
	bad := tool.Run(t.Context(), core.ToolEnv{}, json.RawMessage(`{"todos":[{"id":"1","content":"x","status":"bogus"}]}`))
	if !bad.IsError {
		t.Fatal("expected error for invalid status")
	}
}
