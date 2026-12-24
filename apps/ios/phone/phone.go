// Package phone is the Callosum phone app without its interface: it pairs with
// one host, keeps the state the interface shows and sends what the user does.
// It runs no inference and keeps no history of its own.
package phone

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	callTimeout   = 30 * time.Second
	refreshPeriod = 5 * time.Second
	openPeriod    = 2 * time.Second
	drawPeriod    = 80 * time.Millisecond

	mainPrefix    = "assistant:"
	skippedAnswer = "The user skipped this question. Use your own judgment."
)

// Credentials keeps the enrollment of the paired host.
type Credentials interface {
	Get() ([]byte, error) // nil without an error when none is kept
	Set(secret []byte) error
	Delete() error
}

// App is the phone app. Its methods return at once and may be called from any
// goroutine; what they change reaches show.
type App struct {
	store Credentials
	show  func(State)

	mu       sync.Mutex
	phase    Phase
	problem  string
	host     *client.Client
	address  string
	info     wire.HostInfo
	active   bool
	ctx      context.Context // of the connection while the app is in front
	cancel   context.CancelFunc
	wake     chan struct{}
	failures int

	assistants []runtime.AssistantItem
	mains      map[string]*mainChat // by assistant
	threads    []runtime.ProjectThreadItem
	questions  []runtime.UserQuestion
	replies    map[string]*reply // by question
	open       *openChat
	drawing    bool
}

type mainChat struct {
	view    runtime.ConversationView
	read    bool
	working bool
	pending *sent // a message whose arrival is not confirmed
}

type sent struct {
	id, text string
	steers   string
}

type reply struct {
	sending bool
	problem string
}

type openChat struct {
	id        string
	assistant string
	view      runtime.ConversationView
	loading   bool
	problem   string
	unsent    string
	outgoing  string // shown until the transcript has it
	live      *live
	stop      context.CancelFunc
}

type live struct {
	run     string
	text    string
	ends    []int
	tools   map[string]string
	order   []string
	steered []string
	stops   bool // asked to stop; the host confirms it by ending the turn
}

// New returns the app. It connects once it is active.
func New(store Credentials, show func(State)) *App {
	return &App{store: store, show: show, phase: Connecting, mains: map[string]*mainChat{}, replies: map[string]*reply{}, wake: make(chan struct{}, 1)}
}

// SetActive tells whether the app is in front. The system suspends an app that
// is not, so its connections end; runs go on at the host.
func (a *App) SetActive(active bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if active == a.active {
		return
	}
	a.active = active
	if !active {
		a.disconnectLocked()
		return
	}
	a.connectLocked()
}

func (a *App) disconnectLocked() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	if a.open != nil {
		a.open.live, a.open.stop = nil, nil
	}
	if a.host != nil {
		a.host.CloseIdleConnections()
	}
}

func (a *App) connectLocked() {
	a.disconnectLocked()
	a.ctx, a.cancel = context.WithCancel(context.Background())
	if a.host == nil {
		if err := a.loadLocked(); err != nil {
			a.phase, a.problem = Offline, err.Error()
			a.drawLocked()
			return
		}
	}
	a.drawLocked()
	if a.host == nil {
		return
	}
	a.failures = 0
	go a.poll(a.ctx, a.host)
	if a.open != nil {
		a.watchLocked()
	}
}

func (a *App) loadLocked() error {
	data, err := a.store.Get()
	if err != nil {
		return fmt.Errorf("could not read this phone's credential: %w", err)
	}
	if len(data) == 0 {
		a.phase = Unpaired
		return nil
	}
	var e remote.Enrollment
	if json.Unmarshal(data, &e) != nil {
		return errors.New("the saved credential is not usable. Remove the host and pair again")
	}
	return a.useLocked(e)
}

func (a *App) useLocked(e remote.Enrollment) error {
	host, err := client.NewRemote("https://"+e.Address, e)
	if err != nil {
		return errors.New("the saved credential is incomplete. Remove the host and pair again")
	}
	a.host, a.address, a.phase, a.problem = host, e.Address, Connecting, ""
	return nil
}

