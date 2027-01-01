package check

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tools/bash"
)

// Inject is a message the agent queues with source check.
type Inject struct {
	Text      string
	Delivered func()
	Expired   func() bool
}

const (
	maxAdvisorySteps = 20
	maxAdvisoryBytes = 8 << 10
	maxRecordSteps   = 200
	maxRecordText    = 512
)

// Options configures the completion gate.
type Options struct {
	Root     string
	Settings config.CheckSettings
	Log      *session.Log
	Sink     core.Sink
	Running  func() int    // subagents of the session that are running; nil: none
	Dir      func() string // the session's working directory; nil: Failing ignores it
}

// Report is the last gate result, as axon ask --json prints it.
type Report struct {
	Command        string   `json:"command"`
	Result         string   `json:"result"`
	Steps          string   `json:"steps"`
	FailedAttempts int      `json:"failedAttempts"`
	OpenSteps      []string `json:"openSteps"`
}

// Gate holds the pending work of a session: the baseline taken when a run
// started with nothing pending, kept until the gate reaches a result.
type Gate struct {
	o Options

	mu           sync.Mutex
	pending      bool
	base         Tree
	boxes        Boxes
	ready        chan struct{} // closed once base and boxes are taken
	work         uint64
	sequence     int
	commandBytes int
	observed     Evidence
	advisory     string
	record       *core.RunRecord
	endID        uint64

	edited []string
	failed int
	// checkFailed is the last check command outcome of the pending work:
	// failed under command checkCmd.
	checkFailed bool
	checkCmd    string
	last        Report
	exhausted   bool
	// failing is set when a gate ran out of attempts in failDir, and cleared
	// by a later pass or by a change of the working directory.
	failing  bool
	failDir  string
	declined bool    // "Don't run": no check for the rest of the session
	once     Command // "Run once": approved until the pending work ends
}

// NewGate constructs a completion gate with default settings applied.
func NewGate(o Options) *Gate {
	o.Settings = o.Settings.WithDefaults()
	return &Gate{o: o, last: Report{Result: "none", Steps: "none"}}
}

// Begin starts taking the baseline in dir unless work is already pending,
// and returns a function that waits until the baseline is taken.
func (g *Gate) Begin(ctx context.Context, dir string) (wait func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending {
		return g.waitFunc(g.ready)
	}
	ready := make(chan struct{})
	g.ready = ready
	g.base, g.boxes = Tree{}, Boxes{}
	g.pending, g.edited, g.failed = true, nil, 0
	g.work++
	g.sequence, g.commandBytes = 0, 0
	g.observed = Evidence{Started: time.Now()}
	g.advisory = "none"
	g.checkFailed, g.checkCmd = false, ""
	// Git takes tens of milliseconds, so the baseline is taken while the
	// first request is on its way; nothing is edited before a tool runs.
	go func() {
		defer close(ready)
		base := Fingerprint(ctx, dir)
		boxes := ReadBoxes(base.Repo)
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.ready == ready {
			g.base, g.boxes = base, boxes
		}
	}()
	return g.waitFunc(ready)
}

func (g *Gate) waitFunc(ready chan struct{}) func() {
	return func() {
		if ready != nil {
			<-ready
		}
	}
}

// waitBase waits until the baseline of the pending work is taken.
func (g *Gate) waitBase() {
	g.mu.Lock()
	ready := g.ready
	g.mu.Unlock()
	if ready != nil {
		<-ready
	}
}

// Note adds paths changed by edit and write calls, of the session's agent or
// its subagents, to the pending work. Without pending work it does nothing.
func (g *Gate) Note(paths []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending {
		g.addEdited(paths)
	}
}

func (g *Gate) addEdited(paths []string) {
	for _, p := range paths {
		if !slices.Contains(g.edited, p) {
			g.edited = append(g.edited, p)
		}
	}
}

// Pending reports whether the gate has work pending.
func (g *Gate) Pending() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pending
}

// Last is the result of the last gate that reached one.
func (g *Gate) Last() Report {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.last
	r.OpenSteps = append([]string{}, r.OpenSteps...)
	return r
}

// Exhausted reports whether a gate ran out of attempts and no later gate
// passed as a whole (the check, or the plan steps with no check named).
func (g *Gate) Exhausted() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.exhausted
}

