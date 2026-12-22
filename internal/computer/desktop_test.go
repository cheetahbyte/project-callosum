package computer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

type desktopProbe struct {
	started chan string
	closed  chan string
}

func (p *desktopProbe) Handle(ctx context.Context, owner string, r desktop.Request) (desktop.Response, error) {
	p.started <- owner
	if r.Action == "click" {
		<-ctx.Done()
		return desktop.Response{}, ctx.Err()
	}
	return desktop.Response{Text: "observed"}, nil
}
func (p *desktopProbe) Disconnect(owner string) { p.closed <- owner }

func TestDesktopRequiresExplicitGuest(t *testing.T) {
	e := hubTestStart(t, t.TempDir())
	id, cid := hubTestPaired(t, e)
	_ = testPeerConnect(t, e, id, cid, hubTestCaps(CapRead))
	req := Request{Computer: cid, Capability: CapDesktop, Workspace: desktop.Workspace, Args: json.RawMessage(`{"action":"inspect"}`)}
	if out := e.hub.Do(t.Context(), req, nil); out.Status != StatusDenied {
		t.Fatalf("file pairing offered desktop: %+v", out)
	}
}

func TestDesktopRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e := hubTestStart(t, t.TempDir())
	dir := t.TempDir()
	token, err := e.hub.NewPairing("vm", e.addr, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	id, err := Pair(ctx, dir, token)
	if err != nil {
		t.Fatal(err)
	}
	probe := &desktopProbe{make(chan string, 2), make(chan string, 1)}
	done := make(chan error, 1)
	go func() { done <- RunAgent(ctx, AgentConfig{StateDir: dir, Desktop: probe}) }()
	req := Request{Computer: id, Capability: CapDesktop, Workspace: desktop.Workspace, Args: json.RawMessage(`{"action":"inspect"}`), Wait: time.Second}
	out := e.hub.Do(ctx, req, nil)
	if out.Status != StatusOK || !strings.Contains(string(out.Result), "observed") {
		t.Fatalf("inspect: %+v", out)
	}
	owner := <-probe.started
	req.Args = json.RawMessage(`{"action":"click"}`)
	result := make(chan Outcome, 1)
	go func() { result <- e.hub.Do(ctx, req, nil) }()
	select {
	case next := <-probe.started:
		if owner == "" || owner != next {
			t.Fatal("wrong owner")
		}
	case <-ctx.Done():
		t.Fatal("no click")
	}
	if err := e.hub.Revoke(id); err != nil {
		t.Fatal(err)
	}
	if out := <-result; out.Status != StatusInterrupted {
		t.Fatalf("expected uncertain click on revoke: %+v", out)
	}
	select {
	case released := <-probe.closed:
		if owner != released {
			t.Fatal("wrong owner released")
		}
	case <-ctx.Done():
		t.Fatal("revoked guest did not release")
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, ErrRejected) {
		t.Fatal(err)
	}
}

func TestConnectedComputerRunsShellInSelectedWorkspace(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "here"), []byte("this-computer"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e := hubTestStart(t, t.TempDir())
	state := t.TempDir()
	token, err := e.hub.NewPairing("native", e.addr, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	id, err := Pair(ctx, state, token)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- RunAgent(ctx, AgentConfig{StateDir: state, Native: true, Workspaces: map[string]string{"sample": dir}})
	}()
	req := Request{Computer: id, Workspace: "sample", Capability: CapShell, Args: json.RawMessage(`{"command":"cat here"}`), Wait: time.Second}
	out := e.hub.Do(ctx, req, nil)
	if out.Status != StatusOK || !strings.Contains(string(out.Result), "this-computer") {
		t.Errorf("shell: %+v", out)
	}
	req.Workspace = "missing"
	if out = e.hub.Do(ctx, req, nil); out.Status != StatusDenied {
		t.Errorf("missing workspace: %+v", out)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type lostInput struct{}

func (lostInput) Handle(context.Context, string, desktop.Request) (desktop.Response, error) {
	return desktop.Response{}, desktop.ErrUnknownOutcome
}
func (lostInput) Disconnect(string) {}

func TestUnconfirmedDesktopActionAfterCancellation(t *testing.T) {
	a := agent{cfg: AgentConfig{Desktop: lostInput{}}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	outcome := a.performDesktop(ctx, Frame{Workspace: desktop.Workspace, Args: json.RawMessage(`{"action":"click"}`)})
	if outcome.Status != StatusInterrupted {
		t.Fatalf("a sent click may already have happened: %+v", outcome)
	}
}
