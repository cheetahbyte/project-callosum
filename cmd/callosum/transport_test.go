package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// These tests drive the session's transport directly: the runtime works in
// the test process, against a loopback provider, with an explicit data
// directory and workspace. No command is started and no output is parsed.

// transportFor returns a transport that reaches p with a private history,
// and a workspace of its own.
func transportFor(t *testing.T, p *provider) (tr *inProcess, workspace string) {
	t.Helper()
	return &inProcess{dataDir: t.TempDir(), env: p.defaults()}, t.TempDir()
}

// defaults are the environment defaults that reach p, for a transport that
// reads nothing from the test process's environment.
func (p *provider) defaults() func(string) string {
	values := map[string]string{"SOMA_URL": p.srv.URL, "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "test-model"}
	return func(key string) string {
		if key == "SOMA_TOKEN" {
			return "fixture-token"
		}
		return values[key]
	}
}

// texts returns the text of each message of request n.
func (p *provider) texts(n int) []string {
	p.t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if n >= len(p.reqs) {
		p.t.Fatalf("no request %d among %d", n, len(p.reqs))
	}
	var out []string
	for _, m := range p.reqs[n].Messages {
		out = append(out, m.Text())
	}
	return out
}

// collect gathers a turn's events.
type collect struct {
	mu     sync.Mutex
	events []terminal.Event
}

func (c *collect) observe(e terminal.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func (c *collect) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, e := range c.events {
		if e.Kind == terminal.EventText {
			b.WriteString(e.Text)
		}
	}
	return b.String()
}

func (c *collect) notices() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, e := range c.events {
		if e.Kind == terminal.EventNotice {
			out = append(out, e.Text)
		}
	}
	return out
}

func TestTransportTurnsShareConversation(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) { s.answer([]string{"blue", "you said blue"}[n]) })
	tr, dir := transportFor(t, p)
	var first collect
	res, err := tr.Send(t.Context(), terminal.Turn{Prompt: "remember blue", Workspace: dir}, first.observe)
	if err != nil || res.Outcome != "completed" || res.Conversation == "" || res.Run == "" || first.text() != "blue" {
		t.Fatalf("first turn: %+v, %v, text %q", res, err, first.text())
	}
	// The session learns the conversation and run while the turn works.
	if !slices.ContainsFunc(first.events, func(e terminal.Event) bool {
		return e.Kind == terminal.EventProgress && e.Conversation == res.Conversation && e.Run == res.Run
	}) {
		t.Errorf("progress events %+v", first.events)
	}
	var second collect
	res2, err := tr.Send(t.Context(), terminal.Turn{Prompt: "what did I say?", Conversation: res.Conversation, Workspace: dir}, second.observe)
	if err != nil || res2.Outcome != "completed" || res2.Conversation != res.Conversation || res2.Run == res.Run || second.text() != "you said blue" {
		t.Fatalf("second turn: %+v, %v, text %q", res2, err, second.text())
	}
	if got, want := p.texts(1), []string{"remember blue", "blue", "what did I say?"}; !slices.Equal(got, want) {
		t.Fatalf("second request messages %q, want %q", got, want)
	}
	if _, err := time.ParseDuration(res2.Elapsed); err != nil || res2.Tokens == "" {
		t.Errorf("result not reported: %+v", res2)
	}
	if n := first.notices(); !slices.Equal(n, []string{`model "fixture"/"test-model" · effort default`}) {
		t.Errorf("ordinary turn did not report its actual target: %q", n)
	}
}

func TestTransportTextArrivesBeforeNextChunk(t *testing.T) {
	seen := make(chan struct{})
	p := newProvider(t, func(_ int, s *liveStream) {
		s.text("first ")
		select {
		case <-seen:
		case <-time.After(sessionWait):
			t.Error("first chunk was not observed while the stream paused")
		}
		s.answer("second")
	})
	tr, dir := transportFor(t, p)
	var c collect
	var once bool
	res, err := tr.Send(t.Context(), terminal.Turn{Prompt: "stream", Workspace: dir}, func(e terminal.Event) {
		c.observe(e)
		if !once && strings.Contains(c.text(), "first") {
			once = true
			close(seen)
		}
	})
	if err != nil || res.Outcome != "completed" {
		t.Fatalf("%+v, %v", res, err)
	}
	if c.text() != "first second" {
		t.Fatalf("text %q, want it once and whole", c.text())
	}
}