// Failing reports whether the status line shows that the checks fail.
func (g *Gate) Failing() bool {
	var dir string
	if g.o.Dir != nil {
		dir = g.o.Dir()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.failing && g.o.Dir != nil && dir != g.failDir {
		g.failing = false
	}
	return g.failing
}

// Finish runs the gate for the pending work and returns the failure to
// inject, or "" when the run may end.
func (g *Gate) Finish(ctx context.Context, env core.ToolEnv, edited []string) Inject { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	g.waitBase()
	g.mu.Lock()
	if !g.pending {
		g.mu.Unlock()
		return Inject{}
	}
	g.addEdited(edited)
	base := g.base
	g.mu.Unlock()

	if g.o.Running != nil {
		if n := g.o.Running(); n > 0 {
			g.notice(fmt.Sprintf("Check waits for %d %s.", n, plural(n, "agent")))
			return Inject{}
		}
	}
	cur := Fingerprint(ctx, env.Cwd)
	if ctx.Err() != nil {
		g.end(Report{Result: "cancelled"}, false)
		return Inject{}
	}
	g.mu.Lock()
	before := g.boxes
	g.mu.Unlock()
	after := ReadBoxes(cur.Repo)
	if cur.Repo != base.Repo {
		before = after
	}
	boxed := boxesChanged(before, after)
	changed := cur != base || boxed
	if !cur.Git || !base.Git {
		g.mu.Lock()
		changed = changed || len(g.edited) > 0
		g.mu.Unlock()
	}
	if !changed {
		g.end(Report{Result: "unchanged"}, false)
		return Inject{}
	}
	steps := "none"
	if boxed {
		text, ended := g.steps(before, after, cur)
		if text != "" || ended {
			return Inject{Text: text}
		}
		steps = "passed"
	}
	cmd, ok := FindCheck(g.o.Root, env.Cwd)
	result := ""
	g.mu.Lock()
	declined := g.declined
	g.mu.Unlock()
	switch {
	case !ok:
		result = "none"
	case declined:
		result = "declined"
	case !cmd.Global && !g.approved(cmd):
		result = g.approve(ctx, env, cmd, cur)
	}
	if result != "cancelled" {
		if inject := g.advise(before, after, cur.Repo, cmd.Text, result == "" && launchDir(env.Cwd) == cur.Repo); inject.Text != "" {
			return inject
		}
	}
	if result != "" {
		g.finishRecord(Report{Command: cmd.Text, Result: result, Steps: steps}, false, cur, before, after, nil)
		return Inject{}
	}
	return Inject{Text: g.run(ctx, env, cmd, steps, cur, before, after)}
}

const (
	choiceRemember = iota
	choiceOnce
	choiceDecline
)

// approve asks whether to run a project check that state.json doesn't
// approve. It returns "" when the check may run, otherwise the result that
// ends the pending work.
func (g *Gate) approve(ctx context.Context, env core.ToolEnv, cmd Command, cur Tree) string {
	g.mu.Lock()
	once := g.once == cmd
	g.mu.Unlock()
	switch {
	case once:
		return ""
	case env.User == nil:
		return "not-approved"
	}
	repo := cur.Repo
	if repo == "" {
		repo = env.Cwd
	}
	reply, err := env.User.Ask(ctx, core.Prompt{
		Header:   "Check",
		Question: fmt.Sprintf("Run the check of %s before the work ends?\n\n%s\nfrom %s", repo, cmd.Text, cmd.File),
		Choices: []core.Choice{
			choiceRemember: {Label: "Run and remember", Description: "Run it now and whenever this file names this command."},
			choiceOnce:     {Label: "Run once", Description: "Run it now and ask again next time."},
			choiceDecline:  {Label: "Don't run", Description: "Skip the check for the rest of this session."},
		},
	})
	switch {
	case ctx.Err() != nil:
		return "cancelled"
	case err != nil || len(reply.Selected) != 1:
		return "declined"
	}
	switch reply.Selected[0] {
	case choiceRemember:
		file := cmd.File
		if resolved, err := filepath.EvalSymlinks(file); err == nil {
			file = resolved
		}
		if err := config.UpdateState(g.o.Root, func(s *config.State) { s.Checks[file] = cmd.Text }); err != nil {
			g.notice("Could not save the check's approval: " + err.Error())
		}
	case choiceOnce:
		g.mu.Lock()
		g.once = cmd
		g.mu.Unlock()
	case choiceDecline:
		g.mu.Lock()
		g.declined = true
		g.mu.Unlock()
		g.notice("The check is skipped for the rest of this session.")
		return "declined"
	}
	return ""
}

// steps runs the plan step gate. It returns the open-steps message to inject,
// and ended when the attempts ran out on open steps, which ends the work.
func (g *Gate) steps(before, after Boxes, cur Tree) (inject string, ended bool) {
	open := OpenSteps(before, after)
	keys := make([]string, 0, len(open))
	for k := range open {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var list []string
	var msg strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&msg, "\n%s\n", k)
		for _, s := range open[k] {
			list = append(list, k+" · "+s)
			fmt.Fprintf(&msg, "- [ ] %s\n", s)
		}
	}
	passed := len(list) == 0
	if g.o.Log != nil {
		_ = g.o.Log.Append(session.Entry{Kind: session.KindCheck, Paths: list, Passed: &passed})
	}
	g.emit(core.Event{Kind: core.EvCheckEnd, Check: &core.CheckResult{Passed: passed, OpenSteps: list}})
	if passed {
		return "", false
	}
	g.mu.Lock()
	failed := g.failed + 1
	g.failed = failed
	g.mu.Unlock()
	if failed >= g.o.Settings.MaxAttempts {
		r := Report{Result: "waiting", Steps: "open", FailedAttempts: failed, OpenSteps: list}
		g.mu.Lock()
		if g.checkFailed {
			r.Command, r.Result = g.checkCmd, "failed"
		}
		g.mu.Unlock()
		g.finishRecord(r, true, cur, before, after, nil)
		g.notice(fmt.Sprintf("The gate failed %d %s with plan steps open; the run ends.", failed, plural(failed, "time")))
		return "", true
	}
	return "Plan steps are still open in the tasks whose boxes changed:\n" + msg.String() +
		"\nFinish them, or mark each one `Blocked:` with the reason. The work isn't finished until every step is ticked or blocked.", false
}

