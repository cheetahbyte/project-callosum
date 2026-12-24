package phone

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	hostwire "github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type memory struct {
	mu   sync.Mutex
	data []byte
}

func (m *memory) Get() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data, nil
}

func (m *memory) Set(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data = data
	return nil
}

func (m *memory) Delete() error { return m.Set(nil) }

// model replies to model requests in place of the provider.
type model func(last string, w output)

type output struct {
	w http.ResponseWriter
	r *http.Request
}

func (r output) line(format string, args ...any) {
	_, _ = fmt.Fprintf(r.w, format+"\n", args...)
	_ = http.NewResponseController(r.w).Flush()
}

func (r output) text(text string) { r.line(`{"delta":{"kind":"text","text":%q}}`, text) }

func (r output) end(text string) {
	r.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"text","text":%q}],"stopReason":"stop"}}`, text)
}

func (r output) call(name, args string) {
	r.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"c","name":%q,"args":%s}],"stopReason":"tool_calls"}}`, name, args)
}

// mac is a computer with a runtime that a phone can pair with.
type mac struct {
	t          *testing.T
	data, home string
	env        map[string]string
	ada        string
	local      *client.Client
	address    string
	stop       func()
}

func newMac(t *testing.T, answer model) *mac {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/stream" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body wire.StreamRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Soma-Protocol", "2")
		w.Header().Set("Content-Type", "application/x-ndjson")
		out := output{w, r}
		out.line(`{"stream":"s"}`)
		last, err := json.Marshal(body.Request.Messages[len(body.Request.Messages)-1])
		if err != nil {
			t.Error(err)
		}
		answer(string(last), out)
	}))
	t.Cleanup(provider.Close)
	data, err := os.MkdirTemp("/tmp", "cphone-") //nolint:usetesting // t.TempDir paths on macOS exceed the socket path limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(data) })
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &mac{t: t, data: data, home: home, env: map[string]string{"SOMA_URL": provider.URL, "SOMA_TOKEN": "token", "SOMA_UPSTREAM": "u", "SOMA_MODEL": "m"}}
	a, err := m.runtime(home).CreateAssistant(t.Context(), "Ada")
	if err != nil {
		t.Fatal(err)
	}
	m.ada = a.ID
	m.serve("127.0.0.1:0")
	return m
}

func (m *mac) runtime(workspace string) *runtime.Runtime {
	return runtime.New(runtime.Options{DataDir: m.data, Workspace: workspace, UserHome: m.home, Environment: func(k string) string { return m.env[k] }})
}

func (m *mac) serve(address string) {
	m.t.Helper()
	path, err := client.SocketPath(m.data, m.home)
	if err != nil {
		m.t.Fatal(err)
	}
	h, err := hosted.Listen(hosted.Options{SocketPath: path, Runtime: m.runtime(m.home), DataDir: m.data, Remote: &hosted.RemoteConfig{Address: address}})
	if err != nil {
		m.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	m.address, m.local = h.RemoteAddr(), client.New(path)
	m.stop = sync.OnceFunc(func() {
		m.local.CloseIdleConnections()
		cancel()
		if serveErr := <-done; serveErr != nil {
			m.t.Errorf("host: %v", serveErr)
		}
	})
	m.t.Cleanup(m.stop)
}

type phone struct {
	*App
	t     *testing.T
	store *memory
	mu    sync.Mutex
	last  State
	seen  []State
}

func launch(t *testing.T, store *memory) *phone {
	t.Helper()
	p := &phone{t: t, store: store}
	p.App = New(store, func(s State) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.last, p.seen = s, append(p.seen, s)
	})
	p.SetActive(true)
	t.Cleanup(func() { p.SetActive(false) })
	return p
}