func TestTransportCancelKeepsConversation(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) {
		if n == 0 {
			s.text("partial")
			s.block()
			return
		}
		s.answer("continued")
	})
	tr, dir := transportFor(t, p)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var c collect
	res, err := tr.Send(ctx, terminal.Turn{Prompt: "long task", Workspace: dir}, func(e terminal.Event) {
		c.observe(e)
		if strings.Contains(c.text(), "partial") {
			cancel()
		}
	})
	if err != nil || res.Outcome != "cancelled" || res.Conversation == "" || res.Run == "" || c.text() != "partial" {
		t.Fatalf("cancelled turn: %+v, %v, text %q", res, err, c.text())
	}
	// The accepted cancellation is in the run's record, as for a one-shot run.
	var record strings.Builder
	err = tr.Inspect(t.Context(), dir, terminal.Inspection{Run: res.Run}, &record, &record)
	if err != nil || !strings.Contains(record.String(), "cancel_accepted=true") || !strings.Contains(record.String(), "outcome cancelled") {
		t.Fatalf("record of the cancelled run: %v\n%s", err, record.String())
	}
	var next collect
	res2, err := tr.Send(t.Context(), terminal.Turn{Prompt: "go on", Conversation: res.Conversation, Workspace: dir}, next.observe)
	if err != nil || res2.Outcome != "completed" || next.text() != "continued" {
		t.Fatalf("follow-up: %+v, %v, text %q", res2, err, next.text())
	}
	msgs := p.texts(1)
	if len(msgs) != 3 || msgs[0] != "long task" || !strings.Contains(msgs[1], "partial") || msgs[2] != "go on" {
		t.Fatalf("follow-up messages %q", msgs)
	}
}

func TestTransportTimeoutEndsTurn(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.block() })
	tr, dir := transportFor(t, p)
	var c collect
	res, err := tr.Send(t.Context(), terminal.Turn{Prompt: "slow", Workspace: dir, Budget: terminal.Budget{Timeout: time.Second}}, c.observe)
	if err != nil || res.Outcome != "failed" || res.Run == "" {
		t.Fatalf("%+v, %v", res, err)
	}
	if !strings.Contains(strings.Join(c.notices(), "\n"), "did not finish before its deadline") {
		t.Fatalf("notices %q", c.notices())
	}
}

func TestTransportProviderFailureKeepsPartialText(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.text("partial") }) // ends without settling
	tr, dir := transportFor(t, p)
	var c collect
	res, err := tr.Send(t.Context(), terminal.Turn{Prompt: "fail", Workspace: dir}, c.observe)
	if err != nil || res.Outcome != "failed" || c.text() != "partial" {
		t.Fatalf("%+v, %v, text %q", res, err, c.text())
	}
	if !slices.ContainsFunc(c.notices(), func(n string) bool { return strings.HasPrefix(n, "callosum: ") }) {
		t.Fatalf("no diagnostic among notices %q", c.notices())
	}
}

// TestTransportSendsAnyPromptAsIs: a prompt is data, never a command line,
// so one named like a subcommand or a flag is sent as written, also with
// limits and as the first turn.
func TestTransportSendsAnyPromptAsIs(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("ok") })
	tr, dir := transportFor(t, p)
	limits := terminal.Budget{MaxRequests: 4, MaxCalls: 4, Timeout: time.Minute}
	for i, prompt := range []string{"resume", "history", "ask", "steer", "handoff", "--read-only", "-x", "--"} {
		res, err := tr.Send(t.Context(), terminal.Turn{Prompt: prompt, Workspace: dir, Budget: limits}, func(terminal.Event) {})
		if err != nil || res.Outcome != "completed" {
			t.Fatalf("prompt %q: %+v, %v", prompt, res, err)
		}
		if got := p.texts(i); !slices.Equal(got, []string{prompt}) {
			t.Fatalf("prompt %q sent as %q", prompt, got)
		}
		p.mu.Lock()
		tools := len(p.reqs[i].Tools)
		p.mu.Unlock()
		if tools == 0 {
			t.Fatalf("prompt %q offered %d tools; expected runtime coding tools", prompt, tools)
		}
	}
}

func TestTransportRefusesLimitsOutsideTheRuntimeBounds(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("unused") })
	tr, dir := transportFor(t, p)
	_, err := tr.Send(t.Context(), terminal.Turn{Prompt: "x", Workspace: dir, Budget: terminal.Budget{MaxCalls: 100000}}, func(terminal.Event) {})
	if err == nil || p.count() != 0 {
		t.Fatalf("error %v, %d requests", err, p.count())
	}
}

