package runtime_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// Synthetic fixtures only: temporary directories and a scripted loopback hub.

const remoteWorkspace = "docs"

// computerHost is a runtime wired to a Computer hub on loopback.
type computerHost struct {
	rt        *runtime.Runtime
	hub       *computer.Hub
	addr      string
	workspace string
}

func newComputerHost(t *testing.T) *computerHost {
	t.Helper()
	hub, err := computer.OpenHub(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = hub.Serve(ctx, ln) }()
	t.Cleanup(func() { cancel(); <-done })
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt := runtime.New(runtime.Options{DataDir: filepath.Join(t.TempDir(), "data"), Workspace: workspace, Computers: hub})
	return &computerHost{rt: rt, hub: hub, addr: ln.Addr().String(), workspace: workspace}
}

// pair pairs a new Computer and returns its ID and state directory.
func (h *computerHost) pair(t *testing.T, name string) (id, stateDir string) {
	t.Helper()
	token, err := h.hub.NewPairing(name, h.addr, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	stateDir = t.TempDir()
	if id, err = computer.Pair(deadline(t), stateDir, token); err != nil {
		t.Fatal(err)
	}
	return id, stateDir
}

func (h *computerHost) awaitConnected(t *testing.T, id string, want bool) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		for _, c := range h.hub.Computers() {
			if c.ID == id && c.Connected == want {
				return
			}
		}
		if time.Now().After(until) {
			t.Fatalf("computer %s connected != %v", id, want)
		}
	}
}

// startAgent runs the real Computer process logic over dir, exposed as the
// workspace "docs", until the test ends.
func (h *computerHost) startAgent(t *testing.T, id, stateDir, dir string, editable bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	cfg := computer.AgentConfig{StateDir: stateDir, MinBackoff: 10 * time.Millisecond}
	if editable {
		cfg.EditWorkspaces = map[string]string{remoteWorkspace: dir}
	} else {
		cfg.Workspaces = map[string]string{remoteWorkspace: dir}
	}
	go func() {
		defer close(done)
		_ = computer.RunAgent(ctx, cfg)
	}()
	t.Cleanup(func() { cancel(); <-done })
	h.awaitConnected(t, id, true)
}

// peer is a scripted Computer: it registers like a real one but answers
// operations as the test says. It records every operation frame it receives.
type peer struct {
	t         *testing.T
	h         *computerHost
	id        string
	state     string
	drop      bool // close the connection on receiving an operation
	brokenAck bool // send ok without an edit result
	edit      bool // advertise fs.edit
	ops       chan computer.Frame
	n         atomic.Int32
	mu        sync.Mutex
	conn      *computer.Conn
}

func (h *computerHost) newPeer(t *testing.T, name string, drop bool) *peer {
	t.Helper()
	id, state := h.pair(t, name)
	return &peer{t: t, h: h, id: id, state: state, drop: drop, ops: make(chan computer.Frame, 16)}
}

// connect dials and registers once; it returns when the hub shows it connected.
func (p *peer) connect() {
	p.t.Helper()
	ident, err := computer.LoadOrCreateIdentity(p.state, "peer")
	if err != nil {
		p.t.Fatal(err)
	}
	raw, err := (&tls.Dialer{Config: computer.ClientTLS(ident, p.h.hub.Fingerprint())}).DialContext(p.t.Context(), "tcp", p.h.addr)
	if err != nil {
		p.t.Fatal(err)
	}
	conn := computer.NewConn(raw)
	hello := computer.Frame{Type: computer.TypeHello, Protocol: computer.ProtocolVersion, Capabilities: []computer.Capability{
		{Name: computer.CapList, Workspace: remoteWorkspace, ReadOnly: true},
		{Name: computer.CapRead, Workspace: remoteWorkspace, ReadOnly: true},
	}}
	if p.edit {
		hello.Capabilities = append(hello.Capabilities, computer.Capability{Name: computer.CapEdit, Workspace: remoteWorkspace})
	}
	if err = conn.Write(hello); err != nil {
		p.t.Fatal(err)
	}
	if f, err := conn.Read(computer.MaxFrameBytes); err != nil || f.Type != computer.TypeWelcome {
		p.t.Fatalf("welcome: %+v, %v", f, err)
	}
	p.mu.Lock()
	p.conn = conn
	p.mu.Unlock()
	go p.serve(conn, p.drop)
	p.t.Cleanup(func() { _ = conn.Close() })
	p.h.awaitConnected(p.t, p.id, true)
}

