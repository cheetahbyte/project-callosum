package terminal

import (
	"context"
	"io"
	"strings"
)

// This file holds the session's settings and skill commands: /model,
// /effort, /skills and /skill. They only collect a choice and show what
// the transport reports; the runtime behind it resolves settings and activates skills.

const settingsHelp = `
/model                show the target and settings for the next turn
/model [UPSTREAM/]NAME select the next turn's model without leaving the conversation
/effort [LEVEL]       show the settings, or set the reasoning effort of later
                      turns: default, off, minimal, low, medium, high, xhigh
/skills               list the skills of this workspace and of your home
/skill NAME PROMPT    send PROMPT with skill NAME, for that turn only`

// Choice selects the next turn's target and the session's reasoning effort.
// An empty field leaves the runtime to resolve it.
type Choice struct {
	Upstream, Model, Effort string
}

// Configurable is a Transport that can show settings and skills. Neither
// method contacts a model.
type Configurable interface {
	// Settings writes the settings in effect in workspace for a session
	// that chose c to out. A nonempty conversation supplies the saved
	// upstream and model for any unselected fields.
	Settings(ctx context.Context, workspace, conversation string, c Choice, out io.Writer) error
	// Skills writes the skills of workspace to out and remarks to diag.
	Skills(ctx context.Context, workspace string, out, diag io.Writer) error
}

// choose sends explicit choices only; the runtime resolves saved targets.
func (s *Session) choose(turn Turn) Turn {
	turn.Effort = s.Choice.Effort
	turn.Skill, s.skill = s.skill, ""
	if turn.HandoffOf == "" {
		turn.Upstream, turn.Model = s.Choice.Upstream, s.Choice.Model
	}
	return turn
}

// settingsCommand runs a settings or skill command and reports whether
// name was one.
func (s *Session) settingsCommand(ctx context.Context, name string, args []string, text string) bool {
	switch {
	case (name == "/model" || name == "/effort") && len(args) == 0:
		s.showSettings(ctx, text)
	case name == "/model" && len(args) == 1:
		s.setModel(ctx, args[0], text)
	case name == "/effort" && len(args) == 1:
		s.setEffort(ctx, args[0], text)
	case name == "/skills" && len(args) == 0:
		s.showSkills(ctx, text)
	case name == "/skill":
		s.sendWithSkill(ctx, args, text)
	default:
		return false
	}
	return true
}

// configurable returns the transport's settings, or gives text back.
func (s *Session) configurable(text string) (Configurable, bool) {
	c, ok := s.Transport.(Configurable)
	if !ok {
		s.unsent(text, "this session cannot show or change settings and skills")
		return nil, false
	}
	return c, s.usable(text)
}

func (s *Session) showSettings(ctx context.Context, text string) {
	c, ok := s.configurable(text)
	if !ok {
		return
	}
	if err := c.Settings(ctx, s.scope.Dir(), s.conversation, s.Choice, s.screen.writer(s.Out)); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
		return
	}
}

// accepts reports whether the transport accepts choice, saying why not.
func (s *Session) accepts(ctx context.Context, choice Choice, text string) bool {
	c, ok := s.configurable(text)
	if !ok {
		return false
	}
	if s.busy() {
		s.unsent(text, strings.Fields(text)[0]+" waits until nothing is in flight: interrupt the run first (Ctrl-C)")
		return false
	}
	if err := c.Settings(ctx, s.scope.Dir(), "", choice, io.Discard); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
		s.unsent(text, "the settings were not changed")
		return false
	}
	return true
}

func (s *Session) setModel(ctx context.Context, target, text string) {
	choice := s.Choice
	upstream, model, qualified := strings.Cut(target, "/")
	if qualified && (upstream == "" || model == "") {
		s.unsent(text, "/model needs a model name and, before the slash, an upstream")
		return
	}
	if qualified {
		choice.Upstream = upstream
	} else {
		model = target
	}
	choice.Model = model
	if !s.accepts(ctx, choice, text) {
		return
	}
	s.Choice = choice
	message := "model " + target + " · for the next turn"
	if s.conversation != "" {
		message += " in conversation " + s.conversation
		if qualified {
			message += "; the new upstream may receive earlier context"
		}
	}
	s.screen.line(message, false)
}

func (s *Session) setEffort(ctx context.Context, effort, text string) {
	choice := s.Choice
	choice.Effort = effort
	if !s.accepts(ctx, choice, text) {
		return
	}
	s.Choice = choice
	s.screen.line("effort "+effort+" · for later turns; one the model does not support is refused, never replaced", false)
}

func (s *Session) showSkills(ctx context.Context, text string) {
	c, ok := s.configurable(text)
	if !ok {
		return
	}
	if err := c.Skills(ctx, s.scope.Dir(), s.screen.writer(s.Out), s.screen.writer(s.Err)); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
	}
}

// sendWithSkill sends the prompt of "/skill NAME PROMPT" as an ordinary
// turn that activates skill NAME. The prompt is the rest of the line as
// typed.
func (s *Session) sendWithSkill(ctx context.Context, args []string, text string) {
	if len(args) < 2 {
		s.unsent(text, "/skill needs a skill and a prompt: /skill NAME PROMPT")
		return
	}
	rest := strings.TrimLeft(strings.TrimPrefix(text, "/skill"), " \t\n")
	prompt := strings.TrimSpace(strings.TrimPrefix(rest, args[0]))
	switch {
	case s.busy():
		s.unsent(text, "/skill starts an ordinary turn and waits until nothing is in flight: interrupt the run first (Ctrl-C)")
	case !s.usable(text):
	case s.Editor:
		s.skill = args[0]
		s.edit.work = s.start(ctx, prompt)
	default:
		s.skill = args[0]
		s.send(ctx, prompt)
	}
}