// TestTransportQuestionAndSteeringDuringWork: while a turn works, a
// question pinned to its run is answered by a separate run from a snapshot
// of the work, and steering reaches the working run's next request. Both
// go through the runtime in this process, concurrently with the turn.
func TestTransportQuestionAndSteeringDuringWork(t *testing.T) {
	release := make(chan struct{})
	p := newProvider(t, func(n int, s *liveStream) {
		switch n {
		case 0:
			s.text("working on it")
			select {
			case <-release:
			case <-s.r.Context().Done():
				return
			}
			s.settle("stop", "")
		case 1:
			s.answer("separate answer")
		case 2:
			s.answer("another separate answer")
		default:
			s.answer("revised answer")
		}
	})
	tr, dir := transportFor(t, p)
	started := make(chan terminal.Event, 1)
	type ended struct {
		res terminal.Result
		err error
	}
	done := make(chan ended, 1)
	var primary collect
	go func() {
		res, err := tr.Send(t.Context(), terminal.Turn{Prompt: "primary objective", Workspace: dir}, func(e terminal.Event) {
			primary.observe(e)
			if e.Conversation != "" {
				started <- e
			}
		})
		done <- ended{res, err}
	}()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	var live terminal.Event
	select {
	case live = <-started:
	case d := <-done:
		t.Fatalf("the turn ended early: %+v, %v", d.res, d.err)
	case <-time.After(sessionWait):
		t.Fatal("the turn was not accepted")
	}
	p.next(0)

	var side collect
	q, err := tr.Send(t.Context(), terminal.Turn{Prompt: "how is it going?", Conversation: live.Conversation, FollowUpRun: live.Run, Workspace: dir,
		Budget: terminal.Budget{MaxRequests: 1, MaxCalls: 1, Timeout: time.Hour}}, side.observe)
	if err != nil || q.Outcome != "completed" || q.Run == live.Run || q.Conversation != "" || side.text() != "separate answer" {
		t.Fatalf("question: %+v, %v, text %q", q, err, side.text())
	}
	p.next(1)
	if msgs := p.texts(1); len(msgs) != 1 || !strings.Contains(msgs[0], "objective: primary objective") || !strings.HasSuffix(msgs[0], "how is it going?") {
		t.Fatalf("the question was not answered from a snapshot of the work: %q", msgs)
	}

	// A prompt that finds its conversation working (as from another
	// session) is answered separately too, and says so; it does not offer
	// its side conversation as the session's.
	var stray collect
	f, err := tr.Send(t.Context(), terminal.Turn{Prompt: "and now?", Conversation: live.Conversation, Workspace: dir}, stray.observe)
	if err != nil || f.Outcome != "completed" || f.Conversation != "" || stray.text() != "another separate answer" ||
		!strings.Contains(strings.Join(stray.notices(), "\n"), "is working in run "+live.Run+"; this follow-up is answered separately") {
		t.Fatalf("prompt to a working conversation: %+v, %v, text %q, notices %q", f, err, stray.text(), stray.notices())
	}
	p.next(2)
	if n := side.notices(); !slices.Equal(n, []string{`model "fixture"/"test-model" · effort default`}) {
		t.Errorf("pinned question did not report its actual target: %q", n)
	}

	var receipt strings.Builder
	if err := tr.Steer(t.Context(), dir, live.Run, "make it shorter", &receipt); err != nil ||
		!strings.Contains(receipt.String(), "run="+live.Run) || !strings.Contains(receipt.String(), "state=pending") {
		t.Fatalf("steering: %v, receipt %q", err, receipt.String())
	}
	if p.count() != 3 {
		t.Fatalf("steering dispatched a model request: %d requests", p.count())
	}
	close(release)
	d := <-done
	if d.err != nil || d.res.Outcome != "completed" || d.res.Conversation != live.Conversation || !strings.HasSuffix(primary.text(), "revised answer") {
		t.Fatalf("steered turn: %+v, %v, text %q", d.res, d.err, primary.text())
	}
	msgs := strings.Join(p.texts(3), "\n")
	if !strings.Contains(msgs, "make it shorter") || strings.Contains(msgs, "how is it going?") || strings.Contains(msgs, "separate answer") {
		t.Fatalf("wrong context after steering: %q", msgs)
	}
	if err := tr.Steer(t.Context(), dir, live.Run, "too late", &receipt); err == nil || !strings.Contains(err.Error(), "cannot steer run "+live.Run) || !strings.HasSuffix(err.Error(), "nothing was recorded") {
		t.Fatalf("steering a finished run: %v", err)
	}
}

