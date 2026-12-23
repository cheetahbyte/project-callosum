package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/terminal/lineedit"
)

// maxQuestions is how many questions about a working run may be in flight.
const maxQuestions = 4

// ErrForcedExit means the user chose to leave before cancellation settled.
var ErrForcedExit = errors.New("terminal left before cancellation settled")

const interruptGrace = 2 * time.Second

// editState is the state of a session in editor mode.
type editState struct {
	editor     *lineedit.Editor
	work       *work                           // the working run, or nil
	asked      map[int]context.CancelCauseFunc // questions in flight
	answers    chan answer
	next       int  // the next question's key in asked
	stopping   bool // an interrupt is stopping what is in flight
	stopAt     time.Time
	completion *palette
	query      string
	done       <-chan struct{}
	panel      *editorPanel
}

// answer is how a question about the working run ended.
type answer struct {
	key      int
	question string
	text     string
	notices  []string
	res      Result
	err      error
}

// keys is input read from the terminal: one read, or the error that ended
// reading.
type keys struct {
	data []byte
	err  error
}

// readKeys reads in until it fails or done is closed. Each read is one
// value, so a line end followed by more input in the same read is pasted.
func readKeys(in io.Reader, done <-chan struct{}) <-chan keys {
	ch := make(chan keys)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := in.Read(buf)
			k := keys{data: append([]byte(nil), buf[:n]...), err: err}
			select {
			case ch <- k:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func (s *Session) busy() bool { return s.edit.work != nil || len(s.edit.asked) > 0 }

// runEditor is the session loop in editor mode: it reads and edits input
// all the time, also while a run and questions about it are in flight.
func (s *Session) runEditor(ctx context.Context) error {
	s.edit = editState{editor: lineedit.New(), asked: map[int]context.CancelCauseFunc{}, answers: make(chan answer)}
	s.edit.editor.EnableAxonKeys()
	s.edit.editor.SetCompletion(func(text string) bool {
		p := commandCompletion(text)
		return p != nil && len(p.matches) > 0
	})
	done := make(chan struct{})
	defer close(done)
	defer s.dismissPanel()
	s.edit.done = done
	input := readKeys(s.In, done)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	stopped := ctx.Done()
	var ending bool // stop what is in flight, then return result
	var result error
	for {
		if ending && !s.busy() {
			return result
		}
		s.jobNotices()
		s.draw()
		var events <-chan Event
		var finished <-chan sent
		if w := s.edit.work; w != nil {
			events, finished = w.events, w.done
		}
		select {
		case result := <-s.panelLoaded():
			s.finishPanelLoad(result)
		case k := <-input:
			quit, force := s.feed(ctx, k.data)
			if force {
				return ErrForcedExit
			}
			if quit || k.err != nil {
				input, ending = nil, true
				s.cancelAll(nil)
			}
			if k.err != nil && !errors.Is(k.err, io.EOF) {
				result = k.err
			}
		case e := <-events:
			s.render(e, &s.edit.work.p)
		case d := <-finished:
			s.ended(d)
		case a := <-s.edit.answers:
			s.answered(a)
		case <-s.Interrupts:
			if s.interrupt() {
				return ErrForcedExit
			}
		case <-s.jobs.wake:
			// A job of the session ended; the loop shows it.
		case <-stopped:
			stopped, input, ending, result = nil, nil, true, ctx.Err()
			s.cancelAll(nil)
		case <-ticker.C:
		}
		if !s.busy() {
			s.edit.stopping = false
		}
	}
}

// draw shows the live region for the current state.
func (s *Session) draw() {
	label := s.idleLabel()
	var status []string
	// The state first, then the keys by how much they matter: on a narrow
	// terminal, the hints that do not fit are left out.
	switch w := s.edit.work; {
	case w != nil:
		label = "question about the work (does not change it)"
		status = append(w.p.parts(), s.pending(), "Ctrl-C interrupts", "Enter asks", "/steer changes it")
	case len(s.edit.asked) > 0:
		state := "answering"
		if s.edit.stopping {
			state = "stopping"
		}
		status = []string{state, s.pending(), "Ctrl-C cancels"}
	}
	if s.edit.stopping && time.Since(s.edit.stopAt) >= interruptGrace {
		status = append([]string{"Ctrl-C again to exit"}, status...)
	}
	if p := s.edit.panel; p != nil {
		s.screen.draw(status, p.title, p.input.View, p.rows()...)
		return
	}
	var menu []string
	if p := s.completion(s.edit.editor.Text()); p != nil {
		menu = p.lines(4)
	}
	if strings.ContainsRune(s.edit.editor.Text(), '\n') {
		s.screen.drawFrame(status, label, func(width int) ([]string, int, int) {
			return s.edit.editor.Frame(width, 4)
		}, menu...)
		return
	}
	s.screen.draw(status, label, s.edit.editor.View, menu...)
}

func (s *Session) completion(draft string) *palette {
	if draft != s.edit.query {
		s.edit.query = draft
		s.edit.completion = commandCompletion(draft)
	}
	return s.edit.completion
}

func (s *Session) pending() string {
	switch n := len(s.edit.asked); n {
	case 0:
		return ""
	case 1:
		return "1 question pending"
	default:
		return fmt.Sprintf("%d questions pending", n)
	}
}

// feed edits input and acts on what the user asked for; it reports
// whether the session ends.
func (s *Session) feed(ctx context.Context, data []byte) (quit, force bool) {
	if s.edit.panel != nil {
		return false, s.feedPanel(ctx, data)
	}
	for _, e := range s.edit.editor.Feed(data) {
		switch e.Kind {
		case lineedit.Complete, lineedit.CompletionUp, lineedit.CompletionDown:
			s.completeCommand(e)
		case lineedit.Submit:
			if s.submit(ctx, e.Text) {
				return true, false
			}
		case lineedit.Interrupt:
			if s.interrupt() {
				return true, true
			}
		case lineedit.EOF:
			if !s.busy() {
				return true, false
			}
			s.screen.line("Ctrl-D exits only when nothing is in flight: interrupt the run first (Ctrl-C)", false)
		case lineedit.Search:
			s.openPanel("Search transcript")
		case lineedit.Dismiss:
		case lineedit.Truncated:
			s.screen.line(fmt.Sprintf("input beyond %d KiB was not accepted", lineedit.Limit>>10), false)
		}
	}
	return false, false
}

func (s *Session) completeCommand(e lineedit.Event) {
	p := s.completion(e.Text)
	if p == nil {
		return
	}
	if e.Kind == lineedit.Complete {
		if item, ok := p.current(); ok && s.edit.editor.Text() == e.Text {
			s.edit.editor.Set(item.value)
		}
		return
	}
	delta := 1
	if e.Kind == lineedit.CompletionUp {
		delta = -1
	}
	p.move(delta)
}

// submit acts on a submitted message; it reports whether the session ends.
func (s *Session) submit(ctx context.Context, text string) bool {
	s.edit.editor.Remember(text)
	switch {
	case s.edit.stopping && s.busy():
		s.unsent(text, "cancellation is still pending")
	case isSteer(text):
		s.echo("steering", strings.TrimSpace(strings.TrimPrefix(text, "/steer")))
		s.steer(ctx, text)
	case strings.HasPrefix(text, "/"):
		s.echo("command", text)
		return s.editorCommand(ctx, text)
	case s.edit.work != nil:
		s.echo("question about the work", text)
		s.ask(ctx, text)
	case len(s.edit.asked) > 0:
		s.echo("prompt", text)
		s.unsent(text, "questions about the last run are still being answered; send it again when they end, so that it runs as an ordinary turn")
	default:
		s.echo("prompt", text)
		if s.usable(text) {
			s.edit.work = s.start(ctx, text)
		}
	}
	return false
}

// echo writes a submitted message as a permanent line, labeled with what
// it is sent as.
func (s *Session) echo(kind, text string) {
	s.screen.line(">> "+kind+": "+strings.ReplaceAll(text, "\n", "\n   "), false)
}

// unsent says why text was not sent and gives it back: into the editor if
// that is empty, else to the history, where Up recalls it.
func (s *Session) unsent(text, why string) {
	s.screen.line(why+"; nothing was sent", false)
	switch ed := s.edit.editor; {
	case ed == nil:
	case ed.Text() == "":
		ed.Set(text)
	default:
		ed.Remember(text)
	}
}

func isSteer(text string) bool {
	rest, ok := strings.CutPrefix(text, "/steer")
	return ok && (rest == "" || strings.TrimLeft(rest, " \t\n") != rest)
}

// editorCommand runs a slash command; while something is in flight, those
// that would leave it are refused.
func (s *Session) editorCommand(ctx context.Context, text string) bool {
	fields := strings.Fields(text)
	name, args := fields[0], fields[1:]
	if s.pickerCommand(ctx, name, args) {
		return false
	}
	leaves := (name == "/new" || name == "/quit") && len(args) == 0 || name == "/resume" && len(args) == 1
	if leaves && s.busy() {
		s.unsent(text, name+" waits until nothing is in flight: interrupt the run first (Ctrl-C)")
		return false
	}
	return s.command(ctx, text)
}

// ask sends text as a question about the working run: a contextual
// follow-up to its conversation, without tools.
func (s *Session) ask(ctx context.Context, text string) {
	switch {
	case s.edit.work.p.run == "" || s.conversation == "":
		s.unsent(text, "the working run has not reported its conversation yet, so a question about it cannot be sent")
		return
	case len(s.edit.asked) >= maxQuestions:
		s.unsent(text, fmt.Sprintf("%d questions are already being answered", maxQuestions))
		return
	}
	qctx, cancel := context.WithCancelCause(ctx)
	key := s.edit.next
	s.edit.next++
	s.edit.asked[key] = cancel
	turn := Turn{Prompt: text, Conversation: s.conversation, FollowUpRun: s.edit.work.p.run, Workspace: s.scope.Dir()}
	answers, done := s.edit.answers, s.edit.done
	go func() {
		a := answer{key: key, question: text}
		var b strings.Builder
		a.res, a.err = s.Transport.Send(qctx, turn, func(e Event) {
			switch e.Kind {
			case EventText:
				b.WriteString(e.Text)
			case EventNotice:
				a.notices = append(a.notices, e.Text)
			case EventProgress:
				// Side-run progress does not change the working run.
			}
		})
		a.text = b.String()
		select {
		case answers <- a:
		case <-done:
		}
	}()
}

// answered shows a question's answer as one block.
func (s *Session) answered(a answer) {
	s.edit.asked[a.key](nil)
	delete(s.edit.asked, a.key)
	question := []rune(strings.ReplaceAll(a.question, "\n", " "))
	if len(question) > 40 {
		question = append(question[:39], '…')
	}
	s.screen.line(fmt.Sprintf("answer to the question %q (the working run was not changed):", string(question)), false)
	for _, n := range a.notices {
		s.screen.line(n, false)
	}
	if text := strings.TrimRight(a.text, "\n"); text != "" {
		s.screen.line(text, false)
	}
	if a.err != nil {
		if errors.Is(a.err, ErrUnsendable) {
			s.unsent(a.question, "the question could not be sent")
		} else {
			s.screen.line("callosum: "+a.err.Error(), false)
		}
		return
	}
	s.screen.line("question "+summary(a.res)+" · the working run was not changed", true)
}

// ended reports how the working run ended.
func (s *Session) ended(d sent) {
	prompt := s.edit.work.prompt
	s.edit.work = nil
	s.finish(d.res, d.err)
	if errors.Is(d.err, ErrUnsendable) {
		s.unsent(prompt, "the prompt could not be sent")
	}
}

// steer sends the message of "/steer MESSAGE" as steering for the working
// run.
func (s *Session) steer(ctx context.Context, text string) {
	message := strings.TrimSpace(strings.TrimPrefix(text, "/steer"))
	switch w := s.edit.work; {
	case message == "":
		s.unsent(text, "/steer needs a message: /steer MESSAGE")
		return
	case w == nil:
		s.unsent(text, "no run is working, so there is nothing to steer")
		return
	case w.p.run == "":
		s.unsent(text, "the working run has not reported its run ID yet, so it cannot be steered")
		return
	}
	err := s.Transport.Steer(ctx, s.scope.Dir(), s.edit.work.p.run, message, s.screen.writer(s.Err))
	if err != nil {
		s.screen.line("callosum: "+err.Error(), false)
		s.unsent(text, "the steering was not recorded")
	}
}

// interrupt handles Ctrl-C: it stops what is in flight, or else clears the
// draft, which Up brings back.
func (s *Session) interrupt() bool {
	switch {
	case !s.busy() && s.edit.panel != nil:
		s.dismissPanel()
	case s.busy() && s.edit.stopping:
		if time.Since(s.edit.stopAt) >= interruptGrace {
			s.screen.line("exiting before cancellation was confirmed; unfinished work may need recovery", false)
			return true
		}
		s.screen.line(stillStopping, true)
	case s.busy():
		s.edit.stopping = true
		s.edit.stopAt = time.Now()
		s.cancelAll(ErrInterruptRun)
		if s.edit.work != nil {
			s.screen.line("interrupting the run", true)
		} else {
			s.screen.line("cancelling the questions", true)
		}
	case s.edit.editor.Text() != "":
		s.edit.editor.Remember(s.edit.editor.Text())
		s.edit.editor.Clear()
		s.screen.line("(draft cleared; Up brings it back; Ctrl-D or /quit exits)", true)
	default:
		s.screen.line("(Ctrl-D or /quit exits)", true)
	}
	return false
}

// cancelAll interrupts the working run and cancels the questions.
func (s *Session) cancelAll(cause error) {
	if w := s.edit.work; w != nil {
		w.p.stopping = true
		w.cancel(cause)
	}
	for _, cancel := range s.edit.asked {
		cancel(cause)
	}
}
