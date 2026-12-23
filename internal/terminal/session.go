package terminal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const help = `/help                 list commands
/new                  start a new conversation
/resume               list saved conversations of this workspace
/resume ID            show a conversation and continue it
/context [ID]         show what continuing this conversation (or ID) would send
/handoff PROMPT       start a new conversation from a handoff record of this one
/history RUN_ID       show a run's work history
/history --path PATH  show the runs that changed a file
/cd PATH              switch the workspace and start a new conversation; also
                      /workspace PATH. PATH is taken literally (no ~ or $).
/pwd                  show the workspace
/steer MESSAGE        change the working run before its next model request
` + jobHelp + `
/quit                 exit (or Ctrl-D)
A line ending in \ continues on the next line. Ctrl-C interrupts a run.
While a run works, Enter sends the line as a question about the work: it is
answered separately, without tools, and the run is not changed.
A job and a coding turn never share a workspace: while a job runs, a prompt
there is refused and comes back; /cd PATH works in another checkout. Jobs
end with the session.`

// Session is an interactive conversation with Callosum.
type Session struct {
	Transport  Transport
	In         io.Reader
	Out, Err   io.Writer       // answer text; everything else
	Interrupts <-chan struct{} // one value per Ctrl-C
	Budget     Budget          // limits for ordinary turns, not questions or steering
	Choice     Choice          // the model and effort chosen for the session; /model and /effort change it
	Workspace  string          // the starting workspace; empty means the current directory
	Resume     string          // a saved conversation to show and continue
	Input      *Terminal       // the input terminal, or nil for plain line input
	Styled     bool            // Err is a terminal: transient status and dimming
	Color      bool            // dim status and summaries (when Styled)
	// Editor makes the session edit its input itself: In sends the keys
	// of a terminal (Input, which the session switches to raw mode) and
	// Err is a terminal. Input is read and edited while runs work.
	Editor bool
	// OutTerminal means Out is a terminal: its text is shown as Visible
	// shows it. In editor mode, Out is then the same terminal as Err.
	OutTerminal bool
	Width       func() int // the terminal's width in cells; nil means 80
	// Jobs opens the runtime's job manager, on the first job command; nil
	// leaves the job commands unavailable.
	Jobs func(context.Context) (*jobs.Manager, error)

	screen       *screen
	scope        workspace.Scope
	conversation string
	reader       *lineReader
	edit         editState
	jobs         jobState
	skill        string // skill for the next turn only
}