func TestTransportLateFollowUpIsUnsendable(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer") })
	tr, dir := transportFor(t, p)
	res, err := tr.Send(t.Context(), terminal.Turn{Prompt: "primary", Workspace: dir}, func(terminal.Event) {})
	if err != nil || res.Outcome != "completed" {
		t.Fatalf("primary: %+v, %v", res, err)
	}
	var c collect
	late, err := tr.Send(t.Context(), terminal.Turn{Prompt: "late question", Conversation: res.Conversation, FollowUpRun: res.Run, Workspace: dir}, c.observe)
	if !errors.Is(err, terminal.ErrUnsendable) || late.Run != "" || p.count() != 1 ||
		!strings.Contains(strings.Join(c.notices(), "\n"), "it is no longer the active run of conversation "+res.Conversation+"; nothing was sent") {
		t.Fatalf("late follow-up: %+v, %v, %d model requests, notices %q", late, err, p.count(), c.notices())
	}
	var shown strings.Builder
	if err := tr.Inspect(t.Context(), dir, terminal.Inspection{Conversation: res.Conversation}, &shown, &shown); err != nil || strings.Contains(shown.String(), "late question") {
		t.Fatalf("the refused question joined the conversation: %v\n%s", err, shown.String())
	}
}

func TestTransportInspectsSavedWork(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("noted") })
	tr, dir := transportFor(t, p)
	other := t.TempDir()
	var out, diag strings.Builder
	if err := tr.Inspect(t.Context(), dir, terminal.Inspection{}, &out, &diag); err != nil || out.Len() != 0 || !strings.Contains(diag.String(), "No saved conversations in this workspace.") {
		t.Fatalf("empty list: %v, %q, %q", err, out.String(), diag.String())
	}
	res, err := tr.Send(t.Context(), terminal.Turn{Prompt: "remember this", Workspace: dir}, func(terminal.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		what terminal.Inspection
		want string
	}{
		"list":         {terminal.Inspection{}, res.Conversation + "\t"},
		"conversation": {terminal.Inspection{Conversation: res.Conversation}, "user: remember this\nassistant [completed]: noted\n"},
		"run":          {terminal.Inspection{Run: res.Run}, "run " + res.Run + " conversation=" + res.Conversation},
	} {
		out.Reset()
		if err := tr.Inspect(t.Context(), dir, c.what, &out, &diag); err != nil || !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: %v: %q", name, err, out.String())
		}
	}
	out.Reset()
	diag.Reset()
	if err := tr.Inspect(t.Context(), dir, terminal.Inspection{Path: "untouched.txt"}, &out, &diag); err != nil || out.Len() != 0 || !strings.Contains(diag.String(), "No recorded run changed that path.") {
		t.Errorf("path: %v, %q, %q", err, out.String(), diag.String())
	}
	// Saved work belongs to its workspace.
	out.Reset()
	if err := tr.Inspect(t.Context(), other, terminal.Inspection{}, &out, &diag); err != nil || out.Len() != 0 {
		t.Errorf("another workspace lists %q, %v", out.String(), err)
	}
	for name, what := range map[string]terminal.Inspection{
		"conversation": {Conversation: "no-such-id"}, "run": {Run: "no-such-run"}, "path": {Path: filepath.Join(other, "x")},
	} {
		if err := tr.Inspect(t.Context(), dir, what, &out, &diag); err == nil {
			t.Errorf("unknown %s was shown", name)
		}
	}
	if p.count() != 1 {
		t.Fatalf("inspection contacted the model: %d requests", p.count())
	}
}

// TestTransportNeedsSomaSettingsOnlyForTurns: inspection and steering
// contact no model, so they work without the settings a turn names.
func TestTransportNeedsSomaSettingsOnlyForTurns(t *testing.T) {
	tr := &inProcess{dataDir: t.TempDir()}
	dir := t.TempDir()
	if _, err := tr.Send(t.Context(), terminal.Turn{Prompt: "x", Workspace: dir}, func(terminal.Event) {}); err == nil || !strings.HasPrefix(err.Error(), "set SOMA_URL before running inference") {
		t.Fatalf("turn: %v", err)
	}
	var out, diag strings.Builder
	if err := tr.Inspect(t.Context(), dir, terminal.Inspection{}, &out, &diag); err != nil {
		t.Fatalf("inspection: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("the workspace was written to: %v, %v", entries, err)
	}
}