// boxesChanged reports whether a box changed in any plan section, by the
// rule OpenSteps uses.
func boxesChanged(before, after Boxes) bool {
	for _, pair := range [][2]Boxes{{before, after}, {after, before}} {
		for plan, sections := range pair[1] {
			for heading, steps := range sections {
				if boxChanged(pair[0][plan][heading], steps) {
					return true
				}
			}
		}
	}
	return false
}

func (g *Gate) approved(cmd Command) bool {
	file := cmd.File
	if resolved, err := filepath.EvalSymlinks(file); err == nil {
		file = resolved
	}
	return config.LoadState(g.o.Root).Checks[file] == cmd.Text
}

func (g *Gate) run(ctx context.Context, env core.ToolEnv, cmd Command, steps string, cur Tree, before, after Boxes) string {
	g.emit(core.Event{Kind: core.EvCheckStart, Check: &core.CheckResult{Command: cmd.Text, File: cmd.File}})
	timeout := time.Duration(g.o.Settings.Timeout) * time.Second
	env.Observe = core.WithOrigin(g, core.OriginGate)
	res := bash.Exec(ctx, env, cmd.Text, timeout)
	output := res.Output
	if res.Err != nil {
		output = res.Err.Error()
	}
	passed := res.Err == nil && !res.TimedOut && !res.Cancelled && res.ExitCode == 0
	result := core.CheckResult{Command: cmd.Text, File: cmd.File, ExitCode: res.ExitCode, Passed: passed, TimedOut: res.TimedOut, Cancelled: res.Cancelled || ctx.Err() != nil, Elapsed: res.Elapsed}
	if g.o.Log != nil {
		code := res.ExitCode
		_ = g.o.Log.Append(session.Entry{Kind: session.KindCheck, Text: cmd.Text, Path: cmd.File, ExitCode: &code, Passed: &passed, ElapsedMS: res.Elapsed.Milliseconds()})
	}
	g.emit(core.Event{Kind: core.EvCheckEnd, Check: &result})

	g.mu.Lock()
	failed := g.failed
	g.mu.Unlock()
	switch {
	case res.Cancelled || ctx.Err() != nil:
		g.finishRecord(Report{Command: cmd.Text, Result: "cancelled", Steps: steps, FailedAttempts: failed}, false, cur, before, after, nil)
		return ""
	case passed:
		afterTree := Fingerprint(ctx, env.Cwd).Print
		g.finishRecord(Report{Command: cmd.Text, Result: "passed", Steps: steps, FailedAttempts: failed}, false, cur, before, after, &afterTree)
		return ""
	}
	failed++
	if failed >= g.o.Settings.MaxAttempts {
		g.finishRecord(Report{Command: cmd.Text, Result: "failed", Steps: steps, FailedAttempts: failed}, true, cur, before, after, nil)
		g.notice(fmt.Sprintf("The check failed %d %s; the run ends with failing checks.", failed, plural(failed, "time")))
		return ""
	}
	g.mu.Lock()
	g.failed = failed
	g.checkFailed, g.checkCmd = true, cmd.Text
	g.mu.Unlock()

	status := fmt.Sprintf("failed with exit code %d", res.ExitCode)
	switch {
	case res.Err != nil:
		status = "could not start"
	case res.TimedOut:
		status = fmt.Sprintf("timed out after %d seconds", g.o.Settings.Timeout)
	}
	output = strings.TrimRight(output, "\n")
	if output == "" {
		output = "(no output)"
	}
	return fmt.Sprintf("The check `%s` from %s %s:\n\n%s\n\nThe work isn't finished until this check passes.", cmd.Text, cmd.File, status, output)
}

