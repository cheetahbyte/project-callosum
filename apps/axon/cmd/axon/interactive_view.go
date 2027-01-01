package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rivo/uniseg"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/tui"
)

// paintInterval bounds how often a frame is drawn while events or keys keep
// arriving; without a backlog every change is drawn at once.
const paintInterval = 16 * time.Millisecond

// sharedModelIDs are the model ids that more than one provider offers among
// refs, which are "provider/id".
func sharedModelIDs(refs []string) map[string]bool {
	first := map[string]string{}
	shared := map[string]bool{}
	for _, ref := range refs {
		provider, id, ok := strings.Cut(ref, "/")
		if !ok {
			continue
		}
		if p, found := first[id]; found && p != provider {
			shared[id] = true
		}
		first[id] = provider
	}
	return shared
}

// modelText is the model of ref, followed by its provider, dim, when another
// provider offers the same id.
func modelText(ref string, shared map[string]bool) string {
	provider, model, ok := strings.Cut(ref, "/")
	if !ok {
		provider, model = "", provider
	}
	text := tui.ModelLabel(cleanLine(model))
	if provider != "" && shared[model] {
		text += " " + tui.StyleDim + cleanLine(provider) + tui.StyleDimOff
	}
	return text
}

// tildePath writes the home directory at the start of path as ~.
func tildePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || home == "/" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+"/"); ok {
		return "~/" + rest
	}
	return path
}

// iconGit is nf-md-source_branch, named in the Nerd Fonts cheat sheet. It is
// the only icon the status line draws, before the branch name.
const iconGit = "\U000f062c"

// Context usage turns yellow from contextWarnPercent and red from
// contextFullPercent.
const (
	contextWarnPercent = 70
	contextFullPercent = 90
)

func statusSegments(names []string) []string {
	if len(names) > 0 {
		return names
	}
	return []string{"cwd", "git", "context", "background", "subagents", "cost", "elapsed"}
}

// Both interactive clients render the same footer from their session data.
type footer struct {
	callosum                                            bool
	cwd, sessionCwd, model, thinking, mcp, retry        string
	git                                                 *gitStatus
	nerd, hasContext, failing, readOnly, hooks, running bool
	used, window, jobs, subagents                       int
	usage                                               core.Usage
	start                                               time.Time
}

func (f footer) line(names []string, width int) string {
	var segs []tui.Segment
	for _, name := range names {
		if name == "cwd" && f.sessionCwd != "" {
			segs = append(segs, tui.Segment{Name: "workdirPrefix", Text: cleanLine(filepath.Base(f.sessionCwd)) + ":", Left: true})
		}
		segs = append(segs, f.segment(name))
	}
	if f.failing {
		segs = append(segs, tui.Segment{Name: "check", Text: "checks failing", Color: tui.ColorRed})
	}
	if f.readOnly {
		segs = append(segs, tui.Segment{Name: "ro", Text: "ro", Color: tui.ColorYellow})
	}
	if f.hooks {
		segs = append(segs, tui.Segment{Name: "hooks", Text: "hooks…"})
	}
	if f.retry != "" {
		segs = append(segs, tui.Segment{Name: "retry", Text: f.retry, Color: tui.ColorYellow})
	}
	return tui.StatusLine(segs, width)
}

