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

	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const help = `/help                 list commands
/new                  start a new conversation
/resume               list saved conversations of this workspace
/resume ID            show a conversation and continue it
/history RUN_ID       show a run's work history
/history --path PATH  show the runs that changed a file
/cd PATH              switch the workspace and start a new conversation; also
                      /workspace PATH. PATH is taken literally (no ~ or $).
                      allow-write and allow-native apply only where the
                      session started; elsewhere runs are read-only
/pwd                  show the workspace and its access
/steer MESSAGE        change the working run before its next model request
/quit                 exit (or Ctrl-D)
A line ending in \ continues on the next line. Ctrl-C interrupts a run.
While a run works, Enter sends the line as a question about the work: it is
answered separately, without tools, and the run is not changed.`

// Session is an interactive conversation with Callosum.
type Session struct {
	Transport  Transport
	In         io.Reader
	Out, Err   io.Writer       // answer text; everything else
	Interrupts <-chan struct{} // one value per Ctrl-C
	Access     Access          // granted at start, for Workspace only
	Budget     Budget          // limits for ordinary turns, not questions or steering
	Workspace  string          // the starting workspace; empty means the current directory
	Resume     string          // a saved conversation to show and continue
	Input      *Terminal       // the input terminal, or nil for plain line input
	Styled     bool            // Err is a terminal: transient status and dimming
	Color      bool            // dim status and summaries (when Styled)
	// Editor makes the session edit its input itself: In sends the keys
	// of a terminal (Input, which the session switches to raw mode) and
	// Err is a terminal. Input is read and edited while runs work.
	Editor      bool
	OutTerminal bool       // in editor mode, Out is the same terminal as Err
	Width       func() int // the terminal's width in cells; nil means 80

	screen       *screen
	scope        workspace.Scope
	conversation string
	reader       *lineReader
	edit         editState
}

// Run reads prompts until EOF or /quit and returns nil. Cancelling ctx
// stops the current run and returns ctx's error. Any other error means
// the session could not start.
func (s *Session) Run(ctx context.Context) error {
	dir := s.Workspace
	if dir == "" {
		dir, _ = os.Getwd()
	}
	scope, err := workspace.Start(dir, s.Access)
	if err != nil {
		return fmt.Errorf("cannot start in the workspace: %w", err)
	}
	s.scope = scope
	styled := s.Styled || s.Editor
	s.screen = &screen{out: s.Out, err: s.Err, styled: styled, color: styled && s.Color, live: s.Editor, outLive: s.Editor && s.OutTerminal, width: s.Width}
	defer s.screen.end()
	if s.Editor {
		s.Input.Raw()
		defer s.Input.Restore()
		s.screen.bracketedPaste(true)
		defer s.screen.bracketedPaste(false)
		defer s.screen.end()
	}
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
		case strings.TrimSpace(text) != "":
			s.send(ctx, text)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (s *Session) access() string {
	return label(s.scope.Grant())
}

func label(g Access) string {
	if g == AccessNone {
		return "no tools"
	}
	return string(g)
}

func (s *Session) banner() {
	parts := []string{"callosum", s.scope.Dir(), s.access()}
	if limits := s.Budget.flags(); len(limits) > 0 {
		parts = append(parts, strings.Join(limits, " "))
	}
	s.screen.line(strings.Join(append(parts, "/help lists commands"), " · "), true)
	s.nativeWarning()
}

func (s *Session) nativeWarning() {
	if s.scope.Grant() == AccessNative {
		s.screen.line("warning: every run may execute any shell command as your OS user, including outside this directory", false)
	}
}

// where describes the workspace and the access runs get there.
func (s *Session) where() string {
	text := "workspace " + s.scope.Dir() + " · " + s.access()
	switch {
	case s.scope.Lowered() && s.scope.Displaced():
		text += fmt.Sprintf(" (%s applies only to the directory the session started in, and %s no longer names it)", label(s.scope.Granted()), s.scope.Origin())
	case s.scope.Lowered():
		text += fmt.Sprintf(" (%s applies only in %s)", label(s.scope.Granted()), s.scope.Origin())
	}
	return text
}

// switchTo makes path the workspace of later turns and inspections, if
// nothing is in flight and path is a usable directory. The conversation
// does not carry over, and the grant follows the scope's policy.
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
	s.scope, s.conversation = c.Scope, ""
	s.screen.line("workspace "+s.scope.Dir()+" · "+s.access()+" · new conversation; the next prompt starts it", false)
	switch {
	case s.scope.Lowered() && s.scope.Displaced():
		s.screen.line(fmt.Sprintf("runs here are read-only: %s no longer names the directory the session started in, and %s was granted for that directory only", s.scope.Origin(), s.scope.Granted()), false)
	case c.Lowered:
		s.screen.line(fmt.Sprintf("runs here are read-only: %s was granted for %s; switching back restores it", s.scope.Granted(), s.scope.Origin()), false)
	case c.Restored:
		s.screen.line(fmt.Sprintf("back where the session started: runs have %s again", s.scope.Granted()), false)
		s.nativeWarning()
	}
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

// idleLabel names the access and the conversation, in the idle prompt.
func (s *Session) idleLabel() string {
	marker := "new"
	if s.conversation != "" {
		marker = s.conversation[:min(6, len(s.conversation))]
	}
	return "(" + s.access() + ") " + marker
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
		s.screen.line(help, false)
	case name == "/new" && len(args) == 0:
		s.conversation = ""
		s.screen.line("new conversation; the next prompt starts it", true)
	case name == "/resume" && len(args) == 0:
		s.inspect(ctx, "resume")
	case name == "/resume" && len(args) == 1:
		if err := s.resume(ctx, args[0]); err != nil {
			s.screen.line("callosum: "+err.Error(), false)
		}
	case name == "/history" && len(args) > 0:
		s.inspect(ctx, append([]string{"history"}, args...)...)
	case name == "/steer":
		s.steer(ctx, text)
	case name == "/cd" || name == "/workspace":
		// The path is the rest of the line, as typed: never split or expanded.
		s.switchTo(name, strings.TrimSpace(text[len(name):]), text)
	case name == "/pwd" && len(args) == 0:
		s.screen.line(s.where(), false)
	default:
		s.screen.line(fmt.Sprintf("unknown command %s; nothing was sent (/help lists commands)", text), false)
	}
	return false
}

