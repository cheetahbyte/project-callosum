package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/terminalapi"
)

const (
	callosumNotes = 256
	// callosumFirstTry bounds the first attempt to start or steer a run, so
	// that the terminal's request deadline leaves time to resend it.
	callosumFirstTry = 7 * time.Second
)

var errCallosumClosed = errors.New("the Callosum session is closed")

// callosumSession is a conversation on a Callosum host. The host owns its
// runs: closing the session only stops watching them.
type callosumSession struct {
	c                       *client.Client
	upstream, model, effort string // as requested; empty leaves the choice to the host
	axonHome                string
	settingsHome            string
	retain                  bool

	ctx    context.Context // ends with the session
	cancel context.CancelFunc
	notes  chan terminalapi.Notification
	done   chan struct{}
	watch  sync.WaitGroup

	details      map[string]terminalapi.ModelDetail
	mu           sync.Mutex
	closed       bool
	starting     bool
	runs         []string
	shownNotices map[string]bool
	state        terminalapi.StateResult
	unsure       *client.StartRequest // sent, but not known to be accepted
	images       callosumImages
	transfer     callosumTransfer
	handoff      *terminalapi.HandoffResult

	steerMu     sync.Mutex // taken before mu
	steers      []callosumSteer
	lastSteer   int64
	unsureSteer *client.SteerRequest // sent to the active run, but not known to be accepted
}

var _ terminalSession = (*callosumSession)(nil)

func openCallosumSession(ctx context.Context, target sessionTarget) openedSession {
	upstream, model, err := callosumModel(target.model)
	if err != nil {
		return openedSession{err: err}
	}
	exe, err := exec.LookPath("callosum")
	if err != nil {
		return openedSession{err: fmt.Errorf("find the callosum executable, which runs every Axon session: %w; install Callosum and put it on PATH", err)}
	}
	if !filepath.IsAbs(exe) {
		return openedSession{err: fmt.Errorf("callosum resolves to the relative path %q; PATH must name its directory absolutely", exe)}
	}
	c, _, err := client.OpenOrStart(ctx, client.LaunchOptions{
		Options: client.Options{Workspace: target.dir}, Executable: exe,
	})
	if err != nil {
		return openedSession{err: fmt.Errorf("open the Callosum host: %w", err)}
	}
	s := newCallosumSession(ctx, c)
	s.upstream, s.model, s.effort = upstream, model, target.effort
	s.settingsHome = config.Root()
	s.useAxonMCP(s.settingsHome)
	r := openedSession{client: s}
	r.hello, r.err = s.hello(ctx, target)
	return r
}

// callosumModel splits provider/model; the model itself may hold slashes.
func callosumModel(ref string) (upstream, model string, err error) {
	if ref == "" {
		return "", "", nil
	}
	upstream, model, _ = strings.Cut(ref, "/")
	if upstream == "" || model == "" {
		return "", "", fmt.Errorf("model %q is not in the form provider/model", ref)
	}
	return upstream, model, nil
}

func newCallosumSession(ctx context.Context, c *client.Client) *callosumSession {
	s := &callosumSession{
		c: c, retain: true, notes: make(chan terminalapi.Notification, callosumNotes), done: make(chan struct{}),
	}
	s.ctx, s.cancel = context.WithCancel(context.WithoutCancel(ctx))
	return s
}

// hello resolves the conversation to resume and rejoins the run it still has.
func (s *callosumSession) hello(ctx context.Context, target sessionTarget) (terminalapi.HelloResult, error) {
	host := s.c.Host()
	st := terminalapi.StateResult{Cwd: host.Workspace, Model: target.model, Thinking: target.effort, ReadOnly: target.readOnly, RuntimeUpdates: true, HostVersion: host.Version}
	running := ""
	if target.resume != "" {
		id, err := resolveCallosumResume(ctx, s.c, target.dir, target.resume)
		if err != nil {
			return terminalapi.HelloResult{}, err
		}
		st.SessionID = id
	}
	if st.SessionID != "" {
		last, err := s.c.LatestRun(ctx, st.SessionID)
		if err != nil {
			return terminalapi.HelloResult{}, fmt.Errorf("read the conversation's latest run: %w", err)
		}
		if st.Model == "" {
			st.Model = callosumModelRef(last.Upstream, last.Model)
		}
		if last.Status != client.StatusEnded {
			running = last.RunID
		}
		s.keepRetention(ctx, st.SessionID)
	}
	commands := callosumSkillCommands(st.Cwd)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state, s.handoff = st, target.handoff
	if running != "" {
		s.followLocked(client.Snapshot{RunID: running}, false)
	}
	return terminalapi.HelloResult{State: s.state, Warnings: callosumUpdateWarnings(host), Commands: commands}, nil
}