func (f footer) segment(name string) tui.Segment {
	seg := tui.Segment{Name: name}
	switch name {
	case "cwd":
		seg.Text, seg.Left, seg.Path = cleanLine(f.cwd), true, true
	case "model":
		seg.Text, seg.Color = tui.ModelLabel(f.model), tui.ColorDefault
	case "thinking":
		seg.Text, seg.Color = f.thinking, tui.AccentColor
	case "context":
		if f.hasContext {
			return contextSegment(f.used, f.window)
		}
	case "git":
		g := f.git
		seg.Text, seg.Note, seg.Left = g.git, g.gitChanges, true
		if g.pr.Number > 0 {
			seg.Ref, seg.RefURL = fmt.Sprintf("#%d", g.pr.Number), g.pr.URL
		}
		if f.nerd {
			seg.Icon = iconGit
		}
	case "cache":
		if pct, ok := f.usage.CacheHitPercent(); ok {
			seg.Text = fmt.Sprintf("cache %d%%", pct)
			if f.callosum {
				seg.Text = "session " + seg.Text
			}
		}
	case "background":
		if f.jobs > 0 {
			seg.Text = fmt.Sprintf("%d background", f.jobs)
		}
	case "subagents":
		if f.subagents > 0 {
			seg.Text = plural(f.subagents, "subagent", "subagents")
		}
	case "mcp":
		seg.Text = f.mcp
	case "cost":
		if f.callosum {
			seg.Text = "cost n/a"
			if f.usage.Cost > 0 {
				seg.Text = fmt.Sprintf("est %.4g", f.usage.Cost)
			}
		} else {
			seg.Text = fmt.Sprintf("$%.3f", f.usage.Cost)
		}
	case "elapsed":
		if f.running {
			seg.Text = elapsed(time.Since(f.start))
		}
	}
	return seg
}

func contextSegment(used, window int) tui.Segment {
	seg := tui.Segment{Name: "context"}
	if window <= 0 {
		seg.Text = tokens(used)
		return seg
	}
	pct := used * 100 / window
	seg.Text = fmt.Sprintf("%d%%", pct)
	seg.Long = fmt.Sprintf("%s tokens · %d%% of %s", tokens(used), pct, tokens(window))
	switch {
	case pct >= contextFullPercent:
		seg.Color = tui.ColorRed
	case pct >= contextWarnPercent:
		seg.Color = tui.ColorYellow
	}
	return seg
}

func tokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%dk", n/1000)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprint(n)
}

func elapsed(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

const (
	replyIndent    = 2
	replyBulletRow = "⏺ "
	replyCont      = "  "
	thinkingMark   = "✻ "
)

// bulletRows puts the reply bullet before the first row of text unless it
// was already written, and indents the other rows of text to the text
// column. Blank rows stay empty.
func bulletRows(rows []string, bulleted bool) ([]string, bool) {
	out := make([]string, len(rows))
	for i, r := range rows {
		switch {
		case tui.TextWidth(r) == 0:
			out[i] = r
		case !bulleted:
			out[i], bulleted = replyBulletRow+tui.BodyMark+r, true
		default:
			out[i] = replyCont + tui.BodyMark + r
		}
	}
	return out, bulleted
}

const replyHoldRows = 8

func isNarration(m *core.Message, rows int) bool {
	if m == nil || rows > replyHoldRows {
		return false
	}
	for _, b := range m.Blocks {
		if b.Type == core.BlockToolCall {
			return true
		}
	}
	return false
}

// narrationRows adds the marker and dims each rendered row, including after
// Markdown style resets. Only rows that need room for the indent are wrapped.
func narrationRows(rows []string, width int) []string {
	var out []string
	lead := "· "
	for _, r := range rows {
		if tui.TextWidth(r) == 0 {
			out = append(out, r)
			continue
		}
		prefix := lead + tui.BodyMark
		indented := []string{prefix + r}
		if tui.TextWidth(r)+replyIndent > width {
			indented = tui.MarkContinuations(tui.WrapRows(r, width, prefix, replyCont+tui.BodyMark))
		}
		for _, row := range indented {
			row = strings.ReplaceAll(row, tui.StyleDimOff, tui.StyleDim)
			row = strings.ReplaceAll(row, tui.StyleReset, tui.StyleReset+tui.StyleDim)
			out = append(out, tui.StyleDim+row+tui.StyleReset)
		}
		lead = replyCont
	}
	return out
}

// thinkingRowsAt is thinkingRows for text inner cells wide.
func thinkingRowsAt(line string, marked bool, inner int) []string {
	text := cleanLine(tui.StripInline(line))
	if strings.TrimSpace(text) == "" {
		return []string{""}
	}
	first := thinkingMark
	if marked {
		first = replyCont
	}
	rows := tui.MarkContinuations(tui.WrapRows(text, max(1, inner-1), first+tui.BodyMark, replyCont+tui.BodyMark))
	for i, r := range rows {
		rows[i] = tui.StyleDim + tui.StyleItalic + r + tui.StyleReset
	}
	return rows
}

// cleanLine makes control characters visible and expands tabs, since the
// screen shows a tab as an escaped byte.
func cleanLine(s string) string {
	return strings.ReplaceAll(tui.Sanitize(strings.ReplaceAll(s, "\n", " ")), "\t", "    ")
}

// previewRows splits a result into rows. The status line that an error
// result ends with follows the output after blank lines that are only
// separators, so at most one of them is kept.
func previewRows(text string, isError bool) []string {
	rows := strings.Split(text, "\n")
	if !isError || len(rows) < 3 {
		return rows
	}
	last := rows[len(rows)-1]
	body := rows[:len(rows)-1]
	for len(body) > 1 && strings.TrimSpace(body[len(body)-1]) == "" && strings.TrimSpace(body[len(body)-2]) == "" {
		body = body[:len(body)-1]
	}
	return append(body, last)
}

func cutWidth(s string, w int) string {
	if w <= 0 || uniseg.StringWidth(s) <= w {
		return s
	}
	var b strings.Builder
	used := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		cw := g.Width()
		if used+cw > w-1 {
			break
		}
		b.WriteString(g.Str())
		used += cw
	}
	return b.String() + "…"
}

