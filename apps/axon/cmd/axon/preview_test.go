package main

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

func TestToolDisplayNames(t *testing.T) {
	for name, want := range map[string]string{
		"bash": "Bash", "read": "Read", "write": "Write", "edit": "Update", "grep": "Search",
		"find": "Find", "ls": "List", "fetch_content": "Fetch", "web_search": "Web Search",
		"task_stop": "Stop",
		"Agent":     "Agent", "ask_user_question": "Question", "codemode": "Script",
		"context_recall": "Recall", "mcp": "MCP", "mcp__github__create_issue": "github:create_issue",
		"multi_grep": "multi_grep", "mcp__broken": "mcp__broken", "mcp____x": "mcp____x",
	} {
		if got := toolDisplayName(name); got != want {
			t.Errorf("toolDisplayName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestScriptArgumentSkipsComments(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"code": "# @options: {\"timeout_ms\": 500}\n\n  # note\nr = tools.read({\"path\": \"a\"})  # trailing\n"})
	if got := mainArgument("codemode", args); got != `r = tools.read({"path": "a"})  # trailing` {
		t.Errorf("got %q", got)
	}
}

func TestToolHeader(t *testing.T) {
	got := plain([]string{toolHeader(callOK, "bash", "git status", 40, "")})[0]
	if got != "⏺ Bash(git status)" {
		t.Errorf("got %q", got)
	}
	if got := plain([]string{toolHeader(callRunning, "ls", "", 40, "")})[0]; got != "⏺ List" {
		t.Errorf("no argument, no parentheses: %q", got)
	}
	h := toolHeader(callOK, "edit", "a.go", 40, "(3.0s)")
	if plain([]string{h})[0] != "⏺ Update(a.go) (3.0s)" || !strings.Contains(h, tui.StyleDim+"(3.0s)") {
		t.Errorf("suffix dim after the header: %q", h)
	}
	if !strings.HasPrefix(toolHeader(callOK, "bash", "x", 40, ""), styleGreen+"⏺") ||
		!strings.HasPrefix(toolHeader(callFailed, "bash", "x", 40, ""), tui.StyleError+"⏺") ||
		!strings.HasPrefix(toolHeader(callRunning, "bash", "x", 40, ""), tui.StyleDim+"⏺") {
		t.Error("bullet color follows the state")
	}
	if !strings.Contains(toolHeader(callOK, "bash", "x", 40, ""), tui.StyleBold+"Bash"+tui.StyleReset) {
		t.Error("the name is bold")
	}
	for w := 1; w <= 200; w++ {
		for _, arg := range []string{"", "git status", strings.Repeat("日本語", 40)} {
			for _, suffix := range []string{"", "(34s)"} {
				if got := tui.TextWidth(toolHeader(callOK, "web_search", arg, w, suffix)); got > w {
					t.Fatalf("width %d arg %q: header is %d cells", w, arg, got)
				}
			}
		}
	}
}

func TestGutterRows(t *testing.T) {
	rows := gutterRows([]string{"one", "日本語", "three"}, 30, "")
	got := plain(rows)
	want := []string{"  └  one", "     日本語", "     three"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
	got = plain(gutterRows([]string{"ok"}, 30, "(34s)"))
	if got[0] != "  └  ok (34s)" {
		t.Errorf("duration after the first row: %q", got)
	}
	for w := 1; w <= 200; w++ {
		for _, suffix := range []string{"", "(2m 03s)"} {
			for _, r := range gutterRows([]string{strings.Repeat("日本語 text ", 30), "x", strings.Repeat("日", 99)}, w, suffix) {
				if got := tui.TextWidth(r); got > max(w, len(gutterFirst)+1) {
					t.Fatalf("width %d: row of %d cells: %q", w, got, r)
				}
			}
		}
	}
}

func rows(name, args string, r callResult) []string {
	_, got := view(name, args, r, 0)
	return got
}

func view(name, args string, r callResult, elapsed time.Duration) (string, []string) {
	suffix, rows := callView(name, json.RawMessage(args), r, elapsed)
	return suffix, plain(rows)
}

// A finished call shows a summary after its header instead of its result,
// except for errors and edit diffs.
func TestCallViewSummaries(t *testing.T) {
	for _, c := range []struct {
		name, args string
		r          callResult
		elapsed    time.Duration
		suffix     string
		rows       []string
	}{
		{"read", `{"path":"a.go"}`, callResult{text: "a\nb\nc"}, 0, "· 3 lines", nil},
		{"read", `{"path":"a.go"}`, callResult{text: "a"}, 0, "· 1 line", nil},
		{"read", `{"path":"a.go"}`, callResult{text: "a\nb\n\n[5 more lines in file. Use offset=3 to continue.]"}, 0, "· 2 lines", nil},
		{"read", `{"path":"a.go"}`, callResult{text: "Read image file [image/png]", image: true}, 0, "· image", nil},
		{"write", `{"path":"a.go","content":"a\nb\n"}`, callResult{text: "Successfully wrote to a.go"}, 0, "· 2 lines", nil},
		{"bash", `{"command":"true"}`, callResult{}, 0, "· no output", nil},
		{"bash", `{"command":"ls"}`, callResult{text: "x\ny\n"}, 0, "· 2 lines", nil},
		{"bash", `{"command":"sleep 3"}`, callResult{text: "x"}, 3 * time.Second, "· 3.0s · 1 line", nil},
		{"Agent", `{}`, callResult{text: "# Result\n\nFound **two** files.\n"}, 0, "· 3 lines", nil},
		{"bash", `{"command":"false"}`, callResult{text: "boom", isError: true}, 0, "", []string{"boom"}},
		{"read", `{"path":"a.go"}`, callResult{text: "Cannot read file", isError: true}, 0, "", []string{"Cannot read file"}},
		{"edit", `{"path":"a.go","edits":[{"oldText":"a","newText":"b"}]}`, callResult{text: "Could not edit", isError: true}, 0, "", []string{"Could not edit"}},
	} {
		suffix, rows := view(c.name, c.args, c.r, c.elapsed)
		if suffix != c.suffix || strings.Join(rows, "|") != strings.Join(c.rows, "|") {
			t.Errorf("%s %s: got %q %q, want %q %q", c.name, c.args, suffix, rows, c.suffix, c.rows)
		}
	}
}

func TestCallViewKeepsEditDiffs(t *testing.T) {
	suffix, rows := view("edit", `{"path":"a.go","edits":[{"oldText":"a","newText":"b"}]}`, callResult{text: "ok"}, 0)
	if suffix != "" || len(rows) == 0 || !strings.HasPrefix(rows[0], "Updated a.go") {
		t.Errorf("got %q %q", suffix, rows)
	}
}

func TestCallViewErrorsAreRedAndCut(t *testing.T) {
	_, r := callView("bash", nil, callResult{text: "1\n2\n3\n4\n5\n6\n7\n8", isError: true}, 0)
	if !strings.HasPrefix(r[0], tui.StyleError) {
		t.Errorf("error rows are red: %q", r)
	}
	if got := plain(r); len(got) != previewLines+1 || got[previewLines] != "… +3 lines" {
		t.Errorf("got %q", got)
	}
}

func TestToolHeaderMakesRoomForTheSummary(t *testing.T) {
	h := plain([]string{toolHeader(callOK, "bash", strings.Repeat("x", 200), 60, "· 3 lines")})[0]
	if !strings.HasSuffix(h, "· 3 lines") || tui.TextWidth(h) > 60 {
		t.Errorf("header %q", h)
	}
}

func edits(pairs ...string) []textEdit {
	var es []textEdit
	for i := 0; i+1 < len(pairs); i += 2 {
		es = append(es, textEdit{OldText: pairs[i], NewText: pairs[i+1]})
	}
	return es
}

func TestDiffRows(t *testing.T) {
	for _, c := range []struct {
		name       string
		edits      []textEdit
		want       []string
		adds, rems int
	}{
		{"replace", edits("a", "b"), []string{"- a", "+ b"}, 1, 1},
		{"context kept to one line", edits("x\ny\nold\nz\nw", "x\ny\nnew1\nnew2\nz\nw"), []string{"  y", "- old", "+ new1", "+ new2", "  z"}, 2, 1},
		{"pure removal", edits("a\nb\n", ""), []string{"- a", "- b"}, 0, 2},
		{"pure addition", edits("", "a\nb"), []string{"+ a", "+ b"}, 2, 0},
		{"two edits", edits("a", "b", "c\nd", "e"), []string{"- a", "+ b", "⋯", "- c", "- d", "+ e"}, 2, 3},
		{"both end in a newline", edits("a\n", "b\n"), []string{"- a", "+ b"}, 1, 1},
		{"newline added at the end", edits("a", "a\n"), []string{"  a", "+ "}, 1, 0},
		{"newline removed at the end", edits("a\n", "a"), []string{"  a", "- "}, 0, 1},
		{"unchanged", edits("a", "a"), []string{"  a"}, 0, 0},
	} {
		rows, adds, rems := diffRows(c.edits)
		if got := plain(rows); strings.Join(got, "|") != strings.Join(c.want, "|") || adds != c.adds || rems != c.rems {
			t.Errorf("%s: got %q +%d -%d, want %q +%d -%d", c.name, got, adds, rems, c.want, c.adds, c.rems)
		}
	}
	rows, _, _ := diffRows(edits("a", "b"))
	if !strings.HasPrefix(rows[0], tui.StyleError+"- ") || !strings.HasPrefix(rows[1], styleGreen+"+ ") {
		t.Errorf("removed lines are red, added green: %q", rows)
	}
}

func TestEditRowsSummaryAndCut(t *testing.T) {
	args := `{"path":"internal/tui/frame.go","edits":[{"oldText":"a","newText":"b\nc"}]}`
	got := rows("edit", args, callResult{text: "Successfully replaced 1 block(s) in internal/tui/frame.go."})
	want := []string{"Updated internal/tui/frame.go with 2 additions and 1 removal", "- a", "+ b", "+ c"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
	var long strings.Builder
	for i := 0; i < 30; i++ {
		long.WriteString("line\n")
	}
	enc, _ := json.Marshal(map[string]any{"path": "a", "edits": []textEdit{{OldText: long.String() + "x", NewText: "y"}}})
	got = rows("edit", string(enc), callResult{})
	if len(got) != 1+maxDiffRows+1 || got[len(got)-1] != "… +12 lines" || got[0] != "Updated a with 1 addition and 31 removals" {
		t.Errorf("a long diff is cut: %d rows, first %q, last %q", len(got), got[0], got[len(got)-1])
	}
	if suffix, got := view("edit", `{"path":"a"}`, callResult{text: "ok"}, 0); suffix != "· 1 line" || len(got) != 0 {
		t.Errorf("without edits a summary shows: %q %q", suffix, got)
	}
}

func TestResultInput(t *testing.T) {
	long := "go build -o /tmp/axon ./cmd/axon && python3 - <<'E'\nprint(1)\nE"
	for _, c := range []struct{ name, args, want string }{
		{"bash", `{"command":"ls -la"}`, ""},
		{"read", `{"path":"` + strings.Repeat("a", 80) + `"}`, ""},
		{"bash", `{"command":` + strconv.Quote(long) + `}`, "$ " + long + "\n\n───\n\n"},
		{"codemode", `{"code":"a = 1\ntext(a)"}`, "a = 1\ntext(a)\n\n───\n\n"},
	} {
		if got := resultInput(c.name, json.RawMessage(c.args)); got != c.want {
			t.Errorf("resultInput(%s, %s) = %q, want %q", c.name, c.args, got, c.want)
		}
	}
}

func TestQuestionRowsShowAnswersAndNotes(t *testing.T) {
	args := json.RawMessage(`{"questions":[{"question":"Which fruit?","header":"Fruit"},{"question":"Toppings?","header":"Top"}]}`)
	result := `{"cancelled":false,"answers":[` +
		`{"questionIndex":0,"question":"Which fruit?","kind":"option","selected":["apple"],"notes":{"apple":"Pink Lady"}},` +
		`{"questionIndex":1,"question":"Toppings?","kind":"custom","selected":[],"text":"none"}],` +
		`"additionalContext":{"question":"Anything else?","text":"no"}}`
	rows, ok := questionRows(args, result, 60)
	want := []string{
		"? Which fruit? · Fruit", "  └  apple (note: Pink Lady)",
		"? Toppings? · Top", "  └  none",
		"? Anything else? · Notes", "  └  no",
	}
	if got := plain(rows); !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q %v", got, ok)
	}
	if !strings.HasPrefix(rows[0], tui.StyleWarn+tui.StyleBold+"?") {
		t.Errorf("? is not yellow: %q", rows[0])
	}
	if !strings.Contains(rows[1], "apple"+tui.StyleDim+" (note: Pink Lady)"+tui.StyleReset) {
		t.Errorf("note suffix is not dimmed separately from the answer: %q", rows[1])
	}
}

func TestQuestionRowsDismissedAndInvalid(t *testing.T) {
	args := json.RawMessage(`{"questions":[{"question":"Which fruit?","header":"Fruit"}]}`)
	rows, ok := questionRows(args, `{"cancelled":true,"answers":[]}`, 60)
	if got := plain(rows); !ok || !reflect.DeepEqual(got, []string{"? Which fruit? · Fruit", "  └  Dismissed"}) {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := questionRows(args, "Operation aborted", 60); ok {
		t.Fatal("a non-JSON result made question rows")
	}
}

func TestQuestionRowsWrapOptionNotes(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	args := json.RawMessage(`{"questions":[{"question":"Which fruit?","header":"Fruit"}]}`)
	for _, note := range []string{
		"sweet crisp and fresh with a long finish",
		"日本語の長いメモ日本語の長いメモ日本語の長いメモ",
		"first line\nsecond line",
	} {
		result, err := json.Marshal(map[string]any{"answers": []any{map[string]any{
			"questionIndex": 0, "question": "Which fruit?", "selected": []string{"apple", "pear"},
			"notes": map[string]string{"apple": note},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		for _, width := range []int{24, 40, 80} {
			rows, ok := questionRows(args, string(result), width)
			if !ok {
				t.Fatal("answer not rendered")
			}
			var content strings.Builder
			for i, row := range plain(rows)[1:] {
				if tui.TextWidth(row) > width {
					t.Fatalf("width %d: overflowing row %q", width, row)
				}
				prefix := "     "
				if i == 0 {
					prefix = "  └  "
				}
				if !strings.HasPrefix(row, prefix) {
					t.Fatalf("misaligned answer row %q", row)
				}
				content.WriteString(strings.TrimPrefix(row, prefix))
			}
			compact := func(s string) string { return strings.Join(strings.Fields(s), "") }
			if got, want := compact(content.String()), compact("apple (note: "+note+")pear"); got != want {
				t.Fatalf("width %d: got %q, want %q", width, got, want)
			}
		}
	}
}
