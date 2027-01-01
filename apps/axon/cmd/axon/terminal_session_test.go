package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
	"github.com/cheetahbyte/project-callosum/client"
)

type lifecycleSession struct {
	terminalSession
	events string
}

func (c *lifecycleSession) Leave() { c.events += "leave " }

func TestCloseSessionLeavesBeforeCancelling(t *testing.T) {
	c := new(lifecycleSession)
	a := attachUI{client: c, endSession: func() { c.events += "cancel" }}
	a.closeSession()
	if c.events != "leave cancel" {
		t.Fatalf("got %q", c.events)
	}
}

func TestSessionOpenedAfterTheUserLeftIsClosed(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	s := newMemorySession()
	release := make(chan struct{})
	open := func(ctx context.Context, _ sessionTarget) openedSession {
		<-ctx.Done()
		<-release
		return openedSession{client: s}
	}
	keys := make(chan tui.Key)
	close(keys)
	a, err := openTerminalSession(&tui.Terminal{}, keys, nil, sessionTarget{dir: t.TempDir()}, config.Settings{}, open)
	if a != nil || err != nil {
		t.Fatalf("leaving during the start gave %v, %v", a, err)
	}
	close(release)
	if got := callosumReceive(t, s.calls, "close"); got.method != "close" {
		t.Fatalf("the abandoned session got %q, want close", got.method)
	}
}

func installFakeCallosum(t *testing.T, h *callosumHost) (ran string) {
	t.Helper()
	bin, ran := isolateHomes(t)
	home, err := os.MkdirTemp("", "callosum")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("CALLOSUM_HOME", home)
	if err := os.Mkdir(filepath.Join(home, "host"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(h.workspace))
	l, err := net.Listen("unix", filepath.Join(home, "host", hex.EncodeToString(sum[:8])+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h.handler, ReadHeaderTimeout: conversationWait}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	if _, err := os.Stat(filepath.Join(bin, "callosum")); err != nil {
		t.Fatal(err)
	}
	return ran
}

func TestOpenCallosumSessionJoinsTheWorkspaceHost(t *testing.T) {
	h, _ := startCallosumHost(t)
	ran := installFakeCallosum(t, h)
	r := openCallosumSession(t.Context(), sessionTarget{dir: h.workspace, model: "demo/team/m", effort: "high"})
	defer r.discard()
	if r.err != nil {
		t.Fatal(r.err)
	}
	if st := r.hello.State; st.SessionID != "" || st.Cwd != h.workspace || st.Model != "demo/team/m" || st.Thinking != "high" {
		t.Fatalf("state = %+v", st)
	}
	if err := r.client.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	if req := callosumReceive(t, h.starts, "start"); req.ConversationID != "" || req.Upstream != "demo" || req.Model != "team/m" || req.Effort != "high" {
		t.Fatalf("start = %+v", req)
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatalf("started another host next to a running one (%v)", err)
	}
}

func TestOpenCallosumSessionResumesOnlyItsOwnConversations(t *testing.T) {
	h, _ := startCallosumHost(t)
	installFakeCallosum(t, h)
	h.latest = client.Snapshot{RunID: "old", ConversationID: "conv", Status: client.StatusEnded, Upstream: "demo", Model: "m"}
	for _, id := range []string{"conv", "last"} {
		r := openCallosumSession(t.Context(), sessionTarget{dir: h.workspace, resume: id})
		if r.err != nil || r.hello.State.SessionID != "conv" || r.hello.State.Model != "demo/m" {
			t.Errorf("resume %q = %+v, %v", id, r.hello.State, r.err)
		}
		r.discard()
	}

	native := filepath.Join(os.Getenv("AXON_HOME"), "sessions", "20270101_abc123.jsonl")
	writeHostedFile(t, os.Getenv("AXON_HOME"), "sessions/20270101_abc123.jsonl")
	for _, id := range []string{"unknown", "con", "abc123", native} {
		r := openCallosumSession(t.Context(), sessionTarget{dir: h.workspace, resume: id})
		r.discard()
		if r.err == nil || !strings.Contains(r.err.Error(), id) || !strings.Contains(r.err.Error(), "legacy Axon binary") || r.hello.State.SessionID != "" {
			t.Errorf("resume %q = %+v, %v; want a refusal", id, r.hello.State, r.err)
		}
	}
	if len(h.starts) != 0 {
		t.Error("resuming started a run")
	}
}

func TestOpenCallosumSessionWithoutCallosumFails(t *testing.T) {
	bin, ran := isolateHomes(t)
	if err := os.Remove(filepath.Join(bin, "callosum")); err != nil {
		t.Fatal(err)
	}
	r := openCallosumSession(t.Context(), sessionTarget{dir: t.TempDir()})
	if r.client != nil || r.err == nil || !strings.Contains(r.err.Error(), "install Callosum") {
		t.Fatalf("session %v, error %v; want none and an error that names callosum", r.client, r.err)
	}
	keys := make(chan tui.Key)
	a, err := openTerminalSession(&tui.Terminal{}, keys, nil, sessionTarget{dir: t.TempDir()}, config.Settings{}, openCallosumSession)
	if a != nil || err == nil || !strings.Contains(err.Error(), "callosum") {
		t.Fatalf("the terminal opened %v, %v", a, err)
	}
	expectNothingRan(t, ran)
}

func TestOpenCallosumSessionRefusesARelativeExecutable(t *testing.T) {
	_, ran := isolateHomes(t)
	dir := t.TempDir()
	t.Chdir(dir)
	writeHostedFile(t, dir, "bin/callosum")
	if err := os.Chmod("bin/callosum", 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "bin")
	if r := openCallosumSession(t.Context(), sessionTarget{dir: dir}); r.client != nil || r.err == nil {
		t.Fatalf("session %v, error %v", r.client, r.err)
	}
	expectNothingRan(t, ran)
}

func (c *conversation) inspect(read func(*attachUI)) {
	c.t.Helper()
	done := make(chan struct{})
	c.s.notes <- terminalapi.Notification{ApplyReply: func() { read(c.ui); close(done) }}
	callosumReceive(c.t, done, "look at the terminal")
}