func (p *peer) serve(conn *computer.Conn, drop bool) {
	for {
		f, err := conn.Read(computer.MaxFrameBytes)
		if err != nil {
			return
		}
		switch f.Type {
		case computer.TypePing:
			_ = conn.Write(computer.Frame{Type: computer.TypePong})
		case computer.TypeOp:
			p.n.Add(1)
			p.ops <- f
			if drop {
				_ = conn.Close()
				return
			}
			if p.brokenAck {
				_ = conn.Write(computer.Frame{Type: computer.TypeOutcome, ID: f.ID, Status: computer.StatusOK})
			}
		}
	}
}

func (p *peer) awaitOp(t *testing.T) computer.Frame {
	t.Helper()
	select {
	case f := <-p.ops:
		return f
	case <-time.After(10 * time.Second):
		t.Fatal("no operation arrived at the computer")
		return computer.Frame{}
	}
}

// remoteRun runs one durable, retained run against the selected computer
// whose scripted model makes one call per entry of names and args.
func remoteRun(t *testing.T, h *computerHost, computerID string, gateway *scripted) (inference.Result, runtime.Accepted, error) {
	t.Helper()
	var seen events
	res, err := h.rt.Run(deadline(t), runtime.Request{
		Prompt: "look at the remote notes", Model: gateway.model(), Retain: true,
		Computer: computerID, ComputerWorkspace: remoteWorkspace,
	}, seen.observe)
	var acc runtime.Accepted
	if err == nil {
		acc = seen.accepted(t)
	}
	return res, acc, err
}

// toolResults is the text of every tool message of req.
func toolResults(req wire.Request) string {
	var b strings.Builder
	for _, m := range req.Messages {
		if m.Role != "tool" {
			continue
		}
		for _, blk := range m.Blocks {
			b.WriteString(blk.Text + "\n")
		}
	}
	return b.String()
}

func TestRunReadsAPairedComputerWorkspaceAndTracesToTheRun(t *testing.T) {
	h := newComputerHost(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("remote-fixture-line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, state := h.pair(t, "synthetic-box")
	h.startAgent(t, id, state, dir, false)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("l1", "computer_list", `{"path":"."}`), callBlock("r1", "computer_read", `{"path":"notes.txt"}`))
		}
		return answer("read it")
	})

	res, acc, err := remoteRun(t, h, id, gateway)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	reqs := gateway.requests()
	if names := toolNames(reqs[0]); !slices.Contains(names, "computer_list") || !slices.Contains(names, "computer_read") {
		t.Errorf("tools offered = %v", names)
	}
	got := toolResults(reqs[1])
	if !strings.Contains(got, "remote-fixture-line") || !strings.Contains(got, "notes.txt") {
		t.Errorf("tool results do not carry the remote files: %q", got)
	}
	rec, err := h.rt.RunRecord(deadline(t), acc.RunID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"computer_list:allowed:ok:none", "computer_read:allowed:ok:none"}
	if got := operations(rec); !slices.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
	for _, e := range rec.Entries {
		if e.Operation != nil && !strings.Contains(toolResults(reqs[1]), `"operation_id":"`+e.Operation.ID+`"`) {
			t.Errorf("result does not name the history operation %s", e.Operation.ID)
		}
	}
}

func TestOutsideComputerPathDoesNotSuggestLocalShell(t *testing.T) {
	h := newComputerHost(t)
	id, _ := h.pair(t, "fixture")
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("r1", "computer_read", `{"path":"../notes.txt"}`))
		}
		return answer("outside")
	})
	if _, _, err := remoteRun(t, h, id, gateway); err != nil {
		t.Fatal(err)
	}
	got := toolResults(gateway.requests()[1])
	if !strings.Contains(got, "remote workspace") || strings.Contains(got, "use shell") {
		t.Errorf("expected remote path rejection without local fallback advice, got %q", got)
	}
}

func TestComputerToolsAreOnlyOfferedWhenSelected(t *testing.T) {
	h := newComputerHost(t)
	gateway := newScripted(t, func(int, wire.Request) string { return answer("ok") })
	if _, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "hi", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	if names := toolNames(gateway.requests()[0]); slices.Contains(names, "computer_read") || slices.Contains(names, "computer_list") || slices.Contains(names, "computer_edit") {
		t.Errorf("tools offered without a computer: %v", names)
	}
}

