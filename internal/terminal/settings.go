package terminal

import (
	"context"
	"io"
	"strings"
)

// This file holds the session's settings and skill commands: /model,
// /effort, /skills and /skill. They only collect a choice and show what
// the transport reports; the runtime behind it resolves settings, keeps a
// conversation on its model and activates skills.

const settingsHelp = `
/model                show the settings in effect and where each comes from
/model NAME           use model NAME: a new conversation starts on it; a
                      current one is handed off to a new conversation on it
/effort [LEVEL]       show the settings, or set the reasoning effort of later
                      turns: default, off, minimal, low, medium, high, xhigh
/skills               list the skills of this workspace and of your home
/skill NAME PROMPT    send PROMPT with skill NAME, for that turn only`

// Choice is the model and reasoning effort a session chose itself. An
// empty field leaves the configured one.
type Choice struct {
	Model, Effort string
}

// Configurable is a Transport that can show settings and skills. Neither
// method contacts a model.
type Configurable interface {
	// Settings writes the settings in effect in workspace for a session
	// that chose c to out. It fails for a choice or settings file that is
	// refused.
	Settings(ctx context.Context, workspace string, c Choice, out io.Writer) error
	// Skills writes the skills of workspace to out and remarks to diag.
	Skills(ctx context.Context, workspace string, out, diag io.Writer) error
}

// chosen is what the settings commands arranged for the next turn.
type chosen struct {
	handoffOf string // the conversation /model hands off with the next prompt
	skill     string // the skill of the next turn
}

// choose applies the session's choice to an ordinary turn. The effort
// applies to every turn. The model applies to a new conversation only: a
// saved conversation keeps its model, unless /model asked to hand it off.
// The skill is consumed: the turn after sends none.
func (s *Session) choose(turn Turn) Turn {
	if s.chosen.handoffOf != s.conversation {
		s.chosen.handoffOf = "" // the session left that conversation
	}
	turn.Effort = s.Choice.Effort
	turn.Skill, s.chosen.skill = s.chosen.skill, ""
	switch {
	case s.chosen.handoffOf != "":
		turn.HandoffOf, turn.Conversation, turn.Model = s.chosen.handoffOf, "", s.Choice.Model
	case turn.Conversation == "" && turn.HandoffOf == "":
		turn.Model = s.Choice.Model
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
	if err := c.Settings(ctx, s.scope.Dir(), s.Choice, s.screen.writer(s.Out)); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
		return
	}
	if s.conversation != "" && s.chosen.handoffOf != s.conversation {
		s.screen.line("conversation "+s.conversation+" keeps the model it started with; /model NAME hands it off to another", true)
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
	if err := c.Settings(ctx, s.scope.Dir(), choice, io.Discard); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
		s.unsent(text, "the settings were not changed")
		return false
	}
	return true
}

func (s *Session) setModel(ctx context.Context, model, text string) {
	choice := s.Choice
	choice.Model = model
	if !s.accepts(ctx, choice, text) {
		return
	}
	s.Choice = choice
	if s.conversation == "" {
		s.screen.line("model "+model+" · the next prompt starts a conversation on it", false)
		return
	}
	s.chosen.handoffOf = s.conversation
	s.screen.line("model "+model+" · the next prompt starts a new conversation on it from a handoff record of "+s.conversation+
		", which keeps its own model (/resume "+s.conversation+" returns to it)", false)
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
		s.chosen.skill = args[0]
		s.edit.work = s.start(ctx, prompt)
	default:
		s.chosen.skill = args[0]
		s.send(ctx, prompt)
	}
}