func callosumUpdateWarnings(host client.HostInfo) []string {
	if host.UpdatePending {
		return []string{"A newer Callosum binary is installed on disk; the running host will restart when idle."}
	}
	if host.UpdateAvailable && host.LatestVersion != "" {
		if host.Version != "" {
			return []string{fmt.Sprintf("Callosum v%s is available (installed: v%s). Upgrade with: brew upgrade callosum", host.LatestVersion, host.Version)}
		}
		return []string{fmt.Sprintf("Callosum v%s is available. Upgrade with: brew upgrade callosum", host.LatestVersion)}
	}
	return nil
}

func callosumSkillCommands(dir string) []terminalapi.SlashCommand {
	dirs := []string{filepath.Join(dir, ".agents", "skills")}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append([]string{filepath.Join(home, ".agents", "skills")}, dirs...)
	}
	var commands []terminalapi.SlashCommand
	for _, sk := range prompt.LoadSkillDirs(dirs...) {
		commands = append(commands, terminalapi.SlashCommand{Name: "skill:" + sk.Name, Description: sk.Description, Kind: "skill", Args: "complete"})
	}
	return commands
}

func callosumModelRef(upstream, model string) string {
	if upstream == "" || model == "" {
		return model
	}
	return upstream + "/" + model
}

func (s *callosumSession) History(ctx context.Context) historySource {
	s.mu.Lock()
	id := s.state.SessionID
	s.mu.Unlock()
	return callosumHistory(ctx, s.c, id)
}

func (s *callosumSession) Notifications() <-chan terminalapi.Notification { return s.notes }
func (s *callosumSession) Done() <-chan struct{}                          { return s.done }
func (s *callosumSession) Err() error                                     { return nil }

// Leave detaches: the host keeps running what it accepted.
func (s *callosumSession) Leave() { _ = s.Close() }

func (s *callosumSession) Close() error {
	s.mu.Lock()
	closed := s.closed
	s.closed = true
	s.mu.Unlock()
	if closed {
		return nil
	}
	s.cancel()
	close(s.done)
	s.watch.Wait()
	s.images.remove()
	close(s.notes)
	s.c.Close()
	return nil
}

func (s *callosumSession) State(context.Context) (terminalapi.StateResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, nil
}

func (s *callosumSession) Abort(ctx context.Context, opID string) error {
	if opID == "" {
		return errors.New("no Callosum run is active")
	}
	if s.abortTransfer(opID) {
		return nil
	}
	if _, err := s.c.Cancel(ctx, opID); err != nil {
		return fmt.Errorf("cancel run %s: %w", opID, err)
	}
	return nil
}

