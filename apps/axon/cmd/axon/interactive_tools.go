package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

// rowView says which view of the transcript a block of rows belongs to.
type rowView int

const (
	bothViews rowView = iota
	quietView
	detailView
)

// layered builds the lines of blocks that belong to either view or to both,
// each after a blank line in the views where the line above it is not
// blank. Ctrl+O switches the transcript between the views.
type layered struct {
	lines                   []string
	quietBlank, detailBlank bool
}

func newLayered(blank bool) layered { return layered{quietBlank: blank, detailBlank: blank} }

func (l *layered) add(v rowView, rows []string) {
	if len(rows) == 0 {
		return
	}
	inQuiet, inDetail := v != detailView, v != quietView
	needQuiet, needDetail := inQuiet && !l.quietBlank, inDetail && !l.detailBlank
	switch {
	case needQuiet && needDetail:
		l.lines = append(l.lines, "")
	case needQuiet:
		l.lines = append(l.lines, tui.QuietMark)
	case needDetail:
		l.lines = append(l.lines, tui.DetailMark)
	}
	l.extend(v, rows)
}

// extend adds rows to the same block without inserting a blank.
func (l *layered) extend(v rowView, rows []string) {
	mark := ""
	switch v {
	case quietView:
		mark = tui.QuietMark
	case detailView:
		mark = tui.DetailMark
	case bothViews:
		// bothViews shows no mark.
	}
	for _, r := range rows {
		l.lines = append(l.lines, mark+r)
	}
	if v != detailView {
		l.quietBlank = false
	}
	if v != quietView {
		l.detailBlank = false
	}
}

// groupCall is a finished call held in a group: its rows, header first, and
// what decides whether the quiet view shows them.
type groupCall struct {
	id, name string
	key      string // what a retry of the call repeats: see retryKey
	failed   bool
	resolved bool // a later call of the same tool with the same argument succeeded
	rows     []string
}

// groupItem is a finished call or a block of thinking rows. Thinking stays
// in sequence in the detailed view without splitting the quiet activity row.
type groupItem struct {
	call      *groupCall
	thinking  []string
	continued bool
}

// toolGroup holds the calls and thinking since the last independent output.
// The detailed view gets each item in order; the quiet view gets unresolved
// failures and one dim activity row that counts the other calls.
type toolGroup struct {
	items       []groupItem
	calls       int
	thinkRows   int
	first, last time.Time // the span of the calls, zero when unknown
}

const (
	maxGroupCalls        = 32
	maxGroupThinkingRows = 128
)

func (g *toolGroup) full() bool { return g.calls >= maxGroupCalls }

func (g *toolGroup) addThinking(rows []string, continued bool) {
	if len(rows) == 0 {
		return
	}
	if n := len(g.items); continued && n > 0 && g.items[n-1].call == nil {
		g.items[n-1].thinking = append(g.items[n-1].thinking, rows...)
	} else {
		g.items = append(g.items, groupItem{thinking: rows, continued: continued})
	}
	g.thinkRows += len(rows)
}

func addThinkingRows(l *layered, rows []string, continued bool) {
	if continued && !l.detailBlank {
		l.extend(detailView, rows)
	} else {
		l.add(detailView, rows)
	}
}

// add holds c, which ran from start to end when they are not zero, and
// resolves the failures it repeats successfully.
func (g *toolGroup) add(c groupCall, start, end time.Time) {
	if !c.failed {
		g.resolve(c.name, c.key)
	}
	g.items = append(g.items, groupItem{call: &c})
	g.calls++
	if end.IsZero() {
		return
	}
	if g.first.IsZero() || start.Before(g.first) {
		g.first = start
	}
	if end.After(g.last) {
		g.last = end
	}
}

