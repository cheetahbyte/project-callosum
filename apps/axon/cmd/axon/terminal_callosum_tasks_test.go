package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/tui"
)

type callosumJobs struct {
	mu      sync.Mutex
	jobs    []client.Job
	output  string
	stopped []string
	failRun bool
}

func (j *callosumJobs) stops() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.stopped)
}

func startCallosumTasks(t *testing.T) (*callosumJobs, *callosumSession) {
	t.Helper()
	h, s := startCallosumSession(t)
	s.state.SessionID = "conv"
	began := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	code := 2
	shell := func(command string) []string { return []string{"/bin/sh", "-c", command} }
	j := &callosumJobs{output: "ready\n", jobs: []client.Job{
		{ID: "aaaa2222", RunID: "run-mine", State: "running", Command: shell("npm run dev"), StartedAt: began, OutputBytes: 6},
		{ID: "bbbb1111", RunID: "run-other", State: "running", Command: shell("secret"), StartedAt: began},
		{ID: "cccc1111", State: "running", Command: []string{"make"}, StartedAt: began},
		{ID: "dddd1111", RunID: "run-gone", State: "running", Command: shell("child"), StartedAt: began},
		{ID: "aaaa1111", RunID: "run-mine", State: "exited", ExitCode: &code, Command: shell("go test"), StartedAt: began, EndedAt: began.Add(5 * time.Second)},
	}}
	fail := func(w http.ResponseWriter, status int, code client.ErrorCode) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": "refused by host"}})
	}
	mux := h.handler.(*http.ServeMux)
	mux.HandleFunc("GET /v1/jobs", func(w http.ResponseWriter, _ *http.Request) {
		j.mu.Lock()
		defer j.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"jobs": j.jobs})
	})
	mux.HandleFunc("GET /v1/runs/{id}", func(w http.ResponseWriter, r *http.Request) {
		j.mu.Lock()
		broken := j.failRun
		j.mu.Unlock()
		conversation := map[string]string{"run-mine": "conv", "run-other": "elsewhere"}[r.PathValue("id")]
		switch {
		case broken:
			fail(w, http.StatusInternalServerError, client.CodeInternal)
		case conversation == "":
			fail(w, http.StatusNotFound, client.CodeUnknownRun)
		default:
			_ = json.NewEncoder(w).Encode(client.Snapshot{RunID: r.PathValue("id"), ConversationID: conversation})
		}
	})
	mux.HandleFunc("GET /v1/jobs/{id}/output", func(w http.ResponseWriter, r *http.Request) {
		from, _ := strconv.Atoi(r.URL.Query().Get("from"))
		j.mu.Lock()
		defer j.mu.Unlock()
		_ = json.NewEncoder(w).Encode(client.JobOutput{Data: []byte(j.output[from:]), Next: int64(len(j.output))})
	})
	mux.HandleFunc("POST /v1/jobs/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.stopped = append(j.stopped, r.PathValue("id"))
		_ = json.NewEncoder(w).Encode(client.Job{ID: r.PathValue("id"), State: "stopping"})
	})
	return j, s
}

func TestCallosumTasksListOnlyThisConversation(t *testing.T) {
	_, s := startCallosumTasks(t)
	tasks, err := s.Tasks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rows := taskRows(tasks, time.Date(2026, 1, 1, 12, 1, 30, 0, time.UTC))
	want := []tui.TaskRow{
		{ID: "aaaa1111", Command: "$ go test", Status: "exited 2 after 5.0s", State: tui.TaskFailed},
		{ID: "aaaa2222", Command: "$ npm run dev", Status: "running 1m 30s", State: tui.TaskRunning},
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("rows = %+v, want %+v", rows, want)
	}
}

func TestCallosumTasksOfANewConversationAreEmpty(t *testing.T) {
	_, s := startCallosumTasks(t)
	s.state.SessionID = ""
	if tasks, err := s.Tasks(t.Context()); err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
}

func TestCallosumTasksReportAnUnreadableOwner(t *testing.T) {
	j, s := startCallosumTasks(t)
	j.failRun = true
	if _, err := s.Tasks(t.Context()); err == nil || !strings.Contains(err.Error(), "refused by host") {
		t.Fatalf("err = %v", err)
	}
}

func TestCallosumTaskOutputIsABoundedTail(t *testing.T) {
	j, s := startCallosumTasks(t)
	out, err := s.TaskOutput(t.Context(), "aaaa2222")
	if err != nil || out.Text != "ready\n" || out.Command != "npm run dev" {
		t.Fatalf("output = %+v, %v", out, err)
	}
	j.mu.Lock()
	j.output = "first" + strings.Repeat("x", callosumTaskTail)
	j.jobs[0].OutputBytes = int64(len(j.output))
	j.mu.Unlock()
	out, err = s.TaskOutput(t.Context(), "aaaa2222")
	if err != nil || out.Text != "[5 earlier bytes not shown]\n"+strings.Repeat("x", callosumTaskTail) {
		t.Fatalf("long output is %d bytes, %v", len(out.Text), err)
	}
}

func TestCallosumTasksRefuseWhatTheyCannotActOn(t *testing.T) {
	j, s := startCallosumTasks(t)
	for id, want := range map[string]string{
		"bbbb1111": "in this conversation", "cccc1111": "in this conversation", "dddd1111": "in this conversation",
		"aaa": "in this conversation", "aaaa": "more than one", "aaaa1111": "already ended",
	} {
		if err := s.StopTask(t.Context(), id); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("stop %s = %v, want %q", id, err, want)
		}
	}
	if _, err := s.TaskOutput(t.Context(), "bbbb1111"); err == nil {
		t.Error("read the output of another conversation")
	}
	if got := j.stops(); len(got) != 0 {
		t.Fatalf("stopped %v", got)
	}
}

func TestTasksCommandListsReadsAndStopsThroughCallosum(t *testing.T) {
	j, s := startCallosumTasks(t)
	a := hostedShortcutUI()
	a.screen.EndStart()
	a.client = s
	apply := func() {
		t.Helper()
		r := nextRPCResult(t, a)
		if r.err != nil {
			t.Fatal(r.err)
		}
		r.fn()
	}
	a.submit("/tasks", modeSend)
	apply()
	if got := plainText(a.tasks.RenderMenu(100, 10)); !strings.Contains(got, "npm run dev") || strings.Contains(got, "secret") {
		t.Fatalf("panel:\n%s", got)
	}
	a.key(tui.Key{Name: "down"})
	a.key(tui.Key{Name: "enter"})
	apply()
	if a.result == nil || !strings.Contains(plainText(a.result.RenderMenu(100, 10)), "ready") {
		t.Fatal("Enter did not show the output")
	}
	a.key(tui.Key{Name: "esc"})
	a.key(tui.Key{Name: "ctrl+x"})
	apply()
	if got := j.stops(); !slices.Equal(got, []string{"aaaa2222"}) {
		t.Fatalf("stopped %v", got)
	}
	apply()
	a.submit("/tasks stop aaaa2", modeSend)
	apply()
	if got := j.stops(); !slices.Equal(got, []string{"aaaa2222", "aaaa2222"}) {
		t.Fatalf("stopped %v", got)
	}
}