func TestComputerSelectionIsValidatedBeforeAnythingRuns(t *testing.T) {
	h := newComputerHost(t)
	bare, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("ok") })
	cases := map[string]struct {
		rt  *runtime.Runtime
		req runtime.Request
	}{
		"workspace missing": {h.rt, runtime.Request{Computer: "c1"}},
		"computer missing":  {h.rt, runtime.Request{ComputerWorkspace: "docs"}},
		"no hub":            {bare, runtime.Request{Computer: "c1", ComputerWorkspace: "docs"}},
		"side question":     {h.rt, runtime.Request{Computer: "c1", ComputerWorkspace: "docs", AskDuring: "run"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.req.Prompt, c.req.Model = "hi", gateway.model()
			_, err := c.rt.Run(deadline(t), c.req, nil)
			var in *inference.InputError
			if !errors.As(err, &in) {
				t.Fatalf("err = %v, want an InputError", err)
			}
		})
	}
	if n := len(gateway.requests()); n != 0 {
		t.Errorf("model was contacted %d times", n)
	}
}

func TestDisconnectMidOperationIsInterruptedAndNeverReplayed(t *testing.T) {
	h := newComputerHost(t)
	p := h.newPeer(t, "flaky-box", true)
	p.connect()
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("r1", "computer_read", `{"path":"notes.txt"}`))
		}
		return answer("could not read")
	})

	res, acc, err := remoteRun(t, h, p.id, gateway)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	op := p.awaitOp(t)
	rec, err := h.rt.RunRecord(deadline(t), acc.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_read:allowed:error:unknown"}; !slices.Equal(got, want) {
		t.Fatalf("operations = %v, want %v", got, want)
	}
	if !hasOperation(rec, op.ID) {
		t.Errorf("computer saw operation %q, which is not an operation of the run", op.ID)
	}
	if got := toolResults(gateway.requests()[1]); !strings.Contains(got, computer.StatusInterrupted) {
		t.Errorf("model was not told the operation was interrupted: %q", got)
	}

	// The Computer comes back: nothing is replayed.
	p.drop = false
	p.connect()
	time.Sleep(300 * time.Millisecond)
	if n := p.n.Load(); n != 1 {
		t.Errorf("computer received %d operation frames, want 1", n)
	}
}

func TestUnconfirmedComputerEditIsUnknownAndNeverReplayed(t *testing.T) {
	for _, tc := range []struct {
		name, notice string
		drop         bool
	}{
		{"disconnect", "interrupted", true},
		{"malformed confirmation", "do not repeat it without checking", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newComputerHost(t)
			p := h.newPeer(t, "editor", tc.drop)
			p.edit, p.brokenAck = true, !tc.drop
			p.connect()
			gateway := newScripted(t, func(n int, _ wire.Request) string {
				if n == 0 {
					return calls(callBlock("e1", "computer_edit", computerEditArgs("notes.txt", "before", "after", "rev")))
				}
				return answer("could not confirm")
			})
			_, acc, err := remoteRun(t, h, p.id, gateway)
			if err != nil {
				t.Fatal(err)
			}
			op := p.awaitOp(t)
			rec, err := h.rt.RunRecord(deadline(t), acc.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := operations(rec), []string{"computer_edit:allowed:error:unknown"}; !slices.Equal(got, want) {
				t.Errorf("operations = %v, want %v", got, want)
			}
			if op.Capability != computer.CapEdit || !hasOperation(rec, op.ID) {
				t.Errorf("unexpected operation frame: %+v", op)
			}
			if got := toolResults(gateway.requests()[1]); !strings.Contains(got, tc.notice) {
				t.Errorf("tool result = %q, want %q", got, tc.notice)
			}
			if tc.drop {
				p.drop = false
				p.connect()
			}
			select {
			case f := <-p.ops:
				t.Errorf("unexpected replay: %+v", f)
			case <-time.After(150 * time.Millisecond):
			}
		})
	}
}

func hasOperation(rec runtime.RunRecord, id string) bool {
	for _, e := range rec.Entries {
		if e.Operation != nil && e.Operation.ID == id {
			return true
		}
	}
	return false
}

