package runtime_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// TestMain runs a fixture instead of the tests when the binary is started
// as "job-fixture GATE": it prints "ready", waits until the file GATE
// exists and exits 0. It is the only command a job of these tests runs.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "job-fixture" {
		fmt.Println("ready")
		for {
			if _, err := os.Stat(os.Args[2]); err == nil { //nolint:gosec // G703: a fixture path in the test's temporary directory
				os.Exit(0)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	os.Exit(m.Run())
}

// jobManager opens the job manager of dataDir and closes it at cleanup.
func jobManager(t *testing.T, dataDir string) *jobs.Manager {
	t.Helper()
	m, err := runtime.OpenJobs(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Errorf("close the job manager: %v", err)
		}
	})
	return m
}

// A background job and an agent run are both writers of a workspace. While
// the job runs, an agent run there is refused at once, naming the job,
// before anything is recorded or sent; another workspace is unaffected.
// Once the job has settled, the refused request runs as if never sent:
// nothing was queued and nothing is replayed.
func TestAgentRunIsRefusedWhileAJobHoldsTheWorkspace(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	gateway := newScripted(t, lifeStep(lifeNewGate()))
	m := jobManager(t, dataDir)
	gate := filepath.Join(t.TempDir(), "gate")
	h, err := m.Start(t.Context(), jobs.Request{Workspace: workspace, Command: []string{os.Args[0], "job-fixture", gate}})
	if err != nil {
		t.Fatal(err)
	}

	req := runtime.Request{Prompt: "edit while the check runs", Model: gateway.model(), RequestID: "during-job-1"}
	var seen events
	_, err = rt.Run(deadline(t), req, seen.observe)
	busy, ok := errors.AsType[*runtime.JobBusyError](err)
	if !ok || busy.JobID != h.ID || !errors.Is(err, runtime.ErrWorkspaceBusy) {
		t.Fatalf("agent run while a job holds the workspace: %v", err)
	}
	if _, err = rt.Run(deadline(t), runtime.Request{Prompt: "unsaved", Model: gateway.model(), Ephemeral: true}, seen.observe); !errors.Is(err, runtime.ErrWorkspaceBusy) {
		t.Fatalf("ephemeral run while a job holds the workspace: %v", err)
	}
	if len(seen.all) != 0 || len(gateway.requests()) != 0 {
		t.Fatalf("the refused runs emitted %+v and sent %d requests", seen.all, len(gateway.requests()))
	}
	if list, lerr := rt.Conversations(t.Context()); lerr != nil || len(list) != 0 {
		t.Fatalf("conversations after the refusals = %+v, %v", list, lerr)
	}

	// Another checkout takes an agent run while the job still runs.
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := runtime.New(runtime.Options{DataDir: dataDir, Workspace: elsewhere})
	if res, _ := lifeComplete(t, other, runtime.Request{Prompt: "work elsewhere", Model: gateway.model()}); res.Text != "answer to work elsewhere" {
		t.Fatalf("run in another workspace = %+v", res)
	}
	if j, err := m.Status(t.Context(), workspace, h.ID); err != nil || j.State != jobs.StateRunning {
		t.Fatalf("job after the refusals = %+v, %v", j, err)
	}

	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-h.Done()
	if j, err := h.Result(); err != nil || j.State != jobs.StateExited || j.ExitCode == nil || *j.ExitCode != 0 {
		t.Fatalf("job = %+v, %v", j, err)
	}
	// The refused request ID was never used.
	if res, _ := lifeComplete(t, rt, req); res.Text != "answer to edit while the check runs" {
		t.Fatalf("run after the job settled = %+v", res)
	}
	if n := len(gateway.requests()); n != 2 {
		t.Fatalf("requests = %d, want one per completed run", n)
	}
}

// The reverse: while an agent run works, a job in its workspace is refused
// at once and leaves no record, and it never ran.
func TestJobIsRefusedWhileAnAgentRunWorks(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	m := jobManager(t, dataDir)

	ran := filepath.Join(t.TempDir(), "ran")
	_, err := m.Start(t.Context(), jobs.Request{Workspace: workspace, Command: []string{os.Args[0], "job-fixture", ran}})
	if _, named := errors.AsType[*jobs.BusyError](err); !errors.Is(err, jobs.ErrWorkspaceBusy) || named {
		t.Fatalf("job while an agent run works: %v", err)
	}
	if list, lerr := m.List(t.Context(), workspace); lerr != nil || len(list) != 0 {
		t.Fatalf("the refused job left %+v, %v", list, lerr)
	}
	if res, rerr := run.finish(t, g); rerr != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("the agent run = %+v, %v", res, rerr)
	}
	// The workspace is free again.
	h, err := m.Start(t.Context(), jobs.Request{Workspace: workspace, Command: []string{os.Args[0], "job-fixture", ran}})
	if err != nil {
		t.Fatalf("job after the agent run: %v", err)
	}
	if err := os.WriteFile(ran, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-h.Done()
}

// A job host names its data directory explicitly, as a durable run does.
func TestOpenJobsNeedsAnAbsoluteDataDirectory(t *testing.T) {
	if _, err := runtime.OpenJobs(t.Context(), ""); !errors.Is(err, runtime.ErrNoDataDir) {
		t.Errorf("no data directory: %v", err)
	}
	if _, err := runtime.OpenJobs(t.Context(), "relative/data"); !errors.Is(err, runtime.ErrDataDirRelative) {
		t.Errorf("relative data directory: %v", err)
	}
	if _, err := os.Stat("relative"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused data directory was created: %v", err)
	}
}

func TestRuntimeJobReceiptIsSharedByManagers(t *testing.T) {
	workspace, home := t.TempDir(), t.TempDir()
	rt := runtime.New(runtime.Options{DataDir: home, Workspace: workspace})
	owner, err := rt.OpenJobManager(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := owner.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ctx := deadline(t)
	gate := filepath.Join(t.TempDir(), "gate")
	req := jobs.Request{Workspace: workspace, Command: []string{os.Args[0], "job-fixture", gate}}
	started, dup, err := owner.StartOnce(ctx, "test", req)
	if err != nil || dup || started.ID == "" {
		t.Fatalf("first admission = %+v, duplicate=%t, %v", started, dup, err)
	}
	other := jobManager(t, home)
	recent, truncated, err := other.Recent(ctx, workspace, 1)
	if err != nil || truncated || len(recent) != 1 || recent[0].ID != started.ID || recent[0].State != jobs.StateRunning || recent[0].Command != nil {
		t.Fatalf("recent jobs = %+v, truncated=%t, %v", recent, truncated, err)
	}
	req.Timeout = jobs.DefaultTimeout
	existing, dup, err := other.StartOnce(ctx, "test", req)
	if err != nil || !dup || existing.ID != started.ID {
		t.Fatalf("equivalent resend = %+v, duplicate=%t, %v", existing, dup, err)
	}
	req.Grace = time.Millisecond
	if _, _, err := other.StartOnce(ctx, "test", req); !errors.Is(err, jobs.ErrRequestReused) {
		t.Fatalf("different request = %v", err)
	}
}