// gitBranch is the branch of the repository holding dir, or the short
// commit of a detached HEAD.
func gitBranch(dir string) string {
	branch, commit, _ := prompt.GitHead(dir)
	if branch != "" {
		return branch
	}
	return commit[:min(len(commit), 7)]
}

// gitResult is the change counts that the git run numbered seq found.
type gitResult struct {
	seq  int
	text string
}

// prResult is the pull request that the gh run numbered seq found.
type prResult struct {
	seq int
	pr  prompt.PullRequest
}

const prRefreshTTL = 30 * time.Second

type gitStatus struct {
	git         string
	gitDir      string
	gitChanges  string
	gitSeq      int
	gitCancel   context.CancelFunc
	gitResults  chan gitResult
	pr          prompt.PullRequest
	prBranch    string
	prCheckedAt time.Time
	prResults   chan prResult
}

func newGitStatus() gitStatus {
	return gitStatus{gitResults: make(chan gitResult), prResults: make(chan prResult)}
}

// Read Git and GitHub off the UI loop. Superseded lookups are cancelled.
func (u *gitStatus) refresh(dir string, segments []string) {
	if dir != u.gitDir {
		u.gitDir = dir
		u.gitChanges, u.pr, u.prCheckedAt = "", prompt.PullRequest{}, time.Time{}
	}
	if u.git != u.prBranch {
		u.gitChanges = ""
		u.pr, u.prBranch, u.prCheckedAt = prompt.PullRequest{}, u.git, time.Time{}
	}
	if u.gitCancel != nil {
		u.gitCancel()
		u.gitCancel = nil
	}
	u.gitSeq++
	if u.git == "" || !slices.Contains(segments, "git") {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.gitCancel = cancel
	seq := u.gitSeq
	go func() {
		select {
		case u.gitResults <- gitResult{seq, prompt.GitChangesContext(ctx, dir)}:
		case <-ctx.Done():
		}
	}()
	if u.prCheckedAt.IsZero() || time.Since(u.prCheckedAt) >= prRefreshTTL {
		go func() {
			select {
			case u.prResults <- prResult{seq, prompt.OpenPullRequestContext(ctx, dir)}:
			case <-ctx.Done():
			}
		}()
	}
}

// wheelRows is how many rows one notch of the mouse wheel scrolls.
const wheelRows = 3

// helpRows are the keys the overview lists, a short selection of the table in
// docs/interface.md#keyboard-shortcuts.
var helpRows = []tui.HelpRow{
	{Key: "enter", What: "send; steers the reply while one runs"},
	{Key: "alt+enter", What: "queue a follow-up while a reply runs"},
	{Key: "shift+enter, ctrl+j", What: "new line"},
	{Key: "ctrl+e", What: "choose where to run (empty prompt) or detach"},
	{Key: "ctrl+g", What: "edit the prompt in $VISUAL or $EDITOR"},
	{Key: "esc, ctrl+c", What: "stop the reply; ctrl+c clears the text"},
	{Key: "ctrl+c twice, ctrl+d", What: "quit at an empty prompt"},
	{Key: "↑ ↓", What: "move through lines, then earlier messages"},
	{Key: "/", What: "commands, templates, skills"},
	{Key: "@", What: "reference a file or a subagent"},
	{Key: "ctrl+v", What: "attach the image on the clipboard"},
	{Key: "ctrl+p", What: "switch to the next enabled model"},
	{Key: "shift+tab", What: "switch to the next thinking level"},
	{Key: "ctrl+f", What: "search the transcript"},
	{Key: "ctrl+o", What: "show or hide each tool call, every failure, and run stats"},
	{Key: "/agents", What: "list running agents and models; ctrl+x stops"},
	{Key: "/tasks", What: "show background commands; /tasks stop <id> stops one"},
	{Key: "pgup pgdn", What: "scroll the transcript"},
	{Key: "drag, double-click, triple-click", What: "select text and copy it; esc clears"},
	{Key: "home end", What: "top or bottom at an empty prompt"},
}

// helpKeys are the rows of helpRows as they apply to this session.
func (a *attachUI) helpKeys() []tui.HelpRow {
	if offers[agentControls](a.client) {
		return helpRows
	}
	rows := slices.Clone(helpRows)
	for i := range rows {
		if rows[i].Key == "/agents" {
			rows[i].What = "list running agents"
		}
	}
	return rows
}

// startHeader is the logo and the version of the start screen, with the
// update badge once a newer release is known; none when the header is off.
func (a *attachUI) startHeader() []string {
	if !a.header {
		return nil
	}
	return tui.StartHeaderWithUpdate(a.width, a.buildLabel, a.light, a.hasUpdate)
}

// programStatus is what the terminal is told: waiting for the answer to a
// question, working, a result or failure the user has not looked at, or
// waiting for input. A run's outcome waits until background work ends.
func (a *attachUI) programStatus() tui.Status {
	jobs, subagents := a.state.RunningJobs, a.hostedAgentCount()
	switch {
	case a.choice != nil:
		return tui.Status{State: "blocked", Kind: "question", Msg: a.choice.Question()}
	case a.running:
		return tui.Status{State: "working", Msg: a.task}
	case jobs > 0 || subagents > 0:
		var work []string
		if jobs > 0 {
			work = append(work, plural(jobs, "background job", "background jobs"))
		}
		if subagents > 0 {
			work = append(work, plural(subagents, "subagent", "subagents"))
		}
		return tui.Status{State: "working", Msg: strings.Join(work, " and ") + " running"}
	case a.outcome.State != "":
		return a.outcome
	}
	return tui.Status{State: "idle"}
}

// idleHint is the right of the row below the box when no panel claims it:
// the target of a remote session, the peers of a shared one, the keys that
// apply while a run is active, where the session runs, or the hint for the
// key overview at an empty prompt.
func (a *attachUI) idleHint(left string) string {
	room := tui.HintRoom(a.boxWidth(), left)
	if !a.localHost {
		return a.remoteHint(room)
	}
	if !a.running {
		if peers := a.remoteHint(room); peers != "" {
			return peers
		}
	}
	return a.localHint(room)
}
