package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
	"github.com/rivo/uniseg"
)

const (
	previewLines = 5
	maxDiffRows  = 20
	gutterFirst  = "  └  "
	gutterCont   = "     "
)

// callResult is what the display of a tool result needs of the message.
type callResult struct {
	text    string
	isError bool
	image   bool
}

// toolDisplayNames are the names shown in a tool call's header.
var toolDisplayNames = map[string]string{
	"bash":              "Bash",
	"read":              "Read",
	"image":             "Image",
	"write":             "Write",
	"edit":              "Update",
	"grep":              "Search",
	"find":              "Find",
	"ls":                "List",
	"fetch_content":     "Fetch",
	"web_search":        "Web Search",
	"task_stop":         "Stop",
	"Agent":             "Agent",
	"ask_user_question": "Question",
	"codemode":          "Script",
	"context_recall":    "Recall",
	"mcp":               "MCP",
}

// toolDisplayName is the name of a tool as its call's header shows it: a
// known tool by its title, an MCP tool as server:tool, any other as it is.
func toolDisplayName(name string) string {
	if d, ok := toolDisplayNames[name]; ok {
		return d
	}
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok && server != "" && tool != "" {
			return server + ":" + tool
		}
	}
	return name
}

type callState int

const (
	callRunning callState = iota
	callOK
	callFailed
)

func toolMarker(s callState, mark string) string {
	switch s {
	case callOK:
		return styleGreen + mark + tui.StyleReset
	case callFailed:
		return tui.StyleError + mark + tui.StyleReset
	case callRunning:
		return tui.StyleDim + mark + tui.StyleReset
	}
	return tui.StyleDim + mark + tui.StyleReset
}

// toolHeader is the first row of a call: the bullet, the display name in
// bold, and the main argument in parentheses, cut to width cells. suffix is
// shown dim after it; the argument is cut to leave room for it while at
// least 12 cells of the argument remain.
func toolHeader(s callState, name, arg string, width int, suffix string) string {
	return formatToolHeader(toolMarker(s, "⏺"), tui.StyleBold, toolDisplayName(name), arg, width, suffix)
}

func quietToolHeader(s callState, name, arg string, width int, suffix string) string {
	return formatToolHeader(toolMarker(s, "▸"), tui.StyleDim, toolDisplayName(name), arg, width, suffix)
}

func formatToolHeader(marker, style, disp, arg string, width int, suffix string) string {
	row := marker + " " + tui.BodyMark + style + disp + tui.StyleReset
	if arg != "" {
		room := width - 2 - tui.TextWidth(disp) - 2
		if suffix != "" && room-1-tui.TextWidth(suffix) >= 12 {
			room -= 1 + tui.TextWidth(suffix)
		}
		row += "(" + cutWidth(arg, max(1, room)) + ")"
	}
	if suffix != "" && tui.TextWidth(row)+1+tui.TextWidth(suffix) <= width {
		row += " " + tui.StyleDim + suffix + tui.StyleReset
	}
	return tui.Truncate(row, width)
}

// gutterRows puts rows under a header: the first after the elbow, the others
// aligned under it. suffix is appended dim to the first row, which is cut to
// leave room for it.
func gutterRows(rows []string, width int, suffix string) []string {
	text := max(1, width-len(gutterFirst))
	out := make([]string, 0, len(rows))
	for i, r := range rows {
		lead := tui.StyleDim + gutterFirst + tui.StyleReset + tui.BodyMark
		if i > 0 {
			lead = gutterCont + tui.BodyMark
		}
		if i == 0 && suffix != "" {
			r = tui.Truncate(r, max(1, text-1-tui.TextWidth(suffix))) + " " + tui.StyleDim + suffix + tui.StyleReset
		}
		out = append(out, lead+tui.Truncate(r, text))
	}
	return out
}

func moreRow(n int) string { return tui.StyleDim + fmt.Sprintf("… +%d lines", n) + tui.StyleReset }

