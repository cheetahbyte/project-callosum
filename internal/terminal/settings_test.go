package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
)

// settingsTransport completes every turn at once and records it, the
// choices it was asked about and the workspaces whose skills it listed.
// A new conversation or a handoff gets the next of c1, c2, ...
type settingsTransport struct {
	mu      sync.Mutex
	turns   []Turn
	asked   []Choice
	skills  int
	refuse  string // a model or effort Settings refuses
	started int
}

func (f *settingsTransport) Send(_ context.Context, turn Turn, _ func(Event)) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turns = append(f.turns, turn)
	conversation := turn.Conversation
	if conversation == "" {
		f.started++
		conversation = fmt.Sprintf("c%d", f.started)
	}
	return Result{Conversation: conversation, Run: "r", Outcome: "completed", Elapsed: "1s", Tokens: "unknown"}, nil
}

func (f *settingsTransport) Inspect(context.Context, string, Inspection, io.Writer, io.Writer) error {
	return nil
}

func (f *settingsTransport) Steer(context.Context, string, string, string, io.Writer) error {
	return nil
}

func (f *settingsTransport) Settings(_ context.Context, _ string, c Choice, out io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, c)
	if f.refuse != "" && (c.Model == f.refuse || c.Effort == f.refuse) {
		return errors.New("refused choice")
	}
	_, err := fmt.Fprintf(out, "model=%q effort=%q\n", c.Model, c.Effort)
	return err
}

func (f *settingsTransport) Skills(_ context.Context, _ string, out, _ io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.skills++
	_, err := io.WriteString(out, "skill=tidy\n")
	return err
}

// script runs a line-input session over tr and returns what it wrote.
func script(t *testing.T, tr Transport, choice Choice, lines ...string) (out, diag string) {
	t.Helper()
	var o, d strings.Builder
	s := &Session{Transport: tr, In: strings.NewReader(strings.Join(lines, "\n") + "\n"), Out: &o, Err: &d, Workspace: t.TempDir(), Choice: choice}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	return o.String(), d.String()
}

// A model applies to a new conversation. A conversation in progress keeps
// its model: /model NAME hands it off with the next prompt, once.
func TestModelCommandStartsOrHandsOffAConversation(t *testing.T) {
	tr := &settingsTransport{}
	out, diag := script(t, tr, Choice{Model: "flag-model"},
		"first", "second", "/model other", "third", "fourth", "/model", "/model last", "/new", "fifth")
	want := []Turn{
		{Prompt: "first", Model: "flag-model"},
		{Prompt: "second", Conversation: "c1"},
		{Prompt: "third", HandoffOf: "c1", Model: "other"},
		{Prompt: "fourth", Conversation: "c2"},
		{Prompt: "fifth", Model: "last"}, // /new left the conversation: nothing is handed off
	}
	for i := range tr.turns {
		tr.turns[i].Workspace = ""
	}
	if !slices.Equal(tr.turns, want) {
		t.Errorf("turns:\n%+v\nwant\n%+v", tr.turns, want)
	}
	if !strings.Contains(out, `model="other" effort=""`) {
		t.Errorf("/model did not show the settings: %q", out)
	}
	for _, part := range []string{"from a handoff record of c1", "conversation c2 keeps the model it started with"} {
		if !strings.Contains(diag, part) {
			t.Errorf("diagnostics lack %q:\n%s", part, diag)
		}
	}
}

// A plain handoff keeps the source model, while a pending /model choice
// switches it. Both carry the session's reasoning effort.
func TestExplicitHandoffHonorsPendingModelChoice(t *testing.T) {
	tr := &settingsTransport{}
	script(t, tr, Choice{Model: "session-model", Effort: "high"},
		"/resume saved", "/handoff plain", "/model other", "/handoff switch", "follow up")
	var got []string
	for _, turn := range tr.turns {
		got = append(got, strings.Join([]string{turn.Prompt, turn.Conversation, turn.HandoffOf, turn.Model, turn.Effort}, "|"))
	}
	want := []string{"plain||saved||high", "switch||c1|other|high", "follow up|c2|||high"}
	if !slices.Equal(got, want) {
		t.Errorf("turns %q, want %q", got, want)
	}
}

// An effort applies to every later turn; a refused choice changes nothing.
func TestEffortCommandAppliesToLaterTurns(t *testing.T) {
	tr := &settingsTransport{refuse: "extreme"}
	_, diag := script(t, tr, Choice{}, "one", "/effort high", "two", "/effort extreme", "/model extreme", "three", "/effort a b")
	var got []string
	for _, turn := range tr.turns {
		got = append(got, turn.Prompt+":"+turn.Effort+":"+turn.Model+":"+turn.HandoffOf)
	}
	if want := []string{"one:::", "two:high::", "three:high::"}; !slices.Equal(got, want) {
		t.Errorf("turns %v, want %v", got, want)
	}
	if strings.Count(diag, "callosum: refused choice") != 2 || strings.Count(diag, "the settings were not changed") != 2 || !strings.Contains(diag, "unknown command /effort a b") {
		t.Errorf("diagnostics:\n%s", diag)
	}
}

// /skill NAME PROMPT sends the rest of the line with that skill, for that
// turn only; /skills lists without sending.
func TestSkillCommandActivatesForOneTurn(t *testing.T) {
	tr := &settingsTransport{}
	out, diag := script(t, tr, Choice{}, "/skills", "/skill tidy  clean  up the docs ", "again", "/skill tidy", "/skill")
	var got []string
	for _, turn := range tr.turns {
		got = append(got, turn.Prompt+"|"+turn.Skill+"|"+turn.Conversation)
	}
	if want := []string{"clean  up the docs|tidy|", "again||c1"}; !slices.Equal(got, want) {
		t.Errorf("turns %q, want %q", got, want)
	}
	if tr.skills != 1 || !strings.Contains(out, "skill=tidy\n") || strings.Count(diag, "/skill needs a skill and a prompt") != 2 {
		t.Errorf("skills listed %d times, stdout %q, diagnostics:\n%s", tr.skills, out, diag)
	}
}

// A transport without settings refuses the commands instead of sending
// them as prompts.
func TestSettingsCommandsNeedAConfigurableTransport(t *testing.T) {
	tr := &fakeTransport{t: t, sends: make(chan *fakeTurn, 1)}
	_, diag := script(t, tr, Choice{}, "/model x", "/skills")
	if strings.Count(diag, "cannot show or change settings and skills") != 2 || len(tr.sends) != 0 {
		t.Errorf("diagnostics:\n%s", diag)
	}
}