// resolve marks the held failures of tool name with argument key as
// resolved. A call without an argument resolves nothing, since there is no
// telling what it retried.
func (g *toolGroup) resolve(name, key string) {
	if key == "" {
		return
	}
	for _, item := range g.items {
		if c := item.call; c != nil && c.failed && c.name == name && c.key == key {
			c.resolved = true
		}
	}
}

// take returns the lines of the group and empties it. blank says whether
// the line above them is blank.
func (g *toolGroup) take(width int, blank bool) []string {
	l := newLayered(blank)
	g.render(&l, width, false)
	*g = toolGroup{}
	return l.lines
}

func (g *toolGroup) render(l *layered, width int, live bool) {
	var hidden []*groupCall
	for _, item := range g.items {
		c := item.call
		if c == nil {
			addThinkingRows(l, item.thinking, item.continued)
			continue
		}
		rows := c.rows
		if live {
			rows = rows[:1]
		}
		if c.failed && !c.resolved {
			l.add(bothViews, rows)
		} else {
			l.add(detailView, rows)
			hidden = append(hidden, c)
		}
	}
	if len(hidden) > 0 {
		l.add(quietView, []string{activityRow(hidden, g.last.Sub(g.first), width)})
	}
}

// activityKinds name what a tool call did, for the activity row, in the
// order the row lists them. Other tools count as tool calls.
var activityKinds = []struct {
	one, many string
	tools     []string
}{
	{"read", "reads", []string{"read", "image", "ls", "context_recall"}},
	{"search", "searches", []string{"grep", "multi_grep", "find", "web_search"}},
	{"command", "commands", []string{"bash", "task_stop"}},
	{"script", "scripts", []string{"codemode"}},
	{"fetch", "fetches", []string{"fetch_content"}},
	{"subagent", "subagents", []string{"Agent"}},
	{"edit", "edits", []string{"edit", "write"}},
}

// activityRow is the quiet view's row for calls: what they did, counted by
// kind, and the time they spanned when it is known. A click on it opens
// the first call's result.
func activityRow(calls []*groupCall, span time.Duration, width int) string {
	counts := make([]int, len(activityKinds)+1)
	for _, c := range calls {
		k := len(activityKinds)
		for i, kind := range activityKinds {
			if slices.Contains(kind.tools, c.name) {
				k = i
				break
			}
		}
		counts[k]++
	}
	var parts []string
	for i, n := range counts {
		switch {
		case n == 0:
		case i < len(activityKinds):
			parts = append(parts, plural(n, activityKinds[i].one, activityKinds[i].many))
		default:
			parts = append(parts, plural(n, "tool call", "tool calls"))
		}
	}
	if span > 0 {
		parts = append(parts, formatDuration(span))
	}
	text := cutWidth(strings.Join(parts, " · "), max(1, width-2))
	return tui.CallLink(calls[0].id, tui.StyleDim+"▸ "+tui.BodyMark+text+tui.StyleReset)
}

// retryKey is what a later successful call must repeat to resolve a failed
// one: the file of an edit or write, whose retry fixes the replacement, and
// the exact arguments of any other call. It is "" when there are none.
func retryKey(name string, args json.RawMessage) string {
	if name == "edit" || name == "write" {
		var a struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(args, &a) == nil {
			return a.Path
		}
		return ""
	}
	var b bytes.Buffer
	if json.Compact(&b, args) != nil || b.Len() <= 2 {
		return ""
	}
	return b.String()
}

// anchored reports whether a finished call stays visible in both views
// where it happened: a successful edit or write, with its diff.
func anchored(name string, failed bool) bool {
	return !failed && (name == "edit" || name == "write")
}

func (a *attachUI) flushToolGroup() {
	if len(a.toolGroup.items) == 0 {
		return
	}
	// A thinking-only group after a blank leaves the quiet view unchanged.
	// Give the detailed view its own separator before the next block.
	quietBlank := a.lastBlank && a.toolGroup.calls == 0
	lines := a.toolGroup.take(a.callWidth(), a.lastBlank)
	if quietBlank {
		lines = append(lines, tui.DetailMark)
	}
	a.commit(lines...)
	a.lastBlank = quietBlank
}