// plainRows styles the first previewLines of rows with style, then counts
// the rest.
func plainRows(rows []string, style string) []string {
	out := make([]string, 0, previewLines+1)
	for _, l := range rows[:min(len(rows), previewLines)] {
		out = append(out, style+cleanLine(l)+tui.StyleReset)
	}
	if n := len(rows) - previewLines; n > 0 {
		out = append(out, moreRow(n))
	}
	return out
}

// lineCount is the number of lines in text, a final newline not starting
// another.
func lineCount(text string) int {
	if text == "" {
		return 0
	}
	n := strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		n++
	}
	return n
}

// readLines is the number of lines of file content in a read result, without
// the note that says where to continue.
func readLines(text string) int {
	if i := strings.LastIndex(text, "\n\n["); i >= 0 && strings.HasSuffix(text, "]") && (strings.Contains(text[i:], "Use offset=") || strings.Contains(text[i:], "Use bash:")) {
		text = text[:i]
	}
	return lineCount(text)
}

type textEdit struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

// editRows is the diff of an edit call built from its arguments: the summary
// row, then the removed lines in red and the added ones in green with a
// line of context around each change, cut after maxDiffRows rows.
func editRows(args json.RawMessage) ([]string, bool) {
	var a struct {
		Path  string     `json:"path"`
		Edits []textEdit `json:"edits"`
	}
	if json.Unmarshal(args, &a) != nil || a.Path == "" || len(a.Edits) == 0 {
		return nil, false
	}
	diff, adds, rems := diffRows(a.Edits)
	rows := []string{tui.StyleDim + "Updated " + cleanLine(a.Path) + " with " + plural(adds, "addition", "additions") + " and " + plural(rems, "removal", "removals") + tui.StyleReset}
	rows = append(rows, diff[:min(len(diff), maxDiffRows)]...)
	if n := len(diff) - maxDiffRows; n > 0 {
		rows = append(rows, moreRow(n))
	}
	return rows, true
}

const diffContext = 1

// diffRows lays the edits out as diff rows and counts the added and removed
// lines. The lines the old and the new text share at their start and end
// are not changes: one of them each side is kept as context, dim.
func diffRows(edits []textEdit) (rows []string, adds, rems int) {
	for i, e := range edits {
		old, neu := diffLines(e.OldText, e.NewText)
		pre := 0
		for pre < len(old) && pre < len(neu) && old[pre] == neu[pre] {
			pre++
		}
		suf := 0
		for suf < len(old)-pre && suf < len(neu)-pre && old[len(old)-1-suf] == neu[len(neu)-1-suf] {
			suf++
		}
		if i > 0 {
			rows = append(rows, tui.StyleDim+"⋯"+tui.StyleReset)
		}
		for _, l := range old[max(0, pre-diffContext):pre] {
			rows = append(rows, diffRow(' ', l, tui.StyleDim))
		}
		for _, l := range old[pre : len(old)-suf] {
			rows = append(rows, diffRow('-', l, tui.StyleError))
			rems++
		}
		for _, l := range neu[pre : len(neu)-suf] {
			rows = append(rows, diffRow('+', l, styleGreen))
			adds++
		}
		for _, l := range old[len(old)-suf : min(len(old), len(old)-suf+diffContext)] {
			rows = append(rows, diffRow(' ', l, tui.StyleDim))
		}
	}
	return rows, adds, rems
}

func diffRow(mark rune, line, style string) string {
	return style + string(mark) + " " + cleanLine(line) + tui.StyleReset
}

// diffLines splits the two texts of an edit into lines. When both end in a
// newline, or one is empty, it is the end of the last line; otherwise a missing or extra one
// shows as an empty line.
func diffLines(old, neu string) ([]string, []string) {
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(s, "\n")
	}
	o, n := split(old), split(neu)
	if (strings.HasSuffix(old, "\n") && strings.HasSuffix(neu, "\n")) || old == "" || neu == "" {
		if strings.HasSuffix(old, "\n") {
			o = o[:len(o)-1]
		}
		if strings.HasSuffix(neu, "\n") {
			n = n[:len(n)-1]
		}
	}
	return o, n
}