func (p *phone) until(what string, ok func(State) bool) State {
	p.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		s := p.last
		p.mu.Unlock()
		if ok(s) {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	data, _ := json.MarshalIndent(p.last, "", " ")
	p.t.Fatalf("no %s: %s", what, data)
	return State{}
}

func (m *mac) paired(t *testing.T) *phone {
	t.Helper()
	p := launch(t, &memory{})
	p.until("pairing screen", func(s State) bool { return s.Phase == Unpaired })
	invited, err := m.local.InviteClient(t.Context(), "phone")
	if err != nil {
		t.Fatal(err)
	}
	p.Pair(invited.Invitation)
	p.until("assistant", func(s State) bool { return s.Phase == Ready && len(s.Assistants) == 1 })
	return p
}

func (s State) chat(title string) Chat {
	i := slices.IndexFunc(s.Chats, func(c Chat) bool { return c.Title == title })
	if i < 0 {
		return Chat{}
	}
	return s.Chats[i]
}

func (s State) says(kind, text string) bool {
	return s.Open != nil && slices.ContainsFunc(s.Open.Messages, func(m Message) bool { return m.Kind == kind && m.Text == text })
}

func TestReplyStreamsAndIsThereAfterARelaunch(t *testing.T) {
	more := make(chan struct{})
	m := newMac(t, func(_ string, r output) {
		r.text("Good ")
		select {
		case <-more:
		case <-r.r.Context().Done():
			return
		}
		r.text("morning.")
		r.end("Good morning.")
	})
	p := m.paired(t)
	p.Open(mainPrefix + m.ada)
	p.until("open chat", func(s State) bool { return s.Open != nil && !s.Open.Loading })
	p.Send("Hello")
	s := p.until("partial reply", func(s State) bool { return s.says(kindReply, "Good") })
	if !s.Open.Working || !s.says(kindMine, "Hello") {
		t.Fatalf("while streaming: %+v", s.Open)
	}
	p.until("Ada working in the list", func(s State) bool { return s.chat("Ada").State == Working })

	p.SetActive(false)
	close(more)
	p.SetActive(true)
	s = p.until("whole reply", func(s State) bool { return s.says(kindReply, "Good morning.") && !s.Open.Working })
	mine := 0
	for _, x := range s.Open.Messages {
		if x.Kind == kindMine {
			mine++
		}
	}
	if mine != 1 {
		t.Fatalf("the message shows %d times: %+v", mine, s.Open.Messages)
	}

	again := launch(t, p.store)
	s = again.until("saved chat", func(s State) bool { return s.chat("Ada").Preview == "Good morning." })
	if s.chat("Ada").State != Idle {
		t.Fatalf("Ada is %s", s.chat("Ada").State)
	}
}

func TestQuestionWaitsAndIsAnswered(t *testing.T) {
	m := newMac(t, func(last string, r output) {
		if strings.Contains(last, "fri") {
			r.end("Friday it is.")
			return
		}
		r.call("ask_user", `{"question":"Which day?","options":[{"id":"mon","label":"Monday"},{"id":"fri","label":"Friday"}]}`)
	})
	p := m.paired(t)
	p.Open(mainPrefix + m.ada)
	p.Send("Plan the release")
	s := p.until("question", func(s State) bool { return s.Open != nil && len(s.Open.Questions) == 1 })
	if c := s.chat("Ada"); c.State != Waiting || c.Preview != "Which day?" {
		t.Fatalf("row = %+v", c)
	}
	p.Answer(s.Open.Questions[0].ID, "fri", "")
	s = p.until("answer", func(s State) bool { return s.says(kindReply, "Friday it is.") && !s.Open.Working })
	if len(s.Open.Questions) != 0 {
		t.Fatalf("question still shown: %+v", s.Open.Questions)
	}
	p.until("Ada idle", func(s State) bool { return s.chat("Ada").State == Idle })
}

func TestStopEndsTheTurn(t *testing.T) {
	m := newMac(t, func(_ string, r output) {
		r.text("One, two")
		<-r.r.Context().Done()
	})
	p := m.paired(t)
	p.Open(mainPrefix + m.ada)
	p.Send("Count")
	p.until("partial reply", func(s State) bool { return s.says(kindReply, "One, two") })
	p.Stop()
	p.until("stopped turn", func(s State) bool {
		return !s.Open.Working && slices.ContainsFunc(s.Open.Messages, func(m Message) bool { return m.Kind == kindNote && strings.HasPrefix(m.Text, "Stopped") })
	})
}

func TestStopEndsATurnThatHasNotAnswered(t *testing.T) {
	m := newMac(t, func(last string, r output) {
		if strings.Contains(last, "Hello") {
			r.end("Hi.")
			return
		}
		<-r.r.Context().Done()
	})
	p := m.paired(t)
	p.Open(mainPrefix + m.ada)
	p.Send("Hello")
	p.until("first reply", func(s State) bool { return s.says(kindReply, "Hi.") && !s.Open.Working })
	p.Send("Think")
	p.until("second turn", func(s State) bool { return s.says(kindMine, "Think") && s.Open.Activity == "Thinking" })
	p.Stop()
	p.until("sign of stopping", func(s State) bool { return s.Open.Stopping && s.Open.Activity == "Stopping" })
	p.until("stopped turn", func(s State) bool { return !s.Open.Working })
}

func TestProjectChatIsListedAndRead(t *testing.T) {
	m := newMac(t, func(_ string, r output) { r.end("Planted.") })
	project := filepath.Join(t.TempDir(), "garden")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	project, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	path, err := client.SocketPath(m.data, project)
	if err != nil {
		t.Fatal(err)
	}
	h, err := hosted.Listen(hosted.Options{SocketPath: path, Runtime: m.runtime(project)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if serveErr := <-done; serveErr != nil {
			t.Error(serveErr)
		}
	})
	local := client.New(path)
	started, err := local.Start(ctx, hostwire.StartRequest{RequestID: "a", Prompt: "Plant tulips"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = local.Follow(ctx, started.Run.RunID, client.Latest(), func(hostwire.Frame) error { return nil }); err != nil {
		t.Fatal(err)
	}
	p := m.paired(t)
	s := p.until("project chat", func(s State) bool { return s.chat("Plant tulips").State == Done })
	if c := s.chat("Plant tulips"); c.Project != "garden" || c.Assistant != "" {
		t.Fatalf("row = %+v", c)
	}
	p.Open(s.chat("Plant tulips").ID)
	s = p.until("transcript", func(s State) bool { return s.says(kindReply, "Planted.") })
	if s.Open.CanSend || !strings.HasPrefix(s.Open.Messages[2].Text, "Worked for") {
		t.Fatalf("open = %+v", s.Open)
	}
}

func TestMessageOutlivesALostConnection(t *testing.T) {
	m := newMac(t, func(_ string, r output) { r.end("Hi.") })
	p := m.paired(t)
	p.Open(mainPrefix + m.ada)
	p.until("open chat", func(s State) bool { return s.Open != nil && !s.Open.Loading })
	address := m.address
	m.stop()
	p.Send("Hello")
	p.until("returned message", func(s State) bool {
		return s.Open != nil && s.Open.Unsent == "Hello" && s.Open.Problem != "" && !s.Open.Working
	})
	p.Refresh()
	p.Refresh()
	p.until("offline", func(s State) bool { return s.Phase == Offline })
	m.serve(address)
	p.Send("Hello")
	p.until("reply", func(s State) bool { return s.Phase == Ready && s.says(kindReply, "Hi.") })
	view, err := m.runtime(m.home).ReadAssistantChat(t.Context(), m.ada)
	if err != nil || len(view.Turns) != 1 {
		t.Fatalf("the host has %d turns, %v; want one", len(view.Turns), err)
	}
}

func TestUsedInvitationAndRevocationAreExplained(t *testing.T) {
	m := newMac(t, func(_ string, r output) { r.end("Hi.") })
	invited, err := m.local.InviteClient(t.Context(), "phone")
	if err != nil {
		t.Fatal(err)
	}
	p := launch(t, &memory{})
	p.Pair("hello")
	p.until("refusal of other text", func(s State) bool { return strings.Contains(s.Problem, "not an invitation") })
	p.Pair(invited.Invitation)
	p.until("pairing", func(s State) bool { return s.Phase == Ready })
	other := launch(t, &memory{})
	other.Pair(invited.Invitation)
	other.until("used invitation", func(s State) bool { return s.Phase == Unpaired && strings.Contains(s.Problem, "already used") })

	if err = m.local.RevokeClient(t.Context(), "phone"); err != nil {
		t.Fatal(err)
	}
	p.Refresh()
	p.until("revocation", func(s State) bool { return s.Phase == Refused })
	p.Unpair()
	s := p.until("pairing screen", func(s State) bool { return s.Phase == Unpaired })
	if data, _ := p.store.Get(); len(data) != 0 || len(s.Chats) != 0 {
		t.Fatalf("kept %d bytes and %d chats", len(data), len(s.Chats))
	}
}