func (s *callosumSession) Prompt(ctx context.Context, text string, images []core.Image) error {
	req, err := s.beginStart(attach.WithImageMarkers(text, len(images)), images)
	if err != nil {
		return err
	}
	defer s.watch.Done()
	resp, unsure, err := s.start(ctx, req)
	if err == nil && resp.Run.RunID == "" {
		unsure, err = true, errors.New("the host did not identify the run")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starting, s.unsure = false, nil
	if unsure {
		s.unsure = &req
		return fmt.Errorf("the host may have accepted the prompt (request %s); send the same text again to rejoin it without running it twice: %w", req.RequestID, err)
	}
	s.images.remove()
	s.images = callosumImages{}
	if err != nil {
		return err
	}
	if s.closed {
		return errCallosumClosed
	}
	s.followLocked(resp.Run, true)
	return nil
}

// beginStart reserves the session's one run and builds its request. The same
// text after an unconfirmed start repeats that request, which the host
// answers with the run it already has.
func (s *callosumSession) beginStart(text string, images []core.Image) (client.StartRequest, error) {
	// An empty index returns references without expanding skill bodies into saved text.
	var skills []string
	if strings.Contains(text, "/skill:") {
		_, skills = prompt.ExpandInlineSkills(text, nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return client.StartRequest{}, errCallosumClosed
	case s.starting || s.state.Running:
		return client.StartRequest{}, errors.New("a Callosum run is still active; nothing was sent")
	}
	if s.unsure != nil && s.unsure.Prompt == text && s.images.same(images) {
		s.starting = true
		s.watch.Add(1)
		return *s.unsure, nil
	}
	if err := s.checkImagesLocked(images); err != nil {
		return client.StartRequest{}, err
	}
	files, err := writeCallosumImages(images)
	if err != nil {
		return client.StartRequest{}, err
	}
	s.images.remove()
	s.images = files
	s.starting = true
	s.watch.Add(1)
	req := client.StartRequest{
		RequestID: client.NewRequestID(), Prompt: text, Skills: skills, ConversationID: s.state.SessionID,
		Upstream: s.upstream, Model: s.model, Effort: s.effort, AxonMCP: s.axonHome, Background: true, Retain: s.retain, Attachments: files.paths,
	}
	if s.handoff != nil && req.ConversationID == "" {
		req.HandoffOf, req.HandoffSummary = s.handoff.Source, s.handoff.Text
	}
	if s.state.ReadOnly {
		req.ReadOnly, req.Background, req.AxonMCP = true, false, ""
	}
	return req, nil
}

func (s *callosumSession) start(ctx context.Context, req client.StartRequest) (resp client.StartResponse, unsure bool, err error) {
	return callosumResend(ctx, s.ctx, func(ctx context.Context) (client.StartResponse, error) { return s.c.Start(ctx, req) })
}

// followLocked makes run the active one and reports it until it ends. A run
// this session started is replayed from its first event; one it rejoins
// begins with a snapshot.
func (s *callosumSession) followLocked(run client.Snapshot, started bool) {
	id := run.RunID
	s.state.Running, s.state.OperationID = true, &id
	s.runs = append(s.runs, id)
	s.watch.Add(1)
	go func() {
		defer s.watch.Done()
		s.follow(run, started)
	}()
}

func (s *callosumSession) follow(run client.Snapshot, started bool) {
	id := run.RunID
	s.send(terminalapi.Notification{Type: "operation_started", OpStarted: &terminalapi.OperationStarted{OperationID: id, Kind: "prompt"}})
	s.adopt(run)
	r := callosumRun{send: s.send, settings: s.settings, steered: s.steered, agents: s.agents, mcpUnavailable: s.mcpUnavailable, noticeOnce: s.noticeOnce}
	var state client.RunState
	if started {
		state.RunID = id
	}
	err := s.c.Track(s.ctx, id, &state, func(f client.Frame) error {
		if f.Snapshot != nil {
			s.adopt(*f.Snapshot)
		}
		r.frame(f, &state)
		return s.ctx.Err()
	})
	r.endChildren()
	r.reportChildren()
	undelivered := s.endSteering(id)
	s.setMCPServers(&r)
	if s.ctx.Err() != nil {
		return
	}
	fin := &terminalapi.OperationFinished{OperationID: id, UndeliveredRequestIDs: undelivered}
	if err != nil {
		fin.Outcome = "failed"
		fin.Error = &terminalapi.Error{Code: "disconnected", Message: fmt.Sprintf("lost sight of run %s, which may still be working; resume the conversation to rejoin it: %v", id, err)}
	} else {
		fin.Outcome, fin.Error = r.end(&state)
	}
	s.send(terminalapi.Notification{Type: "operation_finished", OpFinished: fin})
}

// send blocks while the terminal is behind, until the session closes.
func (s *callosumSession) noticeOnce(text string) {
	s.mu.Lock()
	known := s.shownNotices[text]
	if s.shownNotices == nil {
		s.shownNotices = map[string]bool{}
	}
	s.shownNotices[text] = true
	s.mu.Unlock()
	if !known {
		s.send(callosumEvent(core.Event{Kind: core.EvNotice, Text: text}))
	}
}

func (s *callosumSession) send(n terminalapi.Notification) {
	select {
	case s.notes <- n:
	case <-s.ctx.Done():
	}
}

// adopt takes the conversation and model that the host reports for a run.
func (s *callosumSession) adopt(run client.Snapshot) {
	s.mu.Lock()
	fresh := s.state.SessionID == "" && run.ConversationID != ""
	if fresh {
		s.state.SessionID = run.ConversationID
	}
	effort := s.state.Thinking
	s.mu.Unlock()
	if fresh {
		s.send(callosumEvent(core.Event{Kind: core.EvNotice, Text: "Callosum conversation " + run.ConversationID}))
	}
	s.changeState(callosumModelRef(run.Upstream, run.Model), effort, fresh)
}

func (s *callosumSession) settings(model, effort string) { s.changeState(model, effort, false) }

func (s *callosumSession) changeState(model, effort string, changed bool) {
	s.mu.Lock()
	if model == "" {
		model = s.state.Model
	}
	changed = changed || model != s.state.Model || effort != s.state.Thinking
	s.state.Model, s.state.Thinking = model, effort
	id, readOnly := s.state.SessionID, s.state.ReadOnly
	s.mu.Unlock()
	if changed {
		s.send(terminalapi.Notification{Type: "state_changed", StateChanged: &terminalapi.StateChangedEvent{SessionID: id, Model: model, Thinking: effort, ReadOnly: readOnly}})
	}
}