// toolBlock is a call whose result has not arrived, with the calls nested
// under it. Its rows are drawn in the live region and committed together with
// the result, so that the bullet shows the outcome.
type toolBlock struct {
	call   *core.Block
	nested []*nestedCall
}

type nestedCall struct {
	call    *core.Block
	state   callState
	elapsed time.Duration
}

func (a *attachUI) toolStart(e core.Event) {
	if e.Call == nil {
		return
	}
	if e.Parent == "" {
		a.tools = append(a.tools, &toolBlock{call: e.Call})
		return
	}
	if b := a.findTool(e.Parent); b != nil {
		b.nested = append(b.nested, &nestedCall{call: e.Call})
	}
}

func (a *attachUI) findTool(id string) *toolBlock {
	for _, b := range a.tools {
		if b.call.CallID == id {
			return b
		}
	}
	return nil
}

func (a *attachUI) takeTool(id string) *toolBlock {
	for i, b := range a.tools {
		if b.call.CallID == id {
			a.tools = append(a.tools[:i], a.tools[i+1:]...)
			return b
		}
	}
	return nil
}

func (a *attachUI) toolEnd(e core.Event) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if e.Call == nil {
		return
	}
	failed := e.Message != nil && e.Message.IsError
	state := callOK
	if failed {
		state = callFailed
	}
	if e.Parent != "" {
		if b := a.findTool(e.Parent); b != nil {
			for _, n := range b.nested {
				if n.call.CallID == e.Call.CallID {
					n.state, n.elapsed = state, e.Elapsed
				}
			}
		}
		return
	}
	b := a.takeTool(e.Call.CallID)
	if b == nil {
		b = &toolBlock{call: e.Call}
	}
	r := callResult{isError: failed}
	if m := e.Message; m != nil {
		r.text = m.Text()
		for _, blk := range m.Blocks {
			r.image = r.image || blk.Type == core.BlockImage
		}
	}
	if e.Call.Name == questionTool && !failed {
		if rows, ok := questionRows(e.Call.Args, r.text, a.callWidth()); ok {
			a.gap()
			a.commit(rows...)
			return
		}
	}
	suffix, rows := callView(e.Call.Name, e.Call.Args, r, e.Elapsed)
	head := a.headerRows(b, state, suffix)
	head[0] = tui.CallLink(e.Call.CallID, head[0])
	c := groupCall{
		id: e.Call.CallID, name: e.Call.Name, key: retryKey(e.Call.Name, e.Call.Args), failed: failed,
		rows: append(head, gutterRows(rows, a.callWidth(), "")...),
	}
	if anchored(c.name, failed) {
		a.toolGroup.resolve(c.name, c.key)
		a.gap()
		a.commit(c.rows...)
		return
	}
	if a.toolGroup.full() {
		a.flushToolGroup()
	}
	end := time.Now()
	a.toolGroup.add(c, end.Add(-e.Elapsed), end)
}

// headerRows are the rows of a call and of the calls nested under it.
// suffix follows the call's header, dim.
func (a *attachUI) headerRows(b *toolBlock, state callState, suffix string) []string {
	w := a.callWidth()
	rows := []string{quietToolHeader(state, b.call.Name, cleanLine(mainArgument(b.call.Name, b.call.Args)), w, suffix)}
	for _, n := range b.nested {
		suffix := ""
		if n.state != callRunning {
			suffix = slowToolSuffix(n.elapsed)
		}
		rows = append(rows, "  "+quietToolHeader(n.state, n.call.Name, cleanLine(mainArgument(n.call.Name, n.call.Args)), w-2, suffix))
	}
	return rows
}

