//go:build darwin || linux

package hosted_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "hosted-job-fixture" {
		os.Exit(jobFixture(os.Args[2], os.Args[3:]))
	}
	os.Exit(m.Run())
}

func jobFixture(mode string, args []string) int {
	switch mode {
	case "owner":
		rt := runtime.New(runtime.Options{DataDir: args[0], Workspace: args[1]})
		h, err := hosted.Listen(hosted.Options{SocketPath: args[2], Runtime: rt})
		if err != nil {
			return 2
		}
		fmt.Println("listening")
		if h.Serve(context.Background()) != nil {
			return 2
		}
	case "check":
		fmt.Println("check ready")
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for range tick.C {
			if _, err := os.Stat(args[0]); err == nil { //nolint:gosec // G703: gate inside the test's temporary directory.
				break
			}
		}
		fmt.Println("check failed")
		return 7
	default:
		return 2
	}
	return 0
}

func jobCommand(mode string, args ...string) []string {
	return append([]string{os.Args[0], "hosted-job-fixture", mode}, args...)
}

func jobRuntime(dataDir, workspace string) *runtime.Runtime {
	return runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Environment: func(string) string { return "" }})
}

func TestHostedJobSurvivesClientDisconnectAndDeduplicatesAcrossRestart(t *testing.T) {
	path := filepath.Join(shortDir(t), "h.sock")
	rt := jobRuntime(t.TempDir(), t.TempDir())
	h := serveHost(t, path, hosted.Options{Runtime: rt})
	ctx := testCtx(t)
	gate := filepath.Join(t.TempDir(), "release")
	request := wire.StartJobRequest{RequestID: "checks-1", Command: jobCommand("check", gate)}
	firstCtx, cancel := context.WithCancel(ctx)
	start, err := client.New(path).StartJob(firstCtx, request)
	cancel()
	if err != nil || start.Job.ID == "" || start.Duplicate || start.Job.State != "running" {
		t.Fatalf("start = %+v, %v", start, err)
	}

	c := client.New(path)
	found := wantJobList(ctx, t, c, 0, false, "running")
	id := found[0].ID
	if id != start.Job.ID {
		t.Fatalf("discovered ID = %q, want %q", id, start.Job.ID)
	}
	waitJob(ctx, t, c, id, func(j wire.Job) bool { return j.OutputBytes >= int64(len("check ready\n")) })
	live, err := c.JobOutput(ctx, id, 0)
	if err != nil || string(live.Data) != "check ready\n" || live.Next != int64(len(live.Data)) {
		t.Fatalf("live output = %+v, %v", live, err)
	}
	wantDuplicateJob(ctx, t, c, request, id, "running")
	if _, conflict := c.StartJob(ctx, wire.StartJobRequest{RequestID: request.RequestID, Command: request.Command, TimeoutMS: 1000}); !client.IsCode(conflict, wire.CodeRequestConflict) {
		t.Fatalf("changed timeout = %v", conflict)
	}
	if writeErr := os.WriteFile(gate, nil, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	ended := waitJob(ctx, t, c, id, func(j wire.Job) bool { return j.State == "exited" })
	if ended.ExitCode == nil || *ended.ExitCode != 7 {
		t.Fatalf("final status = %+v", ended)
	}
	tail, err := c.JobOutput(ctx, id, live.Next)
	if err != nil || string(tail.Data) != "check failed\n" || tail.Next != ended.OutputBytes {
		t.Fatalf("tail = %+v, %v", tail, err)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	serveHost(t, path, hosted.Options{Runtime: rt})
	fresh := client.New(path)
	if j := wantJobList(ctx, t, fresh, 0, false, "exited")[0]; j.ID != id || j.ExitCode == nil || *j.ExitCode != 7 {
		t.Fatalf("found after restart = %+v", j)
	}
	wantDuplicateJob(ctx, t, fresh, request, id, "exited")
}

func TestHostedJobStopAndCleanShutdownSettle(t *testing.T) {
	path := filepath.Join(shortDir(t), "h.sock")
	rt := jobRuntime(t.TempDir(), t.TempDir())
	h := serveHost(t, path, hosted.Options{Runtime: rt})
	ctx := testCtx(t)
	gate := filepath.Join(t.TempDir(), "never-release")
	c := client.New(path)
	first := startCheckJob(ctx, t, c, "first", gate)
	second := wire.StartJobRequest{RequestID: "second", Command: jobCommand("check", gate)}
	if _, err := c.StartJob(ctx, second); !client.IsCode(err, wire.CodeBusy) {
		t.Fatalf("concurrent job = %v, want workspace busy", err)
	}
	other := client.New(path)
	if j, err := other.StopJob(ctx, first); err != nil || j.ID != first || (j.State != "stopping" && j.State != "stopped") {
		t.Fatalf("stop = %+v, %v", j, err)
	}
	stopped := waitJob(ctx, t, other, first, func(j wire.Job) bool { return j.State == "stopped" })
	if stopped.ExitCode == nil || *stopped.ExitCode != 143 {
		t.Fatalf("stopped job = %+v", stopped)
	}
	// The busy refusal did not use this request ID.
	// Waiting for an observed settlement is separate from releasing
	// its writer slot, so explicitly retry a still-busy admission.
	var id string
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for id == "" {
		started, err := c.StartJob(ctx, second)
		if err == nil {
			if started.Duplicate || started.Job.ID == "" {
				t.Fatalf("busy refusal reserved a receipt: %+v", started)
			}
			id = started.Job.ID
			break
		}
		if !client.IsCode(err, wire.CodeBusy) {
			t.Fatal(err)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	serveHost(t, path, hosted.Options{Runtime: rt})
	fresh := client.New(path)
	rows := wantJobList(ctx, t, fresh, 2, false, "stopped", "stopped")
	if rows[0].ID != id || rows[1].ID != first {
		t.Fatalf("jobs are not in newest-first order: %+v", rows)
	}
	if j := wantJobList(ctx, t, fresh, 1, true, "stopped")[0]; j.ID != id {
		t.Fatalf("limited list retained the wrong job: %+v", j)
	}
	if _, invalid := fresh.ListJobs(ctx, 51); !client.IsCode(invalid, wire.CodeInvalidRequest) {
		t.Fatalf("list over maximum = %v", invalid)
	}
	wantDuplicateJob(ctx, t, fresh, second, id, "stopped")
}

func TestHostedJobOwnerDeathDoesNotReplay(t *testing.T) {
	ctx := testCtx(t)
	path := filepath.Join(shortDir(t), "h.sock")
	dataDir, workspace := t.TempDir(), t.TempDir()
	args := jobCommand("owner", dataDir, workspace, path)
	owner := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // G204: re-executes only this test binary with fixture arguments.
	stdout, pipeErr := owner.StdoutPipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if owner.ProcessState == nil {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "listening\n" {
		t.Fatalf("owner readiness = %q, %v", line, err)
	}
	gate := filepath.Join(t.TempDir(), "never-release")
	id := startCheckJob(ctx, t, client.New(path), "owner-lost", gate)
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := owner.Wait(); err == nil {
		t.Fatal("owner exited successfully after Kill")
	}

	serveHost(t, path, hosted.Options{Runtime: jobRuntime(dataDir, workspace)})
	c := client.New(path)
	if j := wantJobList(ctx, t, c, 0, false, "unknown")[0]; j.ID != id || j.ExitCode != nil {
		t.Fatalf("discovery after owner loss = %+v", j)
	}
	unknown, err := c.JobStatus(ctx, id)
	if err != nil || unknown.State != "unknown" || unknown.ExitCode != nil {
		t.Fatalf("status after loss = %+v, %v", unknown, err)
	}
	wantDuplicateJob(ctx, t, c, wire.StartJobRequest{RequestID: "owner-lost", Command: jobCommand("check", gate)}, id, "unknown")
	if _, err := c.StopJob(ctx, id); !client.IsCode(err, wire.CodeNotOwner) {
		t.Fatalf("stopping after owner loss = %v", err)
	}
	startCheckJob(ctx, t, c, "new-after-loss", gate)
	otherSocket := filepath.Join(shortDir(t), "h.sock")
	serveHost(t, otherSocket, hosted.Options{Runtime: jobRuntime(dataDir, t.TempDir())})
	wantJobList(ctx, t, client.New(otherSocket), 0, false)
}

func TestHostedJobAcceptedLaunchFailureKeepsReceipt(t *testing.T) {
	path := filepath.Join(shortDir(t), "h.sock")
	serveHost(t, path, hosted.Options{Runtime: jobRuntime(t.TempDir(), t.TempDir())})
	ctx := testCtx(t)
	c := client.New(path)
	request := wire.StartJobRequest{RequestID: "bad-executable", Command: []string{filepath.Join(t.TempDir(), "missing")}}
	start, err := c.StartJob(ctx, request)
	if err != nil || start.Duplicate || start.Job.ID == "" || start.Job.State != "launch_failed" || start.Job.ExitCode != nil {
		t.Fatalf("launch failure = %+v, %v", start, err)
	}
	wantDuplicateJob(ctx, t, c, request, start.Job.ID, "launch_failed")
}

func TestPairedClientCannotStartOrReadJobs(t *testing.T) {
	rt := jobRuntime(t.TempDir(), t.TempDir())
	rh := serveRemote(t, hosted.Options{Runtime: rt}, hosted.RemoteOptions{})
	ctx := testCtx(t)
	remote, _ := rh.pair("paired")
	gate := filepath.Join(t.TempDir(), "never-release")
	local := client.New(rh.sock)
	id := startCheckJob(ctx, t, local, "local", gate)
	var e *client.Error
	if _, err := remote.ListJobs(ctx, 0); !errors.As(err, &e) || e.Status != http.StatusNotFound {
		t.Fatalf("paired list = %v", err)
	}
	if _, err := remote.JobStatus(ctx, id); !errors.As(err, &e) || e.Status != http.StatusNotFound {
		t.Fatalf("paired status = %v", err)
	}
	if _, err := remote.StartJob(ctx, wire.StartJobRequest{RequestID: "remote", Command: jobCommand("check", gate)}); !errors.As(err, &e) || e.Status != http.StatusNotFound {
		t.Fatalf("paired start = %v", err)
	}
}

func wantJobList(ctx context.Context, t *testing.T, c *client.Client, limit int, truncated bool, states ...string) []wire.Job {
	t.Helper()
	res, err := c.ListJobs(ctx, limit)
	if err != nil || len(res.Jobs) != len(states) || res.Truncated != truncated {
		t.Fatalf("list limit %d = %+v, %v; want states %v, truncated=%t", limit, res, err, states, truncated)
	}
	got := make([]string, 0, len(res.Jobs))
	for _, j := range res.Jobs {
		got = append(got, j.State)
	}
	if !slices.Equal(got, states) {
		t.Fatalf("job states = %v, want %v", got, states)
	}
	return res.Jobs
}

func startCheckJob(ctx context.Context, t *testing.T, c *client.Client, key, gate string) string {
	t.Helper()
	start, err := c.StartJob(ctx, wire.StartJobRequest{RequestID: key, Command: jobCommand("check", gate)})
	if err != nil || start.Duplicate || start.Job.ID == "" || start.Job.State != "running" {
		t.Fatalf("start %q = %+v, %v", key, start, err)
	}
	waitJob(ctx, t, c, start.Job.ID, func(j wire.Job) bool { return j.OutputBytes >= int64(len("check ready\n")) })
	return start.Job.ID
}

func wantDuplicateJob(ctx context.Context, t *testing.T, c *client.Client, request wire.StartJobRequest, id, state string) {
	t.Helper()
	replay, err := c.StartJob(ctx, request)
	if err != nil || !replay.Duplicate || replay.Job.ID != id || replay.Job.State != state {
		t.Fatalf("resend = %+v, %v; want duplicate %s in %s", replay, err, id, state)
	}
}

func waitJob(ctx context.Context, t *testing.T, c *client.Client, id string, done func(wire.Job) bool) wire.Job {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		j, err := c.JobStatus(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if done(j) {
			return j
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("wait for job %s: %v (last state %s)", id, ctx.Err(), j.State)
		}
	}
}