// Pair uses up a single-use invitation and keeps the credential it returns.
func (a *App) Pair(text string) {
	invitation, err := remote.ParseInvitation(text)
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.problem = "That is not an invitation. Copy the whole text that callosum device invite prints."
		a.drawLocked()
		return
	}
	a.phase, a.problem = Connecting, ""
	a.drawLocked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		enrollment, redeemErr := invitation.Redeem(ctx)
		if redeemErr == nil {
			redeemErr = a.keep(enrollment)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if redeemErr != nil {
			a.phase, a.problem = Unpaired, pairingProblem(redeemErr, invitation.Address)
			a.drawLocked()
			return
		}
		if useErr := a.useLocked(enrollment); useErr != nil {
			a.phase, a.problem = Unpaired, useErr.Error()
			a.drawLocked()
			return
		}
		if a.active {
			a.connectLocked()
		}
	}()
}

func (a *App) keep(e remote.Enrollment) error {
	data, err := json.Marshal(e)
	if err == nil {
		err = a.store.Set(data)
	}
	if err != nil {
		return fmt.Errorf("the host enrolled this phone as %s, but the credential could not be kept: %w. Revoke that name on the host, then invite this phone again", e.Name, err)
	}
	return nil
}

func pairingProblem(err error, address string) string {
	switch {
	case errors.Is(err, remote.ErrInvitationRefused):
		return "This invitation was already used or has expired. Create a new one."
	case errors.Is(err, remote.ErrPinMismatch):
		return "Another computer answered at " + address + ". Nothing was sent to it."
	case errors.Is(err, remote.ErrEnrollmentUncertain):
		return "The connection broke while pairing. Revoke this phone on the host, then invite it again."
	case errors.Is(err, context.DeadlineExceeded):
		return "No answer from " + address + ". Check that this phone can reach it, for example over Tailscale."
	default:
		return "Could not reach " + address + ": " + err.Error()
	}
}

// Unpair forgets the host. The host keeps its chats and the enrollment, which
// it can revoke.
func (a *App) Unpair() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.store.Delete(); err != nil {
		a.problem = "Could not delete the credential: " + err.Error()
		a.drawLocked()
		return
	}
	a.disconnectLocked()
	a.host, a.address, a.phase, a.problem, a.info = nil, "", Unpaired, "", wire.HostInfo{}
	a.assistants, a.threads, a.questions, a.open = nil, nil, nil, nil
	a.mains, a.replies = map[string]*mainChat{}, map[string]*reply{}
	a.drawLocked()
}

// Refresh reads everything again now.
func (a *App) Refresh() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *App) poll(ctx context.Context, host *client.Client) {
	timer := time.NewTicker(refreshPeriod)
	defer timer.Stop()
	for round := 0; ; round++ {
		a.refresh(ctx, host, round%6 == 0)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-a.wake:
		}
	}
}

// refresh reads the lists. A main chat is read again when its work ended, and
// all of them from time to time, as another client may have used them.
func (a *App) refresh(ctx context.Context, host *client.Client, all bool) {
	call, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	info, err := host.Host(call)
	var assistants runtime.AssistantsView
	var questions runtime.UserQuestionsView
	var threads runtime.ProjectThreadsView
	var runs []wire.Snapshot
	if err == nil {
		assistants, err = host.Assistants(call)
	}
	if err == nil {
		runs, err = host.List(call)
	}
	if err == nil && info.Questions {
		questions, err = host.Questions(call)
		if err == nil {
			threads, err = host.ProjectThreads(call)
		}
	}
	working := map[string]bool{}
	for _, r := range runs {
		working[r.ConversationID] = true
	}
	var stale []string
	a.mu.Lock()
	if ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	if err != nil {
		a.unreachableLocked(err)
		a.mu.Unlock()
		return
	}
	a.failures, a.phase, a.problem, a.info = 0, Ready, "", info
	a.assistants, a.questions, a.threads = assistants.Assistants, questions.Questions, threads.Threads
	for _, x := range a.assistants {
		m := a.mains[x.ID]
		if m == nil {
			m = &mainChat{}
			a.mains[x.ID] = m
		}
		now := m.view.ID != "" && working[m.view.ID]
		if !m.read || all || m.working != now {
			stale = append(stale, x.ID)
		}
		m.working = now
	}
	a.drawLocked()
	a.mu.Unlock()
	for _, id := range stale {
		view, readErr := host.AssistantChat(call, id)
		if readErr != nil {
			continue
		}
		a.mu.Lock()
		if m := a.mains[id]; m != nil && ctx.Err() == nil {
			m.view, m.read, m.working = view, true, working[view.ID]
			a.drawLocked()
		}
		a.mu.Unlock()
	}
}