// liveTools shows pending thinking and finished and running calls. A
// question is left out while its panel shows it.
func (a *attachUI) liveTools() []string {
	l := newLayered(a.lastBlank)
	a.toolGroup.render(&l, a.callWidth(), true)
	if strings.TrimSpace(a.thinkingLine) != "" {
		addThinkingRows(&l, thinkingRowsAt(a.thinkingLine, a.thinkBullet, a.inner()), a.thinkBullet)
	}
	for _, b := range a.tools {
		if b.call.Name == questionTool && a.choice != nil {
			continue
		}
		l.add(bothViews, a.headerRows(b, callRunning, ""))
	}
	if a.checking != nil {
		l.add(bothViews, []string{quietToolHeader(callRunning, checkName, cleanLine(a.checking.Command), a.callWidth(), "")})
	}
	return l.lines
}

const runRecordName = "Run record"

// runRecord commits the finished work's record to both transcript views.
func (a *attachUI) runRecord(r *core.RunRecord) {
	if r == nil {
		return
	}
	a.flushToolGroup()
	a.commit(runRecordLines(r, a.callWidth(), a.lastBlank)...)
	a.lastBlank = false
}

// runRecordLines describes the work's project check and its evidence
// coverage in both views. The check and the coverage are separate lines so a
// missing project check never reads as missing evidence, nor the reverse. One
// line suffices only when nothing is lacking, unknown, or omitted.
func runRecordLines(r *core.RunRecord, w int, blank bool) []string {
	var satisfied, failed, stale, unverified int
	lacking := make([]core.RecordStep, 0, len(r.Steps))
	for _, s := range r.Steps {
		switch s.State {
		case "verified", "present":
			satisfied++
			continue
		case "failed":
			failed++
		case "stale":
			stale++
		default:
			unverified++
		}
		lacking = append(lacking, s)
	}
	check := recordCheckText(r.Check)
	checkOK := r.Check.Result == "passed" || r.Check.Result == "none"
	l := newLayered(blank)
	if checkOK && len(lacking) == 0 && !r.Incomplete && r.StepsOmitted == 0 && len(r.OpenSteps) == 0 {
		suffix := "· " + check
		if n := len(r.Steps); n > 0 {
			suffix += fmt.Sprintf(" · %s with evidence", plural(n, "step", "steps"))
		}
		l.add(bothViews, []string{quietToolHeader(callOK, runRecordName, "", w, suffix)})
		return l.lines
	}
	details := []string{upperFirst(check) + " · " + plural(len(r.Changed), "file", "files") + " changed"}
	evidence := []string{}
	for _, c := range []struct {
		n    int
		word string
	}{{satisfied, "satisfied"}, {failed, "failed"}, {stale, "stale"}, {unverified, "unverified"}} {
		if c.n > 0 {
			evidence = append(evidence, fmt.Sprintf("%d %s", c.n, c.word))
		}
	}
	if r.StepsOmitted > 0 {
		evidence = append(evidence, fmt.Sprintf("%d not shown", r.StepsOmitted))
	}
	if len(evidence) == 0 {
		evidence = append(evidence, "no steps examined")
	}
	if r.Incomplete {
		evidence = append(evidence, "observations incomplete")
	}
	details = append(details, "Evidence: "+strings.Join(evidence, " · "))
	for _, s := range lacking {
		details = append(details, cleanLine(s.State)+" · "+cleanLine(s.Text))
		if c := s.Command; c != nil {
			ran := "ran: " + cleanLine(c.Text)
			if c.Dir != "" {
				ran += " · in " + cleanLine(c.Dir)
			}
			if c.Outcome != nil {
				ran += " · " + cleanLine(c.Outcome.String())
			} else {
				ran += " · not ended"
			}
			details = append(details, "  "+ran)
		}
		if s.Hint != "" {
			details = append(details, "  hint: "+cleanLine(s.Hint))
		}
		if s.Reason != "" {
			details = append(details, "  reason: "+cleanLine(s.Reason))
		}
	}
	if r.StepsOmitted > 0 {
		details = append(details, fmt.Sprintf("%s not shown; their evidence is unknown here", plural(r.StepsOmitted, "more step", "more steps")))
	}
	for _, s := range r.OpenSteps {
		details = append(details, "open · "+cleanLine(s))
	}
	l.add(bothViews, append([]string{quietToolHeader(callFailed, runRecordName, "", w, "")}, gutterRows(details, w, "")...))
	return l.lines
}

