package runtime_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func startComputerOwner(t *testing.T, dataDir, addr string) (h *computerHost, stop func()) {
	t.Helper()
	state := filepath.Join(dataDir, "computers")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	hub, err := computer.OpenHub(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	socket, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(state, control.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	served, controlled := make(chan struct{}), make(chan struct{})
	go func() { defer close(served); _ = hub.Serve(ctx, ln) }()
	go func() { defer close(controlled); _ = control.Serve(ctx, socket, hub, ln.Addr().String()) }()
	stop = func() { cancel(); <-served; <-controlled }
	t.Cleanup(stop)
	return &computerHost{hub: hub, addr: ln.Addr().String()}, stop
}

func shortDataDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "callosum-") //nolint:usetesting // macOS Unix socket paths are limited to 103 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestPinnedChatSurvivesOwnerRestartWithoutRepeatingOperations(t *testing.T) {
	data, workspace, remote := shortDataDir(t), t.TempDir(), t.TempDir()
	first, stop := startComputerOwner(t, data, "127.0.0.1:0")
	driver := &fakeDriver{png: fixturePNG(t), clicked: make(chan struct{})}
	id := first.connectNative(t, "target", remote, driver)
	transfer := func(req wire.Request, call, destination string) string {
		found := attachedPath.FindStringSubmatch(allText(req))
		if found == nil {
			t.Errorf("%s: the request does not name the attachment", call)
			return answer("no attachment")
		}
		return calls(callBlock(call, "computer_transfer", fmt.Sprintf(`{"source":%q,"destination":%q}`, found[1], destination)))
	}
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return transfer(req, "send", "before.txt")
		case 1:
			return calls(callBlock("shot", "computer_desktop", `{"action":"screenshot","pid":1,"window":7}`))
		case 2:
			return calls(callBlock("attach", "attach_file", fmt.Sprintf(`{"screenshot":%q}`, operationID(t, req))))
		case 4:
			return calls(callBlock("click", "computer_desktop", `{"action":"click","window":7,"element":"3"}`))
		case 6:
			return transfer(req, "resend", "after.txt")
		}
		return answer("done")
	})

	rt := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
	opening := runtime.Request{Prompt: "use it", Machine: id + "/" + remoteWorkspace, Model: gateway.model(), RequestID: "opening", Attachments: []string{attachFile(t, "notes.txt", []byte("remember the milk"))}}
	var seen events
	if _, err := rt.Run(deadline(t), opening, seen.observe); err != nil {
		t.Fatal(err)
	}
	opened := seen.accepted(t)

	clicking := runtime.Request{Prompt: "click it", Conversation: opened.ConversationID, Model: gateway.model(), RequestID: "clicking"}
	var during events
	done := make(chan error, 1)
	ctx := deadline(t)
	go func() {
		_, err := rt.Run(ctx, clicking, during.observe)
		done <- err
	}()
	select {
	case <-driver.clicked:
	case err := <-done:
		t.Fatalf("run ended before its click arrived: %v; %s", err, toolResults(gateway.requests()[len(gateway.requests())-1]))
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	second, _ := startComputerOwner(t, data, first.addr)
	second.awaitConnected(t, id, true)
	reopened := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
	if err := reopened.Recover(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	rec, err := reopened.RunRecord(t.Context(), during.accepted(t).RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := operations(rec), []string{"computer_desktop:allowed:error:unknown"}; !slices.Equal(got, want) {
		t.Errorf("interrupted operations = %v, want %v", got, want)
	}

	sent := len(gateway.requests())
	for _, req := range []runtime.Request{opening, clicking} {
		_, resent := reopened.Run(deadline(t), req, nil)
		_ = lifeRefusal(t, resent, runtime.RefusedDuplicate)
	}
	time.Sleep(300 * time.Millisecond)
	if got := len(gateway.requests()); got != sent {
		t.Errorf("requests after the resends = %d, want %d", got, sent)
	}
	acts, _ := driver.state()
	var actions []string
	for _, act := range acts {
		actions = append(actions, act.Action)
	}
	if want := []string{"screenshot", "click"}; !slices.Equal(actions, want) {
		t.Errorf("the Computer performed %v, want %v", actions, want)
	}

	if _, err = reopened.Run(deadline(t), runtime.Request{Prompt: "send it again", Conversation: opened.ConversationID, Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"before.txt", "after.txt"} {
		got, readErr := os.ReadFile(filepath.Join(remote, name)) //nolint:gosec // The path is inside the test's own directory.
		if readErr != nil || string(got) != "remember the milk" {
			t.Errorf("%s on the Computer = %q, %v", name, got, readErr)
		}
	}
	view, err := reopened.ReadConversation(t.Context(), opened.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Turns) != 3 || len(view.Turns[0].Attachments) != 1 || len(view.Turns[0].Outputs) != 1 {
		t.Fatalf("saved turns = %+v", view.Turns)
	}
	shot, err := reopened.ReadReplyFile(t.Context(), opened.ConversationID, opened.RunID, 0)
	if err != nil || !bytes.Equal(shot, driver.png) {
		t.Errorf("saved screenshot differs after the restart: %v", err)
	}
}

func TestPinnedTransferIsNotResumedAfterRuntimeCrash(t *testing.T) {
	data, workspace, remote := shortDataDir(t), t.TempDir(), t.TempDir()
	h, _ := startComputerOwner(t, data, "127.0.0.1:0")
	id := h.connectNative(t, "target", remote, nil)
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		found := attachedPath.FindStringSubmatch(allText(req))
		if found == nil {
			t.Error("the request does not name the attachment")
			return answer("no attachment")
		}
		return calls(callBlock("send", "computer_transfer", fmt.Sprintf(`{"source":%q,"destination":"copy.txt"}`, found[1])))
	})
	crashing := runtime.New(runtime.Options{DataDir: data, Workspace: workspace, Seams: runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(lifeCrash{})
		}
	}}})
	req := runtime.Request{Prompt: "use it", Machine: id + "/" + remoteWorkspace, Model: gateway.model(), RequestID: "crashed", Attachments: []string{attachFile(t, "notes.txt", []byte("remember the milk"))}}
	var seen events
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the barrier's crash", r)
			}
		}()
		_, err := crashing.Run(deadline(t), req, seen.observe)
		t.Fatalf("run returned %v instead of crashing", err)
	}()

	reopened := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
	if err := reopened.Recover(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	rec, err := reopened.RunRecord(t.Context(), seen.accepted(t).RunID)
	if err != nil || rec.Recovery == nil || rec.Recovery.Disposition != "interrupted" || rec.Live {
		t.Fatalf("crashed run after Recover: %+v, %v", rec, err)
	}
	_, resent := reopened.Run(deadline(t), req, nil)
	_ = lifeRefusal(t, resent, runtime.RefusedDuplicate)
	time.Sleep(300 * time.Millisecond)
	if got := len(gateway.requests()); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
	if _, err := os.Stat(filepath.Join(remote, "copy.txt")); !os.IsNotExist(err) {
		t.Errorf("the transfer was resumed: %v", err)
	}
}
