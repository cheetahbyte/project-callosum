package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/terminalapi"
)

// callosumHost serves the parts of a host's protocol that a session uses. A
// test sends the frames of the one run it watches.
type callosumHost struct {
	workspace string
	frames    chan client.Frame
	starts    chan client.StartRequest
	cancels   chan string
	steers    chan client.SteerRequest

	mu        sync.Mutex
	steer     func(w http.ResponseWriter, req client.SteerRequest) // answers steering; nil accepts it as pending
	gone      bool                                                 // the host no longer knows the run
	dropStart int                                                  // starts to accept without answering
	latest    client.Snapshot
	tools     []client.ToolOperation
	turn      client.DetailedTurn
	socket    string
	axonMCP   bool
	models    []client.Model
	context   *client.ContextUsage
	textOnly  bool
	refuse    bool
	received  [][]byte
	saved     []client.ConversationSummary
	handler   http.Handler
}

func startCallosumHost(t *testing.T) (*callosumHost, *client.Client) {
	t.Helper()
	h := &callosumHost{
		models:    []client.Model{{Upstream: "demo", ID: "team/m", Efforts: []string{"low", "high"}}},
		workspace: t.TempDir(), frames: make(chan client.Frame, 64),
		starts: make(chan client.StartRequest, 8), cancels: make(chan string, 8),
		steers: make(chan client.SteerRequest, 8), turn: client.DetailedTurn{Position: 1, Retained: true},
	}
	reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"version": 1, "models": h.models})
	})
	mux.HandleFunc("GET /v1/host", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, client.HostInfo{Durable: true, Workspace: h.workspace, AxonMCP: h.axonMCP, Attachments: !h.textOnly})
	})
	mux.HandleFunc("POST /v1/runs", func(w http.ResponseWriter, r *http.Request) {
		var req client.StartRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		var received [][]byte
		for _, path := range req.Attachments {
			data, _ := os.ReadFile(path)
			received = append(received, data)
		}
		h.mu.Lock()
		h.received = received
		refuse := h.refuse
		h.mu.Unlock()
		h.starts <- req
		if refuse {
			w.WriteHeader(http.StatusConflict)
			reply(w, map[string]any{"error": map[string]any{"code": client.CodeBusy, "message": "start refused"}})
			return
		}
		h.mu.Lock()
		drop := h.dropStart > 0
		h.dropStart--
		h.mu.Unlock()
		if drop {
			panic(http.ErrAbortHandler)
		}
		reply(w, client.StartResponse{Run: client.Snapshot{RunID: "run-" + req.Prompt, ConversationID: "conv", Upstream: "demo", Model: "m"}})
	})
	mux.HandleFunc("GET /v1/runs/{id}/events", h.handleEvents)
	mux.HandleFunc("GET /v1/runs/{id}/operations", func(w http.ResponseWriter, _ *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		reply(w, map[string]any{"operations": h.tools})
	})
	mux.HandleFunc("POST /v1/runs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		h.cancels <- r.PathValue("id")
		reply(w, client.Snapshot{RunID: r.PathValue("id"), Status: client.StatusStopping})
	})
	mux.HandleFunc("POST /v1/runs/{id}/steer", h.handleSteer)
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, _ *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		threads := h.saved
		if threads == nil {
			threads = []client.ConversationSummary{{ID: "conv", Workspace: h.workspace}}
		}
		reply(w, map[string]any{"version": 1, "threads": threads})
	})
	mux.HandleFunc("GET /v1/conversations/{id}", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, h.latest)
	})
	mux.HandleFunc("GET /v1/conversations/{id}/context", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.context == nil {
			http.NotFound(w, r)
			return
		}
		reply(w, struct {
			Version int `json:"version"`
			client.ContextUsage
		}{1, *h.context})
	})
	mux.HandleFunc("GET /v1/conversations/{id}/turns", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"version": 1, "turns": []client.DetailedTurn{h.turn}})
	})
	mux.HandleFunc("GET /v1/runs/{id}/operations/{operation}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "run-one" || r.PathValue("operation") != "t1" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"unknown_run","message":"unknown"}}`))
			return
		}
		reply(w, map[string]any{"version": 1, "call": client.SavedCall{
			OperationID: "t1", Tool: "read", State: "confirmed", Outcome: "ok", Arguments: `{"path":"a"}`, Result: &client.SavedResult{Content: `{"content":"whole"}`},
		}})
	})
	if resolved, err := filepath.EvalSymlinks(h.workspace); err == nil {
		h.workspace = resolved
	}
	dir, err := os.MkdirTemp("", "callosum") // a socket path must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	h.socket = socket
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	h.handler = mux
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	c, err := client.Open(t.Context(), client.Options{Socket: socket})
	if err != nil {
		t.Fatal(err)
	}
	return h, c
}

