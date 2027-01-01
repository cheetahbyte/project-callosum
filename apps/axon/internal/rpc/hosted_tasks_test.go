package rpc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/background"
	"github.com/cheetahbyte/axon/internal/core"
)

func hostedTasksTestDriver(t *testing.T) (*driverTest, *background.Manager) {
	t.Helper()
	rt := newDriverRuntime(t)
	jobs := background.New(background.Options{Cwd: t.TempDir(), Blobs: rt.Log.Blobs()})
	rt.Jobs = jobs
	t.Cleanup(jobs.Close)
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return rt, nil }, nil)
	p.hello()
	return p, jobs
}

func startHostedTestTask(t *testing.T, jobs *background.Manager, spec core.JobSpec) core.JobInfo {
	t.Helper()
	job, err := jobs.Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func hostedTaskParams(id string) string {
	b, _ := json.Marshal(taskIDParams{ID: id})
	return string(b)
}

func TestHostedTasksListsDetachedCommandsInDetachOrder(t *testing.T) {
	p, jobs := hostedTasksTestDriver(t)
	first := startHostedTestTask(t, jobs, core.JobSpec{Command: "exec sleep 60", Description: "test server"})
	second := startHostedTestTask(t, jobs, core.JobSpec{Command: "exec sleep 60"})
	list := p.success(p.request("task_list", `{}`))["tasks"].([]any)
	if len(list) != 2 {
		t.Fatalf("got tasks %v, want two rows", list)
	}
	a, b := list[0].(map[string]any), list[1].(map[string]any)
	if a["id"] != first.ID || b["id"] != second.ID || a["description"] != "test server" || a["state"] != "running" {
		t.Fatalf("unexpected summaries: %v", list)
	}
	if _, ok := a["log_path"]; ok {
		t.Fatalf("list includes the host log path: %v", a)
	}
}

func TestHostedTasksReturnsEmptyArrayWithoutCommands(t *testing.T) {
	p, _ := hostedTasksTestDriver(t)
	got := p.success(p.request("task_list", `{}`))["tasks"]
	if list, ok := got.([]any); !ok || len(list) != 0 {
		t.Fatalf("tasks = %#v, want an empty array", got)
	}
}

func TestHostedTasksRequestsStopOnlyForTheSelectedCommand(t *testing.T) {
	p, jobs := hostedTasksTestDriver(t)
	first := startHostedTestTask(t, jobs, core.JobSpec{Command: "exec sleep 60"})
	second := startHostedTestTask(t, jobs, core.JobSpec{Command: "exec sleep 60"})
	p.success(p.request("task_stop", hostedTaskParams(second.ID)))
	p.code(p.request("task_stop", hostedTaskParams(second.ID)), "not_found")
	p.success(p.request("task_stop", hostedTaskParams(first.ID)))
}

func TestHostedTasksReadsOnlyTheOutputTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output.log")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if _, err := file.WriteString("FIRST\n" + strings.Repeat("0", 270000) + "\nLAST\n"); err != nil {
		t.Fatal(err)
	}
	p, jobs := hostedTasksTestDriver(t)
	job := startHostedTestTask(t, jobs, core.JobSpec{Command: "exec sleep 60", Log: file, LogPath: path})
	result := p.success(p.request("task_output", hostedTaskParams(job.ID)))
	out := result["text"].(string)
	if result["log_path"] != path {
		t.Fatalf("log path = %v, want %q", result["log_path"], path)
	}
	if strings.Contains(out, "FIRST") || !strings.HasSuffix(out, "LAST\n") || len(out) > 256<<10 {
		t.Fatalf("unexpected %d-byte tail: suffix %q", len(out), out[max(0, len(out)-40):])
	}
}

func TestHostedTasksRejectsOutputRequestsByPath(t *testing.T) {
	p, _ := hostedTasksTestDriver(t)
	p.code(p.request("task_output", `{"id":"/not-a-task-id"}`), "not_found")
	p.code(p.request("task_output", `{"path":"/not-a-task-id"}`), "invalid_params")
}

func TestHostedTasksRejectsMissingStopID(t *testing.T) {
	p, _ := hostedTasksTestDriver(t)
	p.code(p.request("task_stop", `{}`), "invalid_params")
}
