package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
)

const (
	callosumTaskTail   = 64 << 10
	callosumTaskPrefix = 4
)

var _ taskControls = (*callosumSession)(nil)

func (s *callosumSession) Tasks(ctx context.Context) ([]core.JobInfo, error) {
	jobs, err := s.conversationJobs(ctx)
	if err != nil {
		return nil, err
	}
	tasks := make([]core.JobInfo, len(jobs))
	for i := range jobs {
		tasks[i] = callosumTask(&jobs[i])
	}
	return tasks, nil
}

func (s *callosumSession) StopTask(ctx context.Context, id string) error {
	job, err := s.conversationJob(ctx, id)
	if err != nil {
		return err
	}
	switch job.State {
	case "exited", "stopped", "timed_out", "launch_failed":
		return fmt.Errorf("background command %s has already ended", id)
	case "stopping":
		return fmt.Errorf("background command %s is already stopping", id)
	}
	if _, err := s.c.StopJob(ctx, job.ID); err != nil {
		return fmt.Errorf("stop background command %s: %w", id, err)
	}
	return nil
}

func (s *callosumSession) TaskOutput(ctx context.Context, id string) (terminalapi.TaskOutputResult, error) {
	job, err := s.conversationJob(ctx, id)
	if err != nil {
		return terminalapi.TaskOutputResult{}, err
	}
	from := max(0, job.OutputBytes-callosumTaskTail)
	out, err := s.c.JobOutput(ctx, job.ID, from)
	if err != nil {
		return terminalapi.TaskOutputResult{}, fmt.Errorf("read the output of background command %s: %w", id, err)
	}
	text := strings.ToValidUTF8(string(out.Data), "\uFFFD")
	if from > 0 {
		text = fmt.Sprintf("[%d earlier bytes not shown]\n%s", from, text)
	}
	if job.OutputIncomplete {
		text = strings.TrimRight(text, "\n") + "\n[some output was not recorded]"
	}
	return terminalapi.TaskOutputResult{Command: callosumTaskCommand(job.Command), Text: text}, nil
}

func (s *callosumSession) conversationJobs(ctx context.Context) ([]client.Job, error) {
	s.mu.Lock()
	conversation := s.state.SessionID
	s.mu.Unlock()
	if conversation == "" {
		return nil, nil
	}
	jobs, err := s.c.Jobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the background commands: %w", err)
	}
	mine := map[string]bool{"": false}
	var out []client.Job
	for _, job := range slices.Backward(jobs) {
		own, known := mine[job.RunID]
		if !known {
			run, err := s.c.Run(ctx, job.RunID)
			if err != nil && !client.IsCode(err, client.CodeUnknownRun) {
				return nil, fmt.Errorf("find the conversation of background command %s: %w", job.ID, err)
			}
			own = err == nil && run.ConversationID == conversation
			mine[job.RunID] = own
		}
		if own {
			out = append(out, job)
		}
	}
	return out, nil
}

func (s *callosumSession) conversationJob(ctx context.Context, id string) (client.Job, error) {
	jobs, err := s.conversationJobs(ctx)
	if err != nil {
		return client.Job{}, err
	}
	var found []client.Job
	for _, job := range jobs {
		if job.ID == id {
			return job, nil
		}
		if len(id) >= callosumTaskPrefix && strings.HasPrefix(job.ID, strings.ToLower(id)) {
			found = append(found, job)
		}
	}
	switch len(found) {
	case 0:
		return client.Job{}, fmt.Errorf("no recent background command %q in this conversation", id)
	case 1:
		return found[0], nil
	}
	return client.Job{}, errors.New("that ID matches more than one background command; use more characters")
}

func callosumTask(job *client.Job) core.JobInfo {
	info := core.JobInfo{
		ID: job.ID, Command: callosumTaskCommand(job.Command), State: job.State,
		Started: job.StartedAt, Ended: job.EndedAt,
	}
	if job.ExitCode != nil {
		info.ExitCode = *job.ExitCode
	}
	switch job.State {
	case "starting":
		info.State, info.Started = "running", time.Now()
	case "stopped":
		info.State = "killed"
	case "launch_failed":
		info.State, info.Error = "failed", "could not start"
	case "unknown":
		info.State = "state unknown"
	}
	return info
}

func callosumTaskCommand(argv []string) string {
	switch {
	case len(argv) == 0:
		return "(command not kept)"
	case len(argv) == 3 && argv[0] == "/bin/sh" && argv[1] == "-c":
		return argv[2]
	}
	return strings.Join(argv, " ")
}