func (h *callosumHost) handleEvents(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	gone := h.gone
	h.mu.Unlock()
	if gone {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"unknown_run","message":"unknown run"}}`))
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
	for {
		select {
		case f := <-h.frames:
			if f.Event == nil && f.Snapshot == nil {
				panic(http.ErrAbortHandler) // the connection breaks
			}
			_ = json.NewEncoder(w).Encode(f)
			_ = http.NewResponseController(w).Flush()
			if f.Event != nil && f.Event.Kind == client.EventOutcome {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}

func (h *callosumHost) handleSteer(w http.ResponseWriter, r *http.Request) {
	var req client.SteerRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	h.mu.Lock()
	answer := h.steer
	h.mu.Unlock()
	h.steers <- req
	if answer != nil {
		answer(w, req)
		return
	}
	_ = json.NewEncoder(w).Encode(client.SteerResponse{SteeringID: "steer-" + req.Message, State: "pending"})
}

func startCallosumSession(t *testing.T) (*callosumHost, *callosumSession) {
	t.Helper()
	h, c := startCallosumHost(t)
	s := newCallosumSession(t.Context(), c)
	t.Cleanup(func() { _ = s.Close() })
	return h, s
}

func callosumReceive[T any](t *testing.T, from <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-from:
		return v
	case <-time.After(conversationWait):
		t.Fatalf("no %s", what)
		panic("unreachable")
	}
}

func describeNote(n terminalapi.Notification) string {
	switch {
	case n.OpStarted != nil:
		return "start " + n.OpStarted.OperationID
	case n.OpFinished != nil:
		s := "finish " + n.OpFinished.Outcome
		if n.OpFinished.Error != nil {
			s += ": " + n.OpFinished.Error.Message
		}
		return s
	case n.StateChanged != nil:
		return "model " + n.StateChanged.Model + " " + n.StateChanged.Thinking
	case n.Event == nil:
		return n.Type
	}
	e := n.Event
	s := string(e.Kind)
	switch {
	case e.Call != nil:
		s += " " + e.Parent + ">" + e.Call.CallID + " " + e.Call.Name + string(e.Call.Args)
		if e.Message != nil {
			s += " = " + e.Message.Text()
			if e.Message.IsError {
				s += " (error)"
			}
		}
	case e.Message != nil:
		s += " " + e.Message.Text()
	default:
		s += " " + e.Delta.Text + e.Text
	}
	return s
}

// expectNotes checks the next notifications, in order.
func expectNotes(t *testing.T, s *callosumSession, want ...string) {
	t.Helper()
	for _, w := range want {
		if got := describeNote(callosumReceive(t, s.notes, "notification "+w)); got != w {
			t.Fatalf("notification = %q, want %q", got, w)
		}
	}
}

func textFrame(cursor uint64, text string) client.Frame {
	return client.Frame{Cursor: cursor, Event: &client.Event{Kind: client.EventText, Text: text}}
}

func toolFrame(cursor uint64, tool client.Tool) client.Frame {
	return client.Frame{Cursor: cursor, Event: &client.Event{Kind: client.EventTool, Tool: &tool}}
}

func activityFrame(cursor uint64, op client.OperationActivity) client.Frame {
	return client.Frame{Cursor: cursor, Event: &client.Event{Kind: client.EventDiagnostic, Diagnostic: &client.Diagnostic{
		Kind: "activity", Activity: &client.RunActivity{Operation: &op},
	}}}
}

func outcomeFrame(cursor uint64, res client.Result) client.Frame {
	return client.Frame{Cursor: cursor, Event: &client.Event{Kind: client.EventOutcome, Result: &res}}
}

func TestCallosumPromptStreamsAndContinuesConversation(t *testing.T) {
	h, s := startCallosumSession(t)
	s.upstream, s.model, s.effort = "demo", "m", "high"
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	first := callosumReceive(t, h.starts, "start")
	if !first.Background || first.ConversationID != "" || first.Upstream != "demo" || first.Model != "m" || first.Effort != "high" || first.RequestID == "" {
		t.Fatalf("first start = %+v", first)
	}
	if err := s.Prompt(t.Context(), "too early", nil); err == nil {
		t.Fatal("a second prompt was accepted during a run")
	}
	code := 2
	started := client.Tool{OperationID: "t1", Name: "shell", Phase: client.ToolStarted}
	ended := client.Tool{OperationID: "t1", Name: "shell", Phase: client.ToolFinished, Outcome: "ok", ExitCode: &code}
	h.frames <- textFrame(1, "Testing.")
	h.frames <- toolFrame(2, started)
	h.frames <- activityFrame(3, client.OperationActivity{Tool: started, Command: "go test"})
	h.frames <- toolFrame(4, ended)
	h.frames <- activityFrame(5, client.OperationActivity{Tool: ended, Command: "go test", Stdout: "FAIL\n"})
	h.frames <- textFrame(6, "It fails.")
	h.frames <- outcomeFrame(7, client.Result{Outcome: "completed", CommentaryEnds: []int{len("Testing.")}})
	expectNotes(t, s,
		"start run-one",
		"notice Callosum conversation conv",
		"model demo/m ",
		"delta Testing.",
		`tool_start >t1 bash{"command":"go test"}`,
		`tool_end >t1 bash{"command":"go test"} = FAIL`+"\nExit code 2 (error)",
		"delta It fails.",
		"assistant It fails.",
		"finish completed",
	)

	if err := s.Prompt(t.Context(), "two", nil); err != nil {
		t.Fatal(err)
	}
	if second := callosumReceive(t, h.starts, "start"); !second.Background || second.ConversationID != "conv" || second.RequestID == first.RequestID {
		t.Fatalf("second start = %+v, want a new request in conversation conv", second)
	}
}

func TestCallosumReconnectRepeatsNothing(t *testing.T) {
	h, s := startCallosumSession(t)
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	read := client.Tool{OperationID: "t1", Name: "read", Phase: client.ToolFinished, Outcome: "ok"}
	write := client.Tool{OperationID: "t2", Name: "write", Phase: client.ToolFinished, Outcome: "ok", ChangedPath: "a.go"}
	h.mu.Lock()
	h.tools = []client.ToolOperation{{Tool: read, Seq: 1}, {Tool: write, Seq: 2}}
	h.mu.Unlock()
	h.frames <- toolFrame(1, read)
	h.frames <- textFrame(2, "Hel")
	h.frames <- client.Frame{}
	h.frames <- client.Frame{Cursor: 9, Snapshot: &client.Snapshot{RunID: "run-one", ConversationID: "conv", Status: client.StatusActive, Text: "Hello"}}
	h.frames <- outcomeFrame(10, client.Result{Outcome: "failed", Failure: &client.Failure{Message: "no quota"}})
	expectNotes(t, s,
		"start run-one", "notice Callosum conversation conv", "model demo/m ",
		"tool_start >t1 read", "tool_end >t1 read = ",
		"delta Hel",
		`tool_start >t2 write{"path":"a.go"}`, `tool_end >t2 write{"path":"a.go"} = `,
		"delta lo",
		"assistant Hello",
		"finish failed: no quota",
	)
}

func TestCallosumNestsScriptCalls(t *testing.T) {
	var got []string
	r := callosumRun{send: func(n terminalapi.Notification) { got = append(got, describeNote(n)) }}
	for _, f := range []client.Frame{
		toolFrame(1, client.Tool{OperationID: "p", Name: "code", Phase: client.ToolStarted}),
		toolFrame(2, client.Tool{OperationID: "c", ParentID: "p", Name: "grep", Phase: client.ToolStarted}),
		toolFrame(3, client.Tool{OperationID: "c", ParentID: "p", Name: "grep", Phase: client.ToolFinished, Outcome: "ok"}),
		toolFrame(4, client.Tool{OperationID: "p", Name: "code", Phase: client.ToolFinished, Outcome: "error"}),
		textFrame(5, "Done"),
	} {
		r.frame(f, &client.RunState{})
	}
	want := []string{
		"tool_start >p codemode", "tool_start p>c grep", "tool_end p>c grep = ",
		"tool_end >p codemode = Call ended: error (error)", "delta Done",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("notifications:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCallosumCancelWaitsForTheHost(t *testing.T) {
	h, s := startCallosumSession(t)
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	expectNotes(t, s, "start run-one", "notice Callosum conversation conv", "model demo/m ")
	if err := s.Abort(t.Context(), "run-one"); err != nil {
		t.Fatal(err)
	}
	if id := callosumReceive(t, h.cancels, "cancellation"); id != "run-one" {
		t.Fatalf("cancelled %q", id)
	}
	if st, _ := s.State(t.Context()); !st.Running {
		t.Fatal("the run counts as ended before the host said so")
	}
	h.frames <- outcomeFrame(1, client.Result{Outcome: "cancelled"})
	expectNotes(t, s, "assistant ", "finish aborted")
}

func TestCallosumLeaveKeepsTheRun(t *testing.T) {
	h, s := startCallosumSession(t)
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	s.Leave()
	callosumReceive(t, s.Done(), "end of the session")
	select {
	case id := <-h.cancels:
		t.Fatalf("leaving cancelled %s", id)
	default:
	}
	if err := s.Prompt(t.Context(), "two", nil); err == nil {
		t.Fatal("a closed session took a prompt")
	}
}

func TestCallosumResumeRejoinsTheActiveRun(t *testing.T) {
	h, s := startCallosumSession(t)
	h.latest = client.Snapshot{RunID: "run-old", ConversationID: "conv", Status: client.StatusActive, Upstream: "demo", Model: "m"}
	hello, err := s.hello(t.Context(), sessionTarget{dir: h.workspace, resume: "last"})
	if err != nil {
		t.Fatal(err)
	}
	st := hello.State
	if st.SessionID != "conv" || st.Model != "demo/m" || !st.Running || st.OperationID == nil || *st.OperationID != "run-old" {
		t.Fatalf("state = %+v", st)
	}
	h.frames <- client.Frame{Cursor: 4, Snapshot: &client.Snapshot{RunID: "run-old", ConversationID: "conv", Status: client.StatusActive, Text: "Half"}}
	h.frames <- outcomeFrame(5, client.Result{Outcome: "completed"})
	expectNotes(t, s, "start run-old", "delta Half", "assistant Half", "finish completed")
}

func TestCallosumKeepsToolResultsAsTheConversationDid(t *testing.T) {
	for name, tt := range map[string]struct{ resume, saved, want bool }{
		"new conversation":     {want: true},
		"resumed with results": {resume: true, saved: true, want: true},
		"resumed without them": {resume: true},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := startCallosumSession(t)
			h.latest = client.Snapshot{RunID: "run-old", ConversationID: "conv", Status: client.StatusEnded, Upstream: "demo", Model: "m"}
			h.turn.Retained = tt.saved
			target := sessionTarget{dir: h.workspace}
			if tt.resume {
				target.resume = "conv"
			}
			if _, err := s.hello(t.Context(), target); err != nil {
				t.Fatal(err)
			}
			if tt.resume && !tt.saved {
				expectNotes(t, s, "notice This conversation does not keep tool results between turns. Start a new one to keep them.")
			}
			if err := s.Prompt(t.Context(), "one", nil); err != nil {
				t.Fatal(err)
			}
			if got := callosumReceive(t, h.starts, "start"); got.Retain != tt.want {
				t.Fatalf("start keeps results: %t, want %t", got.Retain, tt.want)
			}
		})
	}
}

func TestCallosumReadsWholeSavedResults(t *testing.T) {
	_, s := startCallosumSession(t)
	if _, res, err := s.ToolResult(t.Context(), "t1"); res != nil || err != nil {
		t.Fatalf("result of an unknown call = %v, %v", res, err)
	}
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"t1", "run-one/t1"} {
		call, res, err := s.ToolResult(t.Context(), id)
		if err != nil || res == nil || res.Text() != "whole" || call.CallID != id || call.Name != "read" {
			t.Fatalf("result of %s = %+v, %+v, %v", id, call, res, err)
		}
	}
}

func TestCallosumResendsAnUnconfirmedStart(t *testing.T) {
	h, s := startCallosumSession(t)
	h.mu.Lock()
	h.dropStart = 2
	h.mu.Unlock()
	if err := s.Prompt(t.Context(), "one", nil); err == nil {
		t.Fatal("an unconfirmed start was reported as accepted")
	}
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	first := callosumReceive(t, h.starts, "start")
	for range 2 {
		if again := callosumReceive(t, h.starts, "start"); again.RequestID != first.RequestID {
			t.Fatalf("resent as request %s, want %s", again.RequestID, first.RequestID)
		}
	}
}

func TestCallosumModelNeedsAProvider(t *testing.T) {
	if up, m, err := callosumModel("demo/org/m"); err != nil || up != "demo" || m != "org/m" {
		t.Fatalf("got %q, %q, %v", up, m, err)
	}
	for _, ref := range []string{"m", "/m", "demo/"} {
		if _, _, err := callosumModel(ref); err == nil {
			t.Errorf("model %q was accepted", ref)
		}
	}
}

func TestCallosumModelPickerDrivesNextTurn(t *testing.T) {
	h, s := startCallosumSession(t)
	a := attachUI{client: s, target: sessionTarget{}}
	for _, name := range []string{"model", "effort"} {
		cmd, _ := findCommand(name)
		if !a.commandSupported(cmd) {
			t.Fatalf("/%s hidden for Callosum", name)
		}
	}
	models := a.client.(modelControls)
	catalog, err := models.ModelCatalog(t.Context())
	if err != nil || len(catalog.Models) != 1 || catalog.Models[0] != "demo/team/m" {
		t.Fatalf("catalog=%+v err=%v", catalog, err)
	}
	picked, err := models.SetModel(t.Context(), catalog.Models[0])
	if err != nil || len(picked.Levels) != 2 {
		t.Fatalf("pick=%+v err=%v", picked, err)
	}
	if err := a.client.(thinkingControls).SetThinking(t.Context(), "high"); err != nil {
		t.Fatal(err)
	}
	if err := s.Prompt(t.Context(), "hello", nil); err != nil {
		t.Fatal(err)
	}
	req := <-h.starts
	if req.Upstream != "demo" || req.Model != "team/m" || req.Effort != "high" {
		t.Fatalf("wrong model sent: %+v", req)
	}
	if _, err := models.SetModel(t.Context(), catalog.Models[0]); err == nil {
		t.Fatal("changed model during active run")
	}
}

func TestCallosumInvokesInlineSkills(t *testing.T) {
	h, s := startCallosumSession(t)
	const text = "/skill:review check `/skill:literal` and /skill:docs /skill:review"
	if err := s.Prompt(t.Context(), text, nil); err != nil {
		t.Fatal(err)
	}
	req := callosumReceive(t, h.starts, "skill request")
	if req.Prompt != text || strings.Join(req.Skills, ",") != "review,docs" {
		t.Fatalf("prompt=%q skills=%v", req.Prompt, req.Skills)
	}
}

func TestCallosumSkillMenu(t *testing.T) {
	h, s := startCallosumSession(t)
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(h.workspace, ".agents", "skills", "review")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("---\nname: review\ndescription: Check changes\n---\nReview"), 0600); err != nil {
		t.Fatal(err)
	}
	hello, err := s.hello(t.Context(), sessionTarget{dir: h.workspace})
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range hello.Commands {
		if cmd.Name == "skill:review" && cmd.Kind == "skill" {
			return
		}
	}
	t.Fatal("missing /skill:review completion")
}

func TestCallosumWarnsOncePerUncertainOperation(t *testing.T) {
	h, s := startCallosumSession(t)
	for i, prompt := range []string{"one", "two"} {
		if err := s.Prompt(t.Context(), prompt, nil); err != nil {
			t.Fatal(err)
		}
		callosumReceive(t, h.starts, "start")
		h.frames <- childFrame(1, client.Diagnostic{Kind: "unknown_effect", Tool: "shell", OperationID: "a"})
		h.frames <- childFrame(2, client.Diagnostic{Kind: "unconfirmed", Tool: "shell", OperationID: "b"})
		h.frames <- childFrame(3, client.Diagnostic{Kind: "unknown_effect", Tool: "shell", OperationID: prompt})
		h.frames <- outcomeFrame(4, client.Result{Outcome: "completed"})
		expectNotes(t, s, "start run-"+prompt)
		if i == 0 {
			expectNotes(t, s, "notice Callosum conversation conv", "model demo/m ", "notice It is unknown what shell (operation a) changed.", "notice It is unknown what shell (operation b) changed.")
		}
		expectNotes(t, s, "notice It is unknown what shell (operation "+prompt+") changed.", "assistant ", "finish completed")
	}
}
