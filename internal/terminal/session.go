package terminal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const help = `/help                 list commands
/new                  start a new conversation
/resume               list saved conversations of this workspace
/resume ID            show a conversation and continue it
/history RUN_ID       show a run's work history
/history --path PATH  show the runs that changed a file
/quit                 exit (or Ctrl-D)
A line ending in \ continues on the next line. Ctrl-C interrupts a run.`

// Session is an interactive conversation with Callosum.
type Session struct {
	Transport  Transport
	In         io.Reader
	Out, Err   io.Writer       // answer text; everything else
	Interrupts <-chan struct{} // one value per Ctrl-C
	Access     Access
	Workspace  string
	Resume     string    // a saved conversation to show and continue
	Input      *Terminal // the input terminal, or nil for plain line input
	Styled     bool      // Err is a terminal: transient status and dimming
	Color      bool      // dim status and summaries (when Styled)

	screen       *screen
	conversation string
	reader       *lineReader
}

// Run reads prompts until EOF or /quit and returns nil. Cancelling ctx
// stops the current run and returns ctx's error. Any other error means
// the session could not start.
func (s *Session) Run(ctx context.Context) error {
	s.screen = &screen{out: s.Out, err: s.Err, styled: s.Styled, color: s.Styled && s.Color}
	defer s.screen.end()
	s.reader = newLineReader(s.In)
	s.banner()
	if s.Resume != "" {
		if err := s.resume(ctx, s.Resume); err != nil {
			return err
		}
	}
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

func (s *Session) banner() {
	access := string(s.Access)
	if s.Access == AccessNone {
		access = "no tools"
	}
	s.screen.line(fmt.Sprintf("callosum-tui · %s · %s · /help lists commands", s.Workspace, access), true)
	if s.Access == AccessNative {
		s.screen.line("warning: every run may execute any shell command as your OS user, including outside this directory", false)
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
	access := string(s.Access)
	if s.Access == AccessNone {
		access = "no tools"
	}
	marker := "new"
	if s.conversation != "" {
		marker = s.conversation[:min(6, len(s.conversation))]
	}
	s.screen.prompt(s.screen.dim("("+access+") "+marker) + " > ")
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
			s.screen.line("callosum-tui: "+err.Error(), false)
		}
	case name == "/history" && len(args) > 0:
		s.inspect(ctx, append([]string{"history"}, args...)...)
	default:
		s.screen.line(fmt.Sprintf("unknown command %s; nothing was sent (/help lists commands)", text), false)
	}
	return false
}

func (s *Session) inspect(ctx context.Context, args ...string) {
	if err := s.Transport.Inspect(ctx, s.screen.writer(s.Out), s.screen.writer(s.Err), args...); err != nil {
		s.screen.line("callosum-tui: "+err.Error(), false)
	}
}

// resume shows a saved conversation and makes it the current one.
func (s *Session) resume(ctx context.Context, id string) error {
	if err := s.Transport.Inspect(ctx, s.screen.writer(s.Out), s.screen.writer(s.Err), "resume", id); err != nil {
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

// send runs one turn and renders it until it ends.
func (s *Session) send(ctx context.Context, prompt string) {
	s.Input.Quiet()
	defer s.Input.Ready()
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan Event)
	type sent struct {
		res Result
		err error
	}
	done := make(chan sent, 1)
	turn := Turn{Prompt: prompt, Conversation: s.conversation, Access: s.Access}
	go func() {
		res, err := s.Transport.Send(run, turn, func(e Event) { events <- e })
		done <- sent{res, err}
	}()
	var tick <-chan time.Time
	if s.Styled {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	p := progress{start: time.Now()}
	s.screen.showStatus(p.String())
	stopped := ctx.Done()
	for {
		select {
		case e := <-events:
			s.render(e, &p)
		case d := <-done:
			s.finish(d.res, d.err)
			return
		case <-s.Interrupts:
			if p.stopping {
				s.screen.line("still stopping; the command is killed if it does not stop within the grace period", true)
				break
			}
			p.stopping = true
			cancel()
			s.screen.line("interrupting the run", true)
		case <-stopped:
			stopped = nil
			p.stopping = true
			cancel()
		case <-tick:
		}
		s.screen.showStatus(p.String())
	}
}

func (s *Session) render(e Event, p *progress) {
	switch e.Kind {
	case EventText:
		s.screen.text(e.Text)
	case EventNotice:
		s.screen.line(e.Text, false)
	case EventProgress:
		if e.Conversation != "" {
			s.conversation = e.Conversation
		}
		if e.Request > 0 {
			p.request = e.Request
		}
		if e.Tool != "" {
			p.tool = e.Tool
			if e.Outcome != "" {
				p.tool = ""
				s.screen.line(fmt.Sprintf("tool %s %s", e.Tool, e.Outcome), true)
			}
		}
	}
}

func (s *Session) finish(r Result, err error) {
	if err != nil {
		s.screen.line("callosum-tui: "+err.Error(), false)
		return
	}
	if r.Conversation != "" {
		s.conversation = r.Conversation
	}
	if r.Killed {
		s.screen.line("the command did not stop within the grace period and was killed; the next prompt reports the run through recovery", false)
	}
	var summary string
	switch {
	case r.Outcome != "":
		summary = strings.Join([]string{r.Outcome, short(r.Elapsed), "tokens " + r.Tokens, "run " + r.Run}, " · ")
	case r.Killed:
		summary = "killed"
	default:
		summary = fmt.Sprintf("no run reported, exit status %d", r.ExitCode)
	}
	s.screen.line(summary, true)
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