// callView is what the transcript shows of a finished call: the text after
// its header, and the rows under it. A result itself is not shown, only a
// summary in the header; a click on the header opens it. An error keeps a
// preview, and an edit keeps its diff, since those are what one scans for.
// A script's wall time and a slow call's duration lead the summary.
func callView(name string, args json.RawMessage, r callResult, elapsed time.Duration) (string, []string) {
	var parts []string
	text := strings.TrimRight(r.text, "\n")
	if name == "codemode" {
		if body, wall, ok := scriptResult(text); ok {
			parts, text, elapsed = append(parts, wall), body, 0
		}
	}
	if elapsed >= slowToolThreshold {
		parts = append(parts, formatDuration(elapsed))
	}
	var rows []string
	switch {
	case r.isError:
		if text == "" {
			text = "(No output)"
		}
		rows = plainRows(previewRows(text, true), tui.StyleError)
	case name == "edit":
		if diff, ok := editRows(args); ok {
			rows = diff
			break
		}
		parts = append(parts, resultSummary(name, args, text, r.image))
	default:
		parts = append(parts, resultSummary(name, args, text, r.image))
	}
	suffix := ""
	if len(parts) > 0 {
		suffix = "· " + strings.Join(parts, " · ")
	}
	return suffix, rows
}

// resultSummary is the size of a result, for the header of its call.
func resultSummary(name string, args json.RawMessage, text string, image bool) string {
	if (name == "read" || name == "image") && image {
		return "image"
	}
	n := resultLineCount(name, args, text)
	if n < 0 {
		return "no output"
	}
	return plural(n, "line", "lines")
}

// resultLineCount returns -1 for no output, distinct from a measured zero
// lines read or written.
func resultLineCount(name string, args json.RawMessage, text string) int {
	switch name {
	case "read":
		return readLines(text)
	case "write":
		var a struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(args, &a) == nil {
			return lineCount(a.Content)
		}
	}
	if strings.TrimSpace(text) == "" {
		return -1
	}
	return lineCount(text)
}

// scriptResult reads the result text of a codemode call, as codemode.Render
// writes it: the output items without their "==> text i/n <==" labels, then
// the console lines, then the script error. ok is false for any other text.
func scriptResult(text string) (body, wall string, ok bool) {
	status, rest, _ := strings.Cut(text, "\n")
	if status != "Script completed" && status != "Script failed" {
		return "", "", false
	}
	wallLine, rest, _ := strings.Cut(rest, "\n")
	var secs float64
	if _, err := fmt.Sscanf(wallLine, "Wall time %f seconds", &secs); err != nil {
		return "", "", false
	}
	if rest, ok = strings.CutPrefix(rest, "Output:\n"); !ok {
		return "", "", false
	}
	var errPart, console string
	if i := strings.LastIndex(rest, "\nScript error ("); i >= 0 {
		rest, errPart = rest[:i], rest[i+1:]
	}
	const consoleOpen, consoleClose = "\n<console_output>\n", "\n</console_output>"
	if i := strings.LastIndex(rest, consoleOpen); i >= 0 && strings.HasSuffix(rest, consoleClose) {
		rest, console = rest[:i], rest[i+len(consoleOpen):len(rest)-len(consoleClose)]
	}
	var items []string
	for _, l := range strings.Split(rest, "\n") {
		if strings.HasPrefix(l, "==> text ") && strings.HasSuffix(l, " <==") {
			continue
		}
		items = append(items, l)
	}
	var parts []string
	if out := strings.Join(items, "\n"); out != "(none)" && strings.TrimSpace(out) != "" {
		parts = append(parts, out)
	}
	for _, p := range []string{console, errPart} {
		if strings.TrimSpace(p) != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "\n"), formatDuration(time.Duration(secs * float64(time.Second))), true
}

// resultTitle is the title of the panel that shows a call's result.
func resultTitle(name, arg string) string {
	t := toolDisplayName(name)
	if arg != "" {
		t += "(" + arg + ")"
	}
	return t
}