// recordCheckText names the project check's outcome; "none" means no project
// check was found, which says nothing about the steps' evidence.
func recordCheckText(c core.RecordCheck) string {
	var s string
	switch c.Result {
	case "none", "":
		return "no project check found"
	case "passed":
		s = "check passed"
	default:
		s = "check " + cleanLine(c.Result)
	}
	if c.Command != "" && c.Result != "passed" {
		s += " · " + cleanLine(c.Command)
	}
	if c.FailedAttempts > 0 {
		s += " · " + plural(c.FailedAttempts, "failed attempt", "failed attempts")
	}
	return s
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

const checkName = "Check"

// checkEnd commits the row of a finished check.
func (a *attachUI) checkEnd(r *core.CheckResult) {
	a.checking = nil
	if r == nil {
		return
	}
	a.flushToolGroup()
	a.commit(checkLines(r, a.callWidth(), a.lastBlank)...)
	a.lastBlank = false
}

// checkLines are the lines of a finished check after a blank line: a passed
// one in the detailed view only, since the run's outcome row says so, any
// other in both.
func checkLines(r *core.CheckResult, w int, blank bool) []string {
	v := bothViews
	if r.Passed {
		v = detailView
	}
	l := newLayered(blank)
	l.add(v, quietCheckRows(r, w))
	return l.lines
}

func quietCheckRows(r *core.CheckResult, w int) []string {
	return formatCheckRows(r, w, true)
}

func formatCheckRows(r *core.CheckResult, w int, quiet bool) []string {
	header := toolHeader
	if quiet {
		header = quietToolHeader
	}
	state := callOK
	if !r.Passed && !r.Cancelled {
		state = callFailed
	}
	if r.Command == "" {
		if quiet && r.Passed {
			return []string{header(state, "Plan steps", "", w, "· every step ticked or blocked")}
		}
		rows := []string{tui.StyleDim + "Every step ticked or blocked" + tui.StyleReset}
		if !r.Passed {
			rows = plainRows(r.OpenSteps, tui.StyleError)
		}
		return append([]string{header(state, "Plan steps", "", w, "")}, gutterRows(rows, w, "")...)
	}
	var row string
	switch {
	case r.Cancelled:
		row = tui.StyleDim + "Cancelled" + tui.StyleReset
	case r.Passed:
		if quiet {
			return []string{header(state, checkName, cleanLine(r.Command), w, "· passed ("+formatDuration(r.Elapsed)+")")}
		}
		row = tui.StyleDim + "Passed" + tui.StyleReset
	case r.TimedOut:
		row = tui.StyleError + "Timed out" + tui.StyleReset
	default:
		row = tui.StyleError + fmt.Sprintf("Failed with exit code %d", r.ExitCode) + tui.StyleReset
	}
	return append([]string{header(state, checkName, cleanLine(r.Command), w, "")}, gutterRows([]string{row}, w, "("+formatDuration(r.Elapsed)+")")...)
}

// flushTools commits the calls of a run that ended before their results
// came, so that none stays in the live region.
func (a *attachUI) flushTools() {
	a.flushToolGroup()
	for _, b := range a.tools {
		a.gap()
		a.commit(a.headerRows(b, callRunning, "")...)
	}
	a.tools = nil
	if a.checking != nil {
		a.gap()
		a.commit(quietToolHeader(callRunning, checkName, cleanLine(a.checking.Command), a.callWidth(), ""))
		a.checking = nil
	}
}