func TestUnavailableComputerNeverFallsBackToAnotherOrTheLocalWorkspace(t *testing.T) {
	h := newComputerHost(t)
	absent := h.newPeer(t, "absent-box", false) // paired, never connects
	other := h.newPeer(t, "other-box", false)
	other.connect()
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("r1", "computer_read", `{"path":"notes.txt"}`))
		}
		return answer("unavailable")
	})
	// A local file of the same name must not be served instead.
	if err := os.WriteFile(filepath.Join(h.workspace, "notes.txt"), []byte("LOCAL-FALLBACK"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, acc, err := remoteRun(t, h, absent.id, gateway)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	rec, err := h.rt.RunRecord(deadline(t), acc.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_read:allowed:error:none"}; !slices.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
	got := toolResults(gateway.requests()[1])
	if !strings.Contains(got, computer.StatusDisconnected) || strings.Contains(got, "LOCAL-FALLBACK") {
		t.Errorf("tool result = %q, want a disconnected status and no fallback content", got)
	}
	time.Sleep(100 * time.Millisecond)
	if n := other.n.Load(); n != 0 {
		t.Errorf("another computer received %d operations", n)
	}
}

func TestRunEditsAPairedComputerFileUsingItsReadRevision(t *testing.T) {
	h := newComputerHost(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, state := h.pair(t, "editor")
	h.startAgent(t, id, state, dir, true)
	writer, err := localtools.OpenWritable(dir)
	if err != nil {
		t.Fatalf("idle computer holds the workspace writer slot: %v", err)
	}
	if closeErr := writer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	var rev string
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("r1", "computer_read", `{"path":"notes.txt"}`))
		case 1:
			var report struct{ Result struct{ Revision string } }
			if decodeErr := json.Unmarshal([]byte(toolResults(req)), &report); decodeErr != nil || report.Result.Revision == "" {
				t.Errorf("computer read did not return a revision: %s (%v)", toolResults(req), decodeErr)
				return answer("read failed")
			}
			rev = report.Result.Revision
			return calls(callBlock("e1", "computer_edit", computerEditArgs("notes.txt", "before", "after", rev)))
		}
		return answer("finished")
	})

	res, acc, err := remoteRun(t, h, id, gateway)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if got, readErr := root.ReadFile("notes.txt"); readErr != nil || string(got) != "after\n" {
		t.Fatalf("remote file = %q, %v", got, readErr)
	}
	rec, err := h.rt.RunRecord(deadline(t), acc.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_read:allowed:ok:none", "computer_edit:allowed:ok:confirmed"}; !slices.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
	for _, entry := range rec.Entries {
		if entry.Change != nil {
			t.Errorf("remote edit was recorded as a local workspace change: %+v", entry.Change)
		}
	}
	var report struct {
		OperationID string `json:"operation_id"`
		Status      string
		Result      struct{ Path, Revision string }
	}
	results := strings.Split(strings.TrimSpace(toolResults(gateway.requests()[2])), "\n")
	if got := results[len(results)-1]; json.Unmarshal([]byte(got), &report) != nil ||
		report.Status != "ok" || report.Result.Path != "notes.txt" || report.Result.Revision == "" ||
		report.Result.Revision == rev || !hasOperation(rec, report.OperationID) {
		t.Errorf("expected confirmed result with new revision and run operation: %s", got)
	}
}

func computerEditArgs(path, old, newText, revision string) string {
	b, _ := json.Marshal(map[string]string{"path": path, "old": old, "new": newText, "revision": revision})
	return string(b)
}

func TestComputerEditIsDeniedOnAReadOnlyComputer(t *testing.T) {
	h := newComputerHost(t)
	p := h.newPeer(t, "reader", false)
	p.connect()
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("e1", "computer_edit", `{"path":"notes.txt","old":"before","new":"after","revision":"old"}`))
		}
		return answer("denied")
	})
	_, acc, err := remoteRun(t, h, p.id, gateway)
	if err != nil {
		t.Fatal(err)
	}
	if got := toolResults(gateway.requests()[1]); !strings.Contains(got, `"status":"denied"`) {
		t.Fatalf("tool result = %q, want denied", got)
	}
	rec, err := h.rt.RunRecord(deadline(t), acc.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_edit:allowed:error:none"}; !slices.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
	if n := p.n.Load(); n != 0 {
		t.Errorf("computer received %d operations", n)
	}
}

func TestUnadvertisedWorkspaceIsDeniedWithoutReachingTheComputer(t *testing.T) {
	h := newComputerHost(t)
	p := h.newPeer(t, "box", false)
	p.connect()
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("r1", "computer_read", `{"path":"notes.txt"}`))
		}
		return answer("denied")
	})
	var seen events
	_, err := h.rt.Run(deadline(t), runtime.Request{Prompt: "x", Model: gateway.model(), Computer: p.id, ComputerWorkspace: "secret"}, seen.observe)
	if err != nil {
		t.Fatal(err)
	}
	if got := toolResults(gateway.requests()[1]); !strings.Contains(got, computer.StatusDenied) {
		t.Errorf("tool result = %q, want denied", got)
	}
	if n := p.n.Load(); n != 0 {
		t.Errorf("computer received %d operations", n)
	}
}