// end records r as the last result and ends the pending work. The report
// carries every failed attempt of the work, whichever path ended it.
func (g *Gate) end(r Report, exhausted bool) {
	if r.Steps == "" {
		r.Steps = "none"
	}
	var dir string
	if exhausted && g.o.Dir != nil {
		dir = g.o.Dir()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.endLocked(r, exhausted, dir)
}

func (g *Gate) endLocked(r Report, exhausted bool, dir string) {
	if r.Steps == "" {
		r.Steps = "none"
	}
	r.FailedAttempts = max(r.FailedAttempts, g.failed)
	g.last = r
	g.endID++
	g.record = nil
	g.pending, g.edited, g.failed = false, nil, 0
	g.checkFailed, g.checkCmd = false, ""
	g.once = Command{}
	switch {
	case exhausted:
		g.exhausted, g.failing, g.failDir = true, true, dir
	case r.Result == "passed", r.Result == "none" && r.Steps == "passed":
		g.exhausted, g.failing = false, false
	}
}

func (g *Gate) emit(e core.Event) {
	if g.o.Sink != nil {
		g.o.Sink.Emit(e)
	}
}

func (g *Gate) notice(text string) {
	g.emit(core.Event{Kind: core.EvNotice, Text: text})
}

// Record returns the record of the last ended work, if one was written.
func (g *Gate) Record() *core.RunRecord { g.mu.Lock(); defer g.mu.Unlock(); return g.record }

func planNames(before, after Boxes) []string {
	names := map[string]bool{}
	for p := range before {
		names[p] = true
	}
	for p := range after {
		names[p] = true
	}
	out := make([]string, 0, len(names))
	for p := range names {
		out = append(out, p)
	}
	return out
}

func advisoryText(steps []core.RecordStep) string {
	const header = "These ticked plan steps have no evidence from this work:\n\n"
	var runs, captures bool
	for _, s := range steps {
		if s.Kind == KindCapture {
			captures = true
		} else {
			runs = true
		}
	}
	footer := ""
	if runs {
		footer += "\nRun each command exactly as written from the repository root and wait for it to end."
	}
	if captures {
		footer += "\nAfter final edits, regenerate each capture under docs/evidence/ using one literal path per Capture step."
	}
	footer += " If a step does not apply, explain why."
	var b strings.Builder
	b.WriteString(header)
	listed := 0
	for _, s := range steps {
		var block strings.Builder
		fmt.Fprintf(&block, "- %s · %s · %s — %s\n", s.Plan, s.Task, s.Text, s.State)
		if s.Hint != "" {
			fmt.Fprintf(&block, "  hint: `%s`\n", s.Hint)
		}
		if s.Reason != "" {
			fmt.Fprintf(&block, "  reason: %s\n", s.Reason)
		}
		remaining := len(steps) - listed - 1
		suffix := ""
		if remaining > 0 {
			suffix = fmt.Sprintf(" (%d more steps not listed.)", remaining)
		}
		if listed == maxAdvisorySteps || b.Len()+block.Len()+len(footer)+len(suffix) > maxAdvisoryBytes {
			break
		}
		b.WriteString(block.String())
		listed++
	}
	b.WriteString(footer)
	if n := len(steps) - listed; n > 0 {
		fmt.Fprintf(&b, " (%d more steps not listed.)", n)
	}
	return b.String()
}
func (g *Gate) advise(before, after Boxes, repo, command string, willRun bool) Inject {
	g.mu.Lock()
	if g.advisory != "none" {
		g.mu.Unlock()
		return Inject{}
	}
	work := g.work
	g.mu.Unlock()
	examined := ExaminedSteps(before, after)
	classified := Classify(examined, g.evidence(), repo, planNames(before, after))
	var all []core.RecordStep
	needs := false
	for i, s := range classified {
		if !lacksEvidence(s) {
			continue
		}
		all = append(all, s)
		if !(willRun && examined[i].Kind == KindPasses && examined[i].Arg == command) {
			needs = true
		}
	}
	if !needs {
		return Inject{}
	}
	g.mu.Lock()
	if !g.pending || g.work != work || g.advisory != "none" {
		g.mu.Unlock()
		return Inject{}
	}
	g.advisory = "queued"
	g.mu.Unlock()
	return Inject{Text: advisoryText(all), Delivered: func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.pending && g.work == work && g.advisory == "queued" {
			g.advisory = "delivered"
		}
	}, Expired: func() bool { g.mu.Lock(); defer g.mu.Unlock(); return !g.pending || g.work != work }}
}
func cutRecord(s core.RecordStep) core.RecordStep {
	s.Plan = cut(s.Plan, maxRecordText)
	s.Task = cut(s.Task, maxRecordText)
	s.Text = cut(s.Text, maxRecordText)
	s.Hint = cut(s.Hint, maxRecordText)
	s.Reason = cut(s.Reason, maxRecordText)
	if s.Command != nil {
		c := *s.Command
		c.Text = cut(c.Text, maxRecordText)
		c.Dir = cut(c.Dir, maxRecordText)
		c.Prefix = cut(c.Prefix, maxRecordText)
		s.Command = &c
	}
	return s
}
func (g *Gate) finishRecord(report Report, exhausted bool, tree Tree, before, after Boxes, treeAfter *string) {
	var dir string
	if exhausted && g.o.Dir != nil {
		dir = g.o.Dir()
	}
	g.mu.Lock()
	ev := g.observed
	ev.Commands = append([]Observed(nil), ev.Commands...)
	if ev.Changes != nil {
		ev.Changes = make(map[string]FileChanged, len(g.observed.Changes))
		for path, change := range g.observed.Changes {
			ev.Changes[path] = change
		}
	}
	advisory := g.advisory
	g.endLocked(report, exhausted, dir)
	last, endID := g.last, g.endID
	g.mu.Unlock()
	steps := Classify(ExaminedSteps(before, after), ev, tree.Repo, planNames(before, after))
	omitted := max(0, len(steps)-maxRecordSteps)
	if omitted > 0 {
		steps = steps[:maxRecordSteps]
	}
	for i := range steps {
		steps[i] = cutRecord(steps[i])
	}
	changed := make([]string, 0, len(ev.Changes))
	for p := range ev.Changes {
		changed = append(changed, p)
	}
	slices.Sort(changed)
	record := &core.RunRecord{Check: core.RecordCheck{Command: last.Command, Result: last.Result, FailedAttempts: last.FailedAttempts}, Tree: tree.Print, TreeAfter: treeAfter, Changed: changed, OpenSteps: append([]string{}, last.OpenSteps...), Advisory: advisory, Incomplete: ev.Incomplete, StepsOmitted: omitted, Steps: steps}
	g.mu.Lock()
	if g.endID != endID {
		g.mu.Unlock()
		return
	}
	g.record = record
	g.mu.Unlock()
	if g.o.Log != nil {
		data, err := json.Marshal(record)
		if err == nil {
			err = g.o.Log.Append(session.Entry{Kind: session.KindRunRecord, Record: data})
		}
		if err != nil {
			g.notice("Could not save the run record: " + err.Error())
		}
	}
	g.emit(core.Event{Kind: core.EvRunRecord, Record: record})
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