// Run reads prompts until EOF or /quit and returns nil. Cancelling ctx
// stops the current run and returns ctx's error. ErrForcedExit asks the
// owning process to exit without waiting for in-flight work to settle.
func (s *Session) Run(ctx context.Context) (result error) {
	dir := s.Workspace
	if dir == "" {
		dir, _ = os.Getwd()
	}
	scope, err := workspace.Start(dir)
	if err != nil {
		return fmt.Errorf("cannot start in the workspace: %w", err)
	}
	s.scope = scope
	styled := s.Styled || s.Editor
	s.screen = &screen{out: s.Out, err: s.Err, styled: styled, outTerm: s.OutTerminal, color: styled && s.Color, live: s.Editor, outLive: s.Editor && s.OutTerminal, width: s.Width}
	defer s.screen.end()
	s.jobs.wake = make(chan struct{}, 1)
	if s.Editor {
		s.Input.Raw()
		defer s.Input.Restore()
		s.screen.bracketedPaste(true)
		defer s.screen.bracketedPaste(false)
		defer s.screen.end()
	}
	defer func() {
		if !errors.Is(result, ErrForcedExit) {
			s.closeJobs()
		}
	}()
	s.banner()
	if s.Resume != "" {
		if err := s.resume(ctx, s.Resume); err != nil {
			return err
		}
	}
	if s.Editor {
		return s.runEditor(ctx)
	}
	s.reader = newLineReader(s.In)
	for {
		s.jobNotices()
		text, err := s.read(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case strings.HasPrefix(text, "/"):
			if s.command(ctx, text) {
				return nil
			}
		case strings.TrimSpace(text) != "" && s.usable(text):
			s.send(ctx, text)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (s *Session) banner() {
	parts := []string{"callosum", s.scope.Dir()}
	if limits := s.Budget.flags(); len(limits) > 0 {
		parts = append(parts, strings.Join(limits, " "))
	}
	s.screen.line(strings.Join(append(parts, "/help lists commands"), " · "), true)
}

// where describes the workspace, and says so if it can no longer be used.
func (s *Session) where() string {
	text := "workspace " + s.scope.Dir()
	if err := s.scope.Check(); err != nil {
		text += " · " + stale(s.scope.Dir(), err)
	}
	return text
}

// stale explains a workspace whose path no longer names the directory
// the session chose, and how to use what it names now.
func stale(dir string, err error) string {
	return fmt.Sprintf("%s; runs and inspections there are refused until /cd %s chooses what it names now", err, dir)
}

// usable reports whether the workspace may be used for text; if not, it
// gives text back unsent. A workspace whose path came to name another
// directory is refused rather than used.
func (s *Session) usable(text string) bool {
	err := s.scope.Check()
	if err == nil {
		return true
	}
	s.unsent(text, "cannot use the workspace: "+stale(s.scope.Dir(), err))
	return false
}

// switchTo makes path the workspace of later turns and inspections, if
// nothing is in flight and path is a usable directory. The conversation
// does not carry over.
func (s *Session) switchTo(name, path, text string) {
	if s.busy() {
		s.unsent(text, name+" waits until nothing is in flight: interrupt the run first (Ctrl-C)")
		return
	}
	c, err := s.scope.Switch(path)
	if err != nil {
		s.unsent(text, "cannot switch the workspace: "+err.Error()+"; still in "+s.scope.Dir())
		return
	}
	if !c.Moved {
		s.screen.line("already in "+s.where(), true)
		return
	}
	s.scope = c.Scope
	s.changeConversation("")
	s.screen.line("workspace "+s.scope.Dir()+" · new conversation; the next prompt starts it", false)
}

func (s *Session) prompt(first bool) {
	if s.Input == nil {
		return
	}
	if !first {
		s.screen.prompt("... ")
		return
	}
	s.screen.prompt(s.screen.dim(s.idleLabel()) + " > ")
}

// idleLabel names the conversation, in the idle prompt.
func (s *Session) idleLabel() string {
	if s.conversation == "" {
		return "new"
	}
	return s.conversation[:min(6, len(s.conversation))]
}

// read returns the next input: a line, or lines joined by a trailing
// backslash. Ctrl-C at the prompt discards what was typed and prompts
// again.
func (s *Session) read(ctx context.Context) (string, error) {
	var parts []string
	for {
		s.prompt(len(parts) == 0)
		line, err := s.reader.next(ctx, s.Interrupts)
		switch {
		case errors.Is(err, errInterrupted):
			s.screen.line("(Ctrl-D or /quit exits)", true)
			parts = nil
			continue
		case err != nil && (line == "" || !errors.Is(err, io.EOF)):
			return "", err
		}
		if s.Input != nil {
			s.screen.typed()
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if cont, ok := strings.CutSuffix(line, `\`); ok && err == nil {
			parts = append(parts, cont)
			continue
		}
		return strings.Join(append(parts, line), "\n"), nil
	}
}

// command runs a slash command and reports whether the session ends.
func (s *Session) command(ctx context.Context, text string) bool {
	fields := strings.Fields(text)
	switch name, args := fields[0], fields[1:]; {
	case name == "/quit" && len(args) == 0:
		return true
	case name == "/help" && len(args) == 0:
		s.screen.line(help+settingsHelp, false)
	case name == "/new" && len(args) == 0:
		s.changeConversation("")
		s.screen.line("new conversation; the next prompt starts it", true)
	case name == "/resume" && len(args) == 0:
		s.inspect(ctx, text, Inspection{})
	case name == "/resume" && len(args) == 1:
		// A stale workspace gives the line back, as for every refused line.
		if !s.usable(text) {
			break
		}
		if err := s.resume(ctx, args[0]); err != nil {
			s.screen.line("callosum: "+err.Error(), false)
		}
	case name == "/history" && len(args) == 1 && args[0] != "--path":
		s.inspect(ctx, text, Inspection{Run: args[0]})
	case name == "/history" && len(args) == 2 && args[0] == "--path":
		s.inspect(ctx, text, Inspection{Path: args[1]})
	case name == "/context" && len(args) <= 1:
		id := s.conversation
		if len(args) == 1 {
			id = args[0]
		}
		if id == "" {
			s.unsent(text, "no conversation yet: /context measures the current conversation, or /context ID a saved one")
			break
		}
		s.inspect(ctx, text, Inspection{Conversation: id, Context: true})
	case name == "/handoff" && len(args) > 0:
		s.handoff(ctx, text, strings.TrimSpace(text[len(name):]))
	case name == "/steer":
		s.steer(ctx, text)
	case name == "/jobs" || name == "/job":
		s.jobCommand(ctx, text)
	case name == "/cd" || name == "/workspace":
		// The path is the rest of the line, as typed: never split or expanded.
		s.switchTo(name, strings.TrimSpace(text[len(name):]), text)
	case name == "/pwd" && len(args) == 0:
		s.screen.line(s.where(), false)
	case s.settingsCommand(ctx, name, args, text):
	default:
		s.screen.line(fmt.Sprintf("unknown command %s; nothing was sent (/help lists commands)", text), false)
	}
	return false
}

// handoff sends prompt as the first turn of a new conversation that starts
// from a handoff record of the current one, if nothing is in flight.
func (s *Session) handoff(ctx context.Context, text, prompt string) {
	switch {
	case s.busy():
		s.unsent(text, "/handoff waits until nothing is in flight: interrupt the run first (Ctrl-C)")
		return
	case s.conversation == "":
		s.unsent(text, "no conversation yet: /handoff starts a new conversation from the current one")
		return
	case !s.usable(text):
		return
	}
	w := s.startTurn(ctx, Turn{Prompt: prompt, HandoffOf: s.conversation, Budget: s.Budget, Workspace: s.scope.Dir()})
	if s.Editor {
		s.edit.work = w
		return
	}
	s.follow(ctx, w)
}

// inspect shows saved work of the workspace for the command text.
func (s *Session) inspect(ctx context.Context, text string, what Inspection) {
	if !s.usable(text) {
		return
	}
	if err := s.Transport.Inspect(ctx, s.scope.Dir(), what, s.screen.writer(s.Out), s.screen.writer(s.Err)); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
	}
}

// resume shows a saved conversation and makes it the current one.
func (s *Session) resume(ctx context.Context, id string) error {
	if err := s.scope.Check(); err != nil {
		return fmt.Errorf("cannot resume %s: %w", id, err)
	}
	if err := s.Transport.Inspect(ctx, s.scope.Dir(), Inspection{Conversation: id}, s.screen.writer(s.Out), s.screen.writer(s.Err)); err != nil {
		return err
	}
	s.changeConversation(id)
	s.screen.line("continuing conversation "+id, true)
	return nil
}

// changeConversation handles explicit navigation, not a run being accepted.
// A pending choice for one conversation cannot redirect another.
func (s *Session) changeConversation(id string) {
	if s.conversation != "" && s.conversation != id {
		s.Choice.Upstream, s.Choice.Model = "", ""
	}
	s.conversation = id
}

// progress is what the status line shows about a working run.
type progress struct {
	start    time.Time
	request  int
	tool     string
	stopping bool
	run      string // the run's ID, once reported
}

// parts are the parts of the status: the state with the elapsed time,
// then the current tool or request, if any.
func (p progress) parts() []string {
	state := "working"
	if p.stopping {
		state = "stopping"
	}
	parts := []string{fmt.Sprintf("%s %s", state, time.Since(p.start).Truncate(time.Second))}
	switch {
	case p.tool != "":
		parts = append(parts, "tool "+p.tool)
	case p.request > 0:
		parts = append(parts, fmt.Sprintf("request %d", p.request))
	}
	return parts
}

// work is a turn being sent.
type work struct {
	prompt string
	cancel context.CancelCauseFunc
	events chan Event
	done   chan sent
	p      progress
}

type sent struct {
	res Result
	err error
}

// start sends prompt as the session's next turn.
func (s *Session) start(ctx context.Context, prompt string) *work {
	return s.startTurn(ctx, Turn{Prompt: prompt, Conversation: s.conversation, Budget: s.Budget, Workspace: s.scope.Dir()})
}

// startTurn sends turn.
func (s *Session) startTurn(ctx context.Context, turn Turn) *work {
	run, cancel := context.WithCancelCause(ctx)
	turn = s.choose(turn)
	w := &work{prompt: turn.Prompt, cancel: cancel, events: make(chan Event), done: make(chan sent, 1), p: progress{start: time.Now()}}
	done := s.edit.done
	go func() {
		res, err := s.Transport.Send(run, turn, func(e Event) {
			select {
			case w.events <- e:
			case <-done:
			}
		})
		w.done <- sent{res, err}
	}()
	return w
}

// send runs one turn and renders it until it ends.
func (s *Session) send(ctx context.Context, prompt string) {
	s.follow(ctx, s.start(ctx, prompt))
}

// follow renders work until it ends.
func (s *Session) follow(ctx context.Context, w *work) {
	defer w.cancel(nil)
	var tick <-chan time.Time
	if s.Styled {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	s.screen.showStatus(w.p.parts()...)
	stopped := ctx.Done()
	for {
		select {
		case e := <-w.events:
			s.render(e, &w.p)
		case d := <-w.done:
			s.finish(d.res, d.err)
			return
		case <-s.Interrupts:
			if w.p.stopping {
				s.screen.line(stillStopping, true)
				break
			}
			w.p.stopping = true
			w.cancel(ErrInterruptRun)
			s.screen.line("interrupting the run", true)
		case <-stopped:
			stopped = nil
			w.p.stopping = true
			w.cancel(nil)
		case <-tick:
		}
		s.screen.showStatus(w.p.parts()...)
	}
}

const stillStopping = "still stopping: the run ends once its cancellation is recorded and its tools have stopped"

func (s *Session) render(e Event, p *progress) {
	switch e.Kind {
	case EventText:
		s.screen.text(e.Text)
	case EventNotice:
		s.screen.breakAnswer()
		s.screen.line(e.Text, false)
	case EventProgress:
		if e.Conversation != "" {
			s.conversation = e.Conversation
		}
		if e.Run != "" {
			p.run = e.Run
		}
		if e.Request > 0 {
			p.request = e.Request
		}
		if e.Tool != "" {
			p.tool = e.Tool
			if e.Outcome != "" {
				p.tool = ""
				s.screen.breakAnswer()
				// Marked apart from answer text also without color; an
				// operation that needs attention is not dimmed.
				ended, fine := toolEnd(e)
				s.screen.line(fmt.Sprintf("· tool %s %s", e.Tool, ended), fine)
			}
		}
	}
}

// toolEnd words how a finished tool operation ended and reports whether
// it went as expected. A shell command that reported how it ended is
// described by that, not by the tool's outcome: a failing check exits 1
// and a passing one 0, though both are "ok"; a timeout is an "error".
func toolEnd(e Event) (string, bool) {
	switch {
	case e.ShellStatus == "exited" && e.ExitCode != nil:
		return fmt.Sprintf("exit %d", *e.ExitCode), e.Outcome == "ok" && *e.ExitCode == 0
	case e.ShellStatus != "":
		return strings.ReplaceAll(e.ShellStatus, "_", " "), false
	}
	return e.Outcome, e.Outcome == "ok"
}

func (s *Session) finish(r Result, err error) {
	s.screen.endAnswer()
	if err != nil {
		s.screen.line("callosum: "+err.Error(), false)
		return
	}
	if r.Conversation != "" {
		s.conversation = r.Conversation
		// The runtime saved the accepted target. Do not send it again as
		// an override, including after /resume or /new.
		s.Choice.Upstream, s.Choice.Model = "", ""
	}
	// A run that did not complete is not dimmed: it needs attention.
	s.screen.line(summary(r), r.Outcome == "completed")
}

// summary is the line that reports how a run ended.
func summary(r Result) string {
	if r.Outcome == "" {
		return "no run reported"
	}
	return strings.Join([]string{r.Outcome, short(r.Elapsed), "tokens " + r.Tokens, "run " + r.Run}, " · ")
}

var errInterrupted = errors.New("interrupted")

// lineReader reads lines from in only when asked, so that nothing is read
// from a terminal while a run works: the terminal then discards that input.
type lineReader struct {
	want  chan struct{}
	lines chan readLine
	asked bool
	err   error // the reader stopped with err
}

type readLine struct {
	text string
	err  error
}

func newLineReader(in io.Reader) *lineReader {
	r := &lineReader{want: make(chan struct{}), lines: make(chan readLine)}
	go func() {
		br := bufio.NewReader(in)
		for range r.want {
			text, err := br.ReadString('\n')
			r.lines <- readLine{text, err}
			if err != nil {
				return
			}
		}
	}()
	return r
}

// next returns the next line. A read in progress continues across an
// interrupt or a cancelled ctx and serves the next call.
func (r *lineReader) next(ctx context.Context, interrupts <-chan struct{}) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	if !r.asked {
		r.want <- struct{}{}
		r.asked = true
	}
	select {
	case l := <-r.lines:
		r.asked, r.err = false, l.err
		return l.text, l.err
	case <-interrupts:
		return "", errInterrupted
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
