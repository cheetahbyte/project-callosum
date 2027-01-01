package rpc

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/background"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/subagent"
)

func TestSameRuntimeIgnoresAgentAgeOnly(t *testing.T) {
	agent := HostedAgent{ID: "a1", State: subagent.StateWorking, Activity: "Thinking…", AgeMS: 10}
	older := agent
	older.AgeMS = 9000
	a := runtimeState{Agents: []HostedAgent{agent}}
	if !sameRuntime(a, runtimeState{Agents: []HostedAgent{older}}) {
		t.Fatal("an older age alone counted as a change")
	}
	asks := agent
	asks.State, asks.Activity = subagent.StateNeedsInput, "Which file?"
	if sameRuntime(a, runtimeState{Agents: []HostedAgent{asks}}) {
		t.Fatal("a question did not count as a change")
	}
	jobs := a
	jobs.RunningJobs = 1
	if sameRuntime(a, jobs) {
		t.Fatal("a job count change did not count as a change")
	}
}

// startJobsHub serves a hub whose session runs real background jobs and
// returns the job manager with the hub's change callback.
func startJobsHub(t *testing.T, silent bool, run func(context.Context, core.QueuedMessage) error) (string, *background.Manager, func()) {
	t.Helper()
	rt := newDriverRuntime(t)
	var onChange func()
	open := func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		onChange = o.OnJobChange
		jo := background.Options{Cwd: t.TempDir(), Blobs: rt.Log.Blobs(), OnChange: o.OnJobChange}
		if silent {
			jo.OnChange = nil
		}
		rt.Jobs = background.New(jo)
		if run != nil {
			rt.run = run
		}
		return rt, nil
	}
	h, err := NewHub(t.Context(), HubOptions{GracePeriod: time.Minute, open: open})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Jobs.Close)
	dir, err := os.MkdirTemp("/tmp", "axr-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- h.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if c, err := DialUnix(ctx, sock); err == nil {
			if _, err := c.Hello(ctx); err == nil {
				_ = c.Shutdown(ctx)
			}
			_ = c.Close()
		}
		if err := <-done; err != nil {
			t.Errorf("hub: %v", err)
		}
	})
	return sock, rt.Jobs, onChange
}

func dialHello(t *testing.T, sock string) (*Client, HelloResult) {
	t.Helper()
	c, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	h, err := c.HelloWith(t.Context(), "tui", "test")
	if err != nil {
		t.Fatal(err)
	}
	return c, h
}

func isRuntime(n Notification) bool { return n.Type == "runtime_changed" }

func TestHubPushesJobChangesOnceEach(t *testing.T) {
	sock, jobs, onChange := startJobsHub(t, false, nil)
	c, hello := dialHello(t, sock)
	if !hello.State.RuntimeUpdates || hello.State.RunningJobs != 0 {
		t.Fatalf("hello state = %+v, want runtime updates and no jobs", hello.State)
	}

	job, err := jobs.Start(core.JobSpec{Command: "exec sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	if n := waitNote(t, c.Notifications(), isRuntime); n.Runtime.RunningJobs != 1 || n.Runtime.Cwd != hello.State.Cwd {
		t.Fatalf("runtime after start = %+v, want one job in %s", n.Runtime, hello.State.Cwd)
	}

	// A wake without a change sends nothing: the next push is the next change.
	onChange()
	if !jobs.Kill(job.ID) {
		t.Fatal("job did not stop")
	}
	if n := waitNote(t, c.Notifications(), isRuntime); n.Runtime.RunningJobs != 0 {
		t.Fatalf("runtime after a wake without change = %+v, want the job's end", n.Runtime)
	}
}

func TestHubJoinSnapshotIncludesRuntimeWithoutPollingPeers(t *testing.T) {
	sock, jobs, _ := startJobsHub(t, false, nil)
	c1, _ := dialHello(t, sock)
	if _, err := jobs.Start(core.JobSpec{Command: "exec sleep 60"}); err != nil {
		t.Fatal(err)
	}
	waitNote(t, c1.Notifications(), isRuntime)

	_, hello := dialHello(t, sock)
	if hello.State.RunningJobs != 1 || !hello.State.RuntimeUpdates || len(hello.State.Clients) != 2 {
		t.Fatalf("second hello state = %+v, want the job and both clients", hello.State)
	}
	// The join changed nothing the first client holds, so its next frame is
	// the membership change.
	if n := waitNote(t, c1.Notifications(), func(n Notification) bool { return n.Type != "event" }); n.Type != "clients_changed" {
		t.Fatalf("first client got %q after a join, want clients_changed", n.Type)
	}
}

func TestHubPushesRuntimeAfterOperationFinished(t *testing.T) {
	// The job manager reports nothing here, so only settlement can push the
	// job the run detached.
	var jobs *background.Manager
	sock, m, _ := startJobsHub(t, true, func(context.Context, core.QueuedMessage) error {
		_, err := jobs.Start(core.JobSpec{Command: "exec sleep 60"})
		return err
	})
	jobs = m
	c, _ := dialHello(t, sock)
	if _, err := c.Prompt(t.Context(), "go", nil); err != nil {
		t.Fatal(err)
	}
	waitNote(t, c.Notifications(), func(n Notification) bool { return n.Type == "operation_finished" })
	if n := waitNote(t, c.Notifications(), isRuntime); n.Runtime.RunningJobs != 1 {
		t.Fatalf("runtime after finish = %+v, want the detached job", n.Runtime)
	}
}

func TestStdioStateHasNoRuntimeUpdates(t *testing.T) {
	rt := newDriverRuntime(t)
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return rt, nil }, nil)
	state := p.hello()["state"].(map[string]any)
	for _, key := range []string{"runtime_updates", "agents", "mcp_enabled"} {
		if _, ok := state[key]; ok {
			t.Fatalf("stdio state has %q: %v", key, state)
		}
	}
	p.shutdown()
}

func TestRuntimeUpdatesOnlyReachTerminals(t *testing.T) {
	sock, jobs, _ := startJobsHub(t, false, nil)
	terminal, _ := dialHello(t, sock)
	other, err := DialUnix(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	hello, err := other.HelloWith(t.Context(), "cortex", "observer")
	if err != nil || hello.State.RuntimeUpdates {
		t.Fatalf("nonterminal runtime subscription = %v, error %v", hello.State.RuntimeUpdates, err)
	}
	if _, err := jobs.Start(core.JobSpec{Command: "exec sleep 60"}); err != nil {
		t.Fatal(err)
	}
	waitNote(t, terminal.Notifications(), isRuntime)
	// A later join acts as a barrier on both clients' output queues.
	dialHello(t, sock)
	if n := waitNote(t, other.Notifications(), func(n Notification) bool { return n.Type == "clients_changed" || isRuntime(n) }); isRuntime(n) {
		t.Fatal("terminal snapshot reached another client kind")
	}
}