func (a *App) unreachableLocked(err error) {
	a.failures++
	switch {
	case client.IsCode(err, wire.CodeRevoked), client.IsCode(err, wire.CodeUnauthenticated):
		a.phase, a.problem = Refused, "The host no longer accepts this phone. Remove it here, then pair again."
	case a.phase == Connecting || a.failures > 1:
		a.phase, a.problem = Offline, "Can’t reach "+a.address+". Showing what was last known."
	}
	a.drawLocked()
}

// Open shows a chat and follows it until another is opened.
func (a *App) Open(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeLocked()
	assistant, isMain := strings.CutPrefix(id, mainPrefix)
	a.open = &openChat{id: id, loading: true}
	if isMain {
		a.open.assistant = assistant
		if m := a.mains[assistant]; m != nil && m.read {
			a.open.view, a.open.loading = m.view, false
		}
	}
	if a.host != nil && a.active {
		a.watchLocked()
	}
	a.drawLocked()
}

// Close stops following the open chat. Its work goes on.
func (a *App) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeLocked()
	a.drawLocked()
}

func (a *App) closeLocked() {
	if a.open != nil && a.open.stop != nil {
		a.open.stop()
	}
	a.open = nil
}

func (a *App) watchLocked() {
	o := a.open
	if o.stop != nil {
		o.stop()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	o.stop = cancel
	go a.watch(ctx, a.host, o)
}

// watch reads the open chat, follows its live turn, and reads again.
func (a *App) watch(ctx context.Context, host *client.Client, o *openChat) {
	for ctx.Err() == nil {
		view, err := a.read(ctx, host, o)
		run := ""
		a.mu.Lock()
		if ctx.Err() != nil {
			a.mu.Unlock()
			return
		}
		o.loading = false
		switch {
		case err != nil:
			if len(o.view.Turns) == 0 {
				o.problem = "Could not read this chat: " + describe(err)
			}
		default:
			if len(view.Turns) > len(o.view.Turns) {
				o.outgoing = ""
			}
			o.view, o.live = view, nil
			if n := len(view.Turns); n > 0 && view.Turns[n-1].Outcome == runtime.OutcomeUnfinished {
				run = view.Turns[n-1].RunID
				o.live = &live{run: run, tools: map[string]string{}}
			}
			if m := a.mains[o.assistant]; m != nil {
				m.view, m.read, m.working = view, true, run != ""
			}
		}
		a.drawLocked()
		a.mu.Unlock()
		if run != "" && o.assistant != "" {
			a.follow(ctx, host, o, run)
		}
		select {
		case <-ctx.Done():
		case <-time.After(openPeriod):
		}
	}
}

func (a *App) read(ctx context.Context, host *client.Client, o *openChat) (runtime.ConversationView, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if o.assistant != "" {
		return host.AssistantChat(ctx, o.assistant)
	}
	return host.Thread(ctx, o.id)
}

func (a *App) follow(ctx context.Context, host *client.Client, o *openChat, run string) {
	_, _ = host.Follow(ctx, run, client.Latest(), func(f wire.Frame) error { // the transcript is read again whatever ended it
		a.mu.Lock()
		defer a.mu.Unlock()
		if l := o.live; l != nil && l.run == run {
			l.apply(f)
			a.drawLocked()
		}
		return nil
	})
}

func (l *live) apply(f wire.Frame) {
	if s := f.Snapshot; s != nil {
		l.text = s.Text
		if s.Result != nil {
			l.ends = s.Result.CommentaryEnds
		}
		return
	}
	switch e := f.Event; e.Kind {
	case wire.EventText:
		l.text += e.Text
	case wire.EventRequest:
		if n := len(l.text); n > 0 && !slices.Contains(l.ends, n) {
			l.ends = append(l.ends, n)
		}
	case wire.EventTool:
		if e.Tool == nil {
			return
		}
		if e.Tool.Phase == "finished" {
			delete(l.tools, e.Tool.OperationID)
			return
		}
		if l.tools[e.Tool.OperationID] == "" {
			l.order = append(l.order, e.Tool.OperationID)
		}
		l.tools[e.Tool.OperationID] = e.Tool.Name
	case wire.EventOutcome:
		if e.Result != nil {
			l.ends = e.Result.CommentaryEnds
		}
	default:
	}
}

func (l *live) activity() string {
	if l.stops {
		return "Stopping"
	}
	for _, id := range slices.Backward(l.order) {
		if name := l.tools[id]; name != "" {
			return toolLabel(name)
		}
	}
	if l.text != "" && !slices.Contains(l.ends, len(l.text)) {
		return "" // the reply itself shows the progress
	}
	return "Thinking"
}

// Send sends a message to the open assistant, or steers its live turn. Sending
// the same text again after a lost connection never starts a second turn.
func (a *App) Send(text string) {
	text = strings.TrimSpace(text)
	a.mu.Lock()
	defer a.mu.Unlock()
	o := a.open
	if text == "" || o == nil || o.assistant == "" {
		return
	}
	o.problem, o.unsent = "", ""
	if a.host == nil || a.ctx == nil || a.ctx.Err() != nil {
		o.problem, o.unsent = "Not connected. Your message was not sent.", text
		a.drawLocked()
		return
	}
	m := a.mains[o.assistant]
	if m == nil {
		m = &mainChat{}
		a.mains[o.assistant] = m
	}
	steers := ""
	if o.live != nil {
		steers = o.live.run
	}
	if m.pending == nil || m.pending.text != text || m.pending.steers != steers {
		m.pending = &sent{id: rand.Text(), text: text, steers: steers}
	}
	if o.live != nil {
		o.live.steered = append(o.live.steered, text)
	} else {
		o.outgoing = text
	}
	go a.deliver(a.ctx, a.host, o, m, *m.pending)
	a.drawLocked()
}

func (a *App) deliver(ctx context.Context, host *client.Client, o *openChat, m *mainChat, msg sent) {
	call, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	a.mu.Lock()
	questions := a.info.Questions
	a.mu.Unlock()
	var err error
	if msg.steers != "" {
		_, err = host.Steer(call, msg.steers, wire.SteerRequest{RequestID: msg.id, Message: msg.text})
	} else {
		_, err = host.SendAssistantChat(call, o.assistant, wire.AssistantChatRequest{RequestID: msg.id, Prompt: msg.text, Questions: questions})
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err == nil {
		if m.pending != nil && m.pending.id == msg.id {
			m.pending = nil
		}
		m.working = true
		if a.open == o && msg.steers == "" && ctx.Err() == nil {
			a.watchLocked()
		}
		a.drawLocked()
		return
	}
	o.outgoing, o.unsent = "", msg.text
	if o.live != nil {
		o.live.steered = slices.DeleteFunc(o.live.steered, func(s string) bool { return s == msg.text })
	}
	var refusal *client.Error
	if errors.As(err, &refusal) || errors.Is(err, client.ErrUnavailable) {
		m.pending = nil
		o.problem = "Not sent: " + describe(err)
	} else {
		o.problem = "The connection broke, so the message may have arrived. Sending it again is safe."
	}
	a.drawLocked()
}

// Stop cancels the current turn of the open assistant.
func (a *App) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	o, host, ctx := a.open, a.host, a.ctx
	if o == nil || o.assistant == "" || host == nil {
		return
	}
	turn := o.live
	if turn != nil {
		turn.stops = true
		a.drawLocked()
	}
	go func() {
		call, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		if _, err := host.StopAssistantChat(call, o.assistant); err != nil {
			a.mu.Lock()
			defer a.mu.Unlock()
			if turn != nil {
				turn.stops = false
			}
			o.problem = "Could not confirm the stop: " + describe(err)
			a.drawLocked()
		}
	}()
}

// Answer replies to a question with an option, or with text when option is
// empty. Without either it is skipped.
func (a *App) Answer(question, option, text string) {
	answer := runtime.UserAnswer{OptionID: option, Custom: strings.TrimSpace(text)}
	switch {
	case answer.Custom != "":
		answer.OptionID = ""
	case answer.OptionID == "":
		answer.Custom = skippedAnswer
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.host == nil || a.ctx == nil || (a.replies[question] != nil && a.replies[question].sending) {
		return
	}
	state := &reply{sending: true}
	a.replies[question] = state
	host, ctx := a.host, a.ctx
	go func() {
		call, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		err := host.Answer(call, question, answer)
		a.mu.Lock()
		defer a.mu.Unlock()
		state.sending = false
		switch {
		case err == nil, client.IsCode(err, wire.CodeQuestionUnavailable):
			a.questions = slices.DeleteFunc(slices.Clone(a.questions), func(q runtime.UserQuestion) bool { return q.ID == question })
			if err != nil && a.open != nil {
				a.open.problem = "Your answer was not used: the question was answered elsewhere, or the work asking it ended."
			}
			a.Refresh()
		default:
			state.problem = "Could not confirm your answer: " + describe(err)
		}
		a.drawLocked()
	}()
	a.drawLocked()
}

func describe(err error) string {
	var refusal *client.Error
	switch {
	case errors.As(err, &refusal):
		return refusal.Message
	case errors.Is(err, context.DeadlineExceeded):
		return "the host did not answer in time"
	default:
		return "the host could not be reached"
	}
}

// drawLocked shows the state soon, joining changes that come quickly.
func (a *App) drawLocked() {
	if a.drawing {
		return
	}
	a.drawing = true
	time.AfterFunc(drawPeriod, func() {
		a.mu.Lock()
		a.drawing = false
		state := a.stateLocked()
		a.show(state)
		a.mu.Unlock()
	})
}

func (a *App) stateLocked() State {
	s := State{
		Phase: a.phase, Host: a.address, Problem: a.problem, Outdated: a.phase == Ready && !a.info.Questions,
		Assistants: slices.Clone(a.assistants), Chats: []Chat{}, Looks: map[string]Look{},
	}
	if s.Assistants == nil {
		s.Assistants = []runtime.AssistantItem{}
	}
	byWork := map[string]string{}
	for _, x := range a.assistants {
		s.Looks[x.ID] = lookOf(x.Avatar)
		m := cmp.Or(a.mains[x.ID], &mainChat{})
		c := Chat{ID: mainPrefix + x.ID, Title: x.Name, Assistant: x.ID, State: Idle}
		if n := len(m.view.Turns); n > 0 {
			last := m.view.Turns[n-1]
			c.Updated, c.Preview = last.StartedAt, firstLine(last.Answer)
			for _, t := range m.view.Turns {
				for _, w := range t.ProjectWork {
					byWork[w.ConversationID] = x.ID
				}
			}
			if turnState(last.Outcome) == Failed {
				c.State = Failed
			}
			if last.Outcome == runtime.OutcomeUnfinished {
				c.State = Working
			}
		}
		if m.working {
			c.State = Working
		}
		a.askLocked(&c, m.view.ID)
		s.Chats = append(s.Chats, c)
	}
	for _, t := range a.threads {
		c := Chat{ID: t.ID, Title: t.Title, Project: t.Project, Assistant: byWork[t.ID], State: turnState(t.State), Updated: t.Updated}
		a.askLocked(&c, t.ID)
		s.Chats = append(s.Chats, c)
	}
	slices.SortStableFunc(s.Chats[len(a.assistants):], byAttention)
	if a.open != nil {
		s.Open = a.openLocked()
	}
	return s
}

func (a *App) askLocked(c *Chat, conversation string) {
	if q := questionsOf(a.questions, conversation); len(q) > 0 {
		c.State, c.Preview = Waiting, q[0].Question
	}
}

func (a *App) openLocked() *OpenChat {
	o := a.open
	view := &OpenChat{
		ID: o.id, Loading: o.loading, CanSend: o.assistant != "" && a.phase != Refused, Problem: o.problem, Unsent: o.unsent,
		Messages: transcript(o.view.Turns, o.assistant != ""), Questions: []Question{},
	}
	if o.outgoing != "" {
		view.Messages = append(view.Messages, Message{ID: "outgoing", Kind: kindMine, Text: o.outgoing})
		view.Working, view.Activity = true, "Sending"
	}
	if l := o.live; l != nil {
		view.Working, view.Stopping, view.Activity = true, l.stops, l.activity()
		if l.text != "" && o.view.Turns[len(o.view.Turns)-1].Answer == "" {
			view.Messages = append(view.Messages, replies(l.run, l.text, l.ends, true)...)
		}
		for i, s := range l.steered {
			view.Messages = append(view.Messages, Message{ID: fmt.Sprintf("steered/%d", i), Kind: kindMine, Text: s})
		}
	}
	conversation := cmp.Or(o.view.ID, o.id)
	for _, q := range questionsOf(a.questions, conversation) {
		r := cmp.Or(a.replies[q.ID], &reply{})
		view.Questions = append(view.Questions, Question{UserQuestion: q, Sending: r.sending, Problem: r.problem})
	}
	if len(view.Questions) > 0 {
		view.Activity = "Waiting for your answer"
	}
	known := map[string]bool{}
	for _, q := range a.questions {
		known[q.ID] = true
	}
	maps.DeleteFunc(a.replies, func(id string, _ *reply) bool { return !known[id] })
	return view
}