// resultInputShort is the widest one-line input a header is taken to show whole.
const resultInputShort = 40

// resultInput is what the panel shows above a result: the whole command or
// script of a call whose header holds only its first line or is cut short.
// It is empty for other tools and for input the header shows in full.
func resultInput(name string, args json.RawMessage) string {
	var a struct {
		Command string `json:"command"`
		Code    string `json:"code"`
	}
	_ = json.Unmarshal(args, &a)
	var in string
	switch name {
	case "bash":
		in = "$ " + strings.TrimSpace(a.Command)
	case "codemode":
		in = strings.TrimSpace(a.Code)
	}
	if !strings.Contains(in, "\n") && uniseg.StringWidth(in) <= resultInputShort {
		return ""
	}
	return in + "\n\n" + strings.Repeat("─", 3) + "\n\n"
}

// resultText is a result as the panel shows it: a script's output without
// the labels of its format.
func resultText(name, text string) string {
	if name == "codemode" {
		if body, _, ok := scriptResult(text); ok {
			return body
		}
	}
	return text
}

const questionTool = "ask_user_question"

// questionRows are the rows an answered ask_user_question call leaves in the
// transcript: each question after a yellow ?, its header dim, and the answer
// under it, with the notes on the options picked. ok is false when the
// result is not the tool's answer.
func questionRows(args json.RawMessage, result string, width int) ([]string, bool) {
	var a struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
		} `json:"questions"`
	}
	var r struct {
		Cancelled bool `json:"cancelled"`
		Answers   []struct {
			QuestionIndex int               `json:"questionIndex"`
			Question      string            `json:"question"`
			Selected      []string          `json:"selected"`
			Text          string            `json:"text"`
			Notes         map[string]string `json:"notes"`
		} `json:"answers"`
		AdditionalContext *struct {
			Question string `json:"question"`
			Text     string `json:"text"`
		} `json:"additionalContext"`
	}
	if json.Unmarshal([]byte(result), &r) != nil {
		return nil, false
	}
	_ = json.Unmarshal(args, &a)
	head := func(question, header string) string {
		row := tui.StyleWarn + tui.StyleBold + "?" + tui.StyleReset + " " + tui.BodyMark + tui.StyleBold + cleanLine(firstLine(question)) + tui.StyleReset
		if h := strings.TrimSpace(header); h != "" {
			row += " " + tui.StyleDim + "· " + cleanLine(h) + tui.StyleReset
		}
		return tui.Truncate(row, width)
	}
	text := func(s string) []string {
		lines := strings.Split(strings.TrimSpace(s), "\n")
		return plainRows(lines, "")
	}
	var rows []string
	if r.Cancelled {
		if len(a.Questions) == 0 {
			return nil, false
		}
		rows = append(rows, head(a.Questions[0].Question, a.Questions[0].Header))
		return append(rows, gutterRows([]string{tui.StyleDim + "Dismissed" + tui.StyleReset}, width, "")...), true
	}
	for _, ans := range r.Answers {
		header := ""
		if ans.QuestionIndex >= 0 && ans.QuestionIndex < len(a.Questions) {
			header = a.Questions[ans.QuestionIndex].Header
		}
		rows = append(rows, head(ans.Question, header))
		var body []string
		if ans.Text != "" {
			body = text(ans.Text)
		}
		for _, label := range ans.Selected {
			s := cleanLine(label)
			if n := ans.Notes[label]; n != "" {
				s += tui.StyleDim + " (note: " + cleanLine(strings.ReplaceAll(n, "\n", " ")) + ")" + tui.StyleReset
				body = append(body, tui.WrapRows(s, max(1, width-len(gutterFirst)), "", "")...)
				continue
			}
			body = append(body, s)
		}
		rows = append(rows, gutterRows(body, width, "")...)
	}
	if c := r.AdditionalContext; c != nil {
		rows = append(rows, head(c.Question, "Notes"))
		rows = append(rows, gutterRows(text(c.Text), width, "")...)
	}
	return rows, len(rows) > 0
}