func (s *Session) inspect(ctx context.Context, args ...string) {
	if err := s.Transport.Inspect(ctx, s.scope.Dir(), s.screen.writer(s.Out), s.screen.writer(s.Err), args...); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
	}
}

// resume shows a saved conversation and makes it the current one.
func (s *Session) resume(ctx context.Context, id string) error {
	if err := s.Transport.Inspect(ctx, s.scope.Dir(), s.screen.writer(s.Out), s.screen.writer(s.Err), "resume", id); err != nil {
		return err
	}
	s.conversation = id
	s.screen.line("continuing conversation "+id, true)
	return nil
}

// progress is what the status line shows about a working run.
type progress struct {
	start    time.Time
	request  int
	tool     string
	stopping bool
	run      string // the run's ID, once reported
}

func (p progress) String() string {
	state := "working"
	if p.stopping {
		state = "stopping"
	}
	text := fmt.Sprintf("%s %s", state, time.Since(p.start).Truncate(time.Second))
	if p.tool != "" {
		return text + " · tool " + p.tool
	}
	if p.request > 0 {
		return text + fmt.Sprintf(" · request %d", p.request)
	}
	return text
}

// work is a turn being sent.
type work struct {
	prompt string
	cancel context.CancelFunc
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
	run, cancel := context.WithCancel(ctx)
	w := &work{prompt: prompt, cancel: cancel, events: make(chan Event), done: make(chan sent, 1), p: progress{start: time.Now()}}
	turn := Turn{Prompt: prompt, Conversation: s.conversation, Access: s.scope.Grant(), Budget: s.Budget, Workspace: s.scope.Dir()}
	go func() {
		res, err := s.Transport.Send(run, turn, func(e Event) { w.events <- e })
		w.done <- sent{res, err}
	}()
	return w
}

// send runs one turn and renders it until it ends.
func (s *Session) send(ctx context.Context, prompt string) {
	w := s.start(ctx, prompt)
	defer w.cancel()
	var tick <-chan time.Time
	if s.Styled {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	s.screen.showStatus(w.p.String())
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
			w.cancel()
			s.screen.line("interrupting the run", true)
		case <-stopped:
			stopped = nil
			w.p.stopping = true
			w.cancel()
		case <-tick:
		}
		s.screen.showStatus(w.p.String())
	}
}

const stillStopping = "still stopping; the command is killed if it does not stop within the grace period"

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
				s.screen.line(fmt.Sprintf("tool %s %s", e.Tool, e.Outcome), true)
			}
		}
	}
}

func (s *Session) finish(r Result, err error) {
	s.screen.endAnswer()
	if err != nil {
		s.screen.line("callosum: "+err.Error(), false)
		return
	}
	if r.Conversation != "" {
		s.conversation = r.Conversation
	}
	if r.Killed {
		s.screen.line("the command did not stop within the grace period and was killed; the next prompt reports the run through recovery", false)
	}
	s.screen.line(summary(r), true)
}

// summary is the line that reports how a run ended.
func summary(r Result) string {
	switch {
	case r.Outcome != "":
		return strings.Join([]string{r.Outcome, short(r.Elapsed), "tokens " + r.Tokens, "run " + r.Run}, " · ")
	case r.Killed:
		return "killed"
	default:
		return fmt.Sprintf("no run reported, exit status %d", r.ExitCode)
	}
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
