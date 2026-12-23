package computercli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

type peer struct{ State, Computer string }

func pairComputer(t *testing.T) (peer, string) {
	t.Helper()
	dir := shortTempDir(t)
	host := filepath.Join(dir, "hub")
	state := filepath.Join(dir, "guest")
	owner := child(t, "runtime", "serve", "--state", host, "--listen", "127.0.0.1:0")
	out, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	startChild(t, owner)
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || !strings.HasPrefix(line, "listening 127.0.0.1:") {
		t.Fatalf("hub startup %q: %v", line, err)
	}
	token := combined(t, "", "runtime", "pair", "--state", host, "--name", "mini")
	id, ok := strings.CutPrefix(strings.TrimSpace(combined(t, token, "computer", "pair", "--state", state)), "paired ")
	if !ok {
		t.Fatal("pair")
	}
	return peer{State: host, Computer: id}, state
}

type fakeWindow struct{ clicks int }

func (w *fakeWindow) Act(_ context.Context, r desktop.Request) (desktop.Response, error) {
	if r.Action == "launch" {
		return desktop.Response{Text: r.App}, nil
	}
	if r.Action == "click" {
		w.clicks++
	}
	return desktop.Response{Text: "view"}, nil
}
func (w *fakeWindow) Release(context.Context) error { return nil }

func TestTwoPairedDesktopControllers(t *testing.T) {
	mac, a := pairComputer(t)
	linux, b := pairComputer(t)
	driver := &fakeWindow{}
	guest := desktop.NewController(driver)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- serveConnections(ctx, guest, []string{a, b}, map[string]string{"work": dir}, io.Discard)
	}()
	awaitDesktop(t, mac)
	awaitDesktop(t, linux)
	action := func(bind peer, name string) (desktop.Response, error) {
		t.Helper()
		client, err := controlFor(bind.State)
		if err != nil {
			t.Fatal(err)
		}
		args, err := json.Marshal(desktop.Request{Action: name, Run: "same-run", App: "Demo.app"})
		if err != nil {
			t.Fatal(err)
		}
		out := client.Do(ctx, computer.Request{Computer: bind.Computer, OperationID: computer.NewID("op_"), Workspace: desktop.Workspace, Capability: computer.CapDesktop, Args: args}, nil)
		var resp desktop.Response
		if out.Status != computer.StatusOK {
			return resp, fmt.Errorf("%s: %s", out.Status, out.Error)
		}
		err = json.Unmarshal(out.Result, &resp)
		return resp, err
	}
	if v, err := action(mac, "launch"); err != nil || v.Text != "Demo.app" {
		t.Fatalf("launch %+v %v", v, err)
	}
	if _, err := action(linux, "click"); err == nil {
		t.Fatal("competing click reached desktop")
	}
	if _, err := action(mac, "click"); err != nil {
		t.Fatal(err)
	}
	if _, err := action(mac, "release"); err != nil {
		t.Fatal(err)
	}
	if _, err := action(linux, "launch"); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if driver.clicks != 1 {
		t.Fatalf("got %d clicks, want 1", driver.clicks)
	}
}

func awaitDesktop(t *testing.T, b peer) {
	t.Helper()
	client, err := controlFor(b.State)
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		peers, err := client.Computers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(peers) == 1 && peers[0].ID == b.Computer && peers[0].Connected {
			caps := peers[0].Capabilities
			if !slices.Contains(caps, computer.Capability{Name: computer.CapDesktop, Workspace: desktop.Workspace}) || !slices.Contains(caps, computer.Capability{Name: computer.CapShell, Workspace: "work"}) {
				t.Fatalf("unexpected capabilities %v", caps)
			}
			return
		}
	}
	t.Fatal("desktop not attached")
}

func TestOneDesktopControllerPerUser(t *testing.T) {
	// A second process with different pairing keys must not start an
	// independent desktop controller for the same logged-in account.
	dir := shortTempDir(t)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	if err := os.Symlink("/usr/bin/false", filepath.Join(dir, "cua-driver")); err != nil {
		t.Fatal(err)
	}
	lockDir, err := computer.PrivateState(filepath.Join(dir, ".callosum", "desktop"), true)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := computer.LockState(lockDir)
	if err != nil {
		t.Fatal(err)
	}
	defer closeIgnoring(lock)
	state := shortTempDir(t)
	_, diag, code := call(t, "", "computer", "connect", "--state", state, "--workspace", "share="+t.TempDir())
	if code == 0 || !strings.Contains(diag, "one computer connect") {
		t.Fatalf("should reject second controller before dialing: %d %q", code, diag)
	}
}
