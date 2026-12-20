package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/cheetahbyte/project-callosum/internal/jobs"
)

const jobHelp = `/job run COMMAND      run COMMAND as a background job of this workspace: no shell
                      ('...' and "..." quote; use sh -c '...' for pipes)
/jobs                 list the jobs of this workspace and of this session
/job output ID [all]  show the end of a job's output, or all that is stored
/job stop ID          stop a job
/job remove ID        delete the stored output of a job that ended`

// jobTail is how much of a job's output /job output shows by default.
const jobTail = 16 << 10

// jobState is the session's use of the runtime's jobs. The session renders
// and names jobs; starting, coordinating, supervising, stopping and
// recording them is the job manager's.
type jobState struct {
	manager *jobs.Manager
	// started names, for each job the session started, the workspace as
	// the session knew it then.
	started map[string]string

	mu      sync.Mutex
	settled []jobs.Event  // endings not yet shown
	wake    chan struct{} // signalled when settled grows
}

// observe receives the events of the session's jobs on the manager's
// goroutines. It only notes endings for the session's loop.
func (j *jobState) observe(e jobs.Event) {
	if e.Kind != jobs.EventSettled {
		return
	}
	j.mu.Lock()
	j.settled = append(j.settled, e)
	j.mu.Unlock()
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

func (j *jobState) take() []jobs.Event {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := j.settled
	j.settled = nil
	return out
}

// jobManager opens the job manager on first use.
func (s *Session) jobManager(ctx context.Context) (*jobs.Manager, error) {
	if s.jobs.manager != nil {
		return s.jobs.manager, nil
	}
	if s.Jobs == nil {
		return nil, errors.New("jobs are not available in this session")
	}
	m, err := s.Jobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot open the jobs: %w", err)
	}
	s.jobs.manager = m
	return m, nil
}

// jobNotices shows the endings of the session's jobs that happened since
// it last looked.
func (s *Session) jobNotices() {
	for _, e := range s.jobs.take() {
		text := "job " + s.jobLine(e.Job, false)
		if e.Err != nil {
			text += " · " + e.Err.Error()
		}
		s.screen.breakAnswer()
		s.screen.line(text, false)
	}
}

// closeJobs stops the jobs the session owns and waits until they are
// recorded: a job does not outlive its session.
func (s *Session) closeJobs() {
	m := s.jobs.manager
	if m == nil {
		return
	}
	for _, j := range m.Owned() {
		s.screen.line("stopping job "+shortJob(j.ID)+" with the session", true)
	}
	if err := m.Close(); err != nil {
		s.screen.line("callosum: "+err.Error(), false)
	}
	s.jobs.manager = nil
	s.jobNotices()
}

// jobCommand runs /jobs and /job.
func (s *Session) jobCommand(ctx context.Context, text string) {
	fields := strings.Fields(text)
	name, args := fields[0], fields[1:]
	sub := ""
	if name == "/job" && len(args) > 0 {
		sub = args[0]
	}
	switch {
	case name == "/jobs" && len(args) == 0:
		s.withJobs(ctx, text, s.listJobs)
	case sub == "run":
		_, rest, _ := strings.Cut(strings.TrimSpace(strings.TrimPrefix(text, "/job")), "run")
		s.withJobs(ctx, text, func(ctx context.Context, m *jobs.Manager) error { return s.runJob(ctx, m, rest) })
	case sub == "output" && (len(args) == 2 || len(args) == 3 && args[2] == "all"):
		s.withJobs(ctx, text, func(ctx context.Context, m *jobs.Manager) error {
			return s.showJobOutput(ctx, m, args[1], len(args) == 3)
		})
	case sub == "stop" && len(args) == 2:
		s.withJobs(ctx, text, func(ctx context.Context, m *jobs.Manager) error { return s.stopJob(ctx, m, args[1]) })
	case sub == "remove" && len(args) == 2:
		s.withJobs(ctx, text, func(ctx context.Context, m *jobs.Manager) error { return s.removeJob(ctx, m, args[1]) })
	default:
		s.screen.line(jobHelp, false)
	}
}

// withJobs runs act on the job manager for the command text. What act
// refuses is said, and the line comes back as a draft.
func (s *Session) withJobs(ctx context.Context, text string, act func(context.Context, *jobs.Manager) error) {
	if !s.usable(text) {
		return
	}
	m, err := s.jobManager(ctx)
	if err == nil {
		err = act(ctx, m)
	}
	if err != nil {
		s.screen.line(jobError(err)+"; nothing was started or changed", false)
		s.giveBack(text)
	}
}

// jobError explains a refusal of the job manager.
func jobError(err error) string {
	busy, named := errors.AsType[*jobs.BusyError](err)
	switch {
	case named:
		id := shortJob(busy.JobID)
		return fmt.Sprintf("job %s is running in this workspace, which takes one job or coding turn at a time (/job stop %s stops it)", id, id)
	case errors.Is(err, jobs.ErrWorkspaceBusy):
		return "a coding turn is working in this workspace, and a job would run alongside its edits: wait for it or interrupt it (Ctrl-C)"
	case errors.Is(err, jobs.ErrOwnerLost):
		return "the job has no owner: the Callosum process that ran it is gone, so its ending is unknown and nothing is left to stop"
	case errors.Is(err, jobs.ErrActive):
		return "the job is still running; stop it first"
	}
	return err.Error()
}

func (s *Session) runJob(ctx context.Context, m *jobs.Manager, line string) error {
	argv, err := jobs.ParseCommand(line)
	if err != nil {
		return err
	}
	h, err := m.Start(ctx, jobs.Request{Workspace: s.scope.Dir(), Command: argv, Observe: s.jobs.observe})
	if err != nil {
		return err
	}
	if s.jobs.started == nil {
		s.jobs.started = map[string]string{}
	}
	s.jobs.started[h.ID] = s.scope.Dir()
	id := shortJob(h.ID)
	s.screen.line(fmt.Sprintf("job %s started · the prompt stays free; its ending is shown here · /jobs · /job output %s · /job stop %s", id, id, id), false)
	return nil
}

// listJobs shows the jobs of the workspace, newest first, and then the
// running jobs the session started in other workspaces.
func (s *Session) listJobs(ctx context.Context, m *jobs.Manager) error {
	list, err := m.List(ctx, s.scope.Dir())
	if err != nil {
		return err
	}
	here := map[string]bool{}
	var lines []string
	for _, j := range list {
		here[j.ID] = true
		lines = append(lines, s.jobLine(j, true))
	}
	for _, j := range m.Owned() {
		if !here[j.ID] {
			lines = append(lines, s.jobLine(j, true))
		}
	}
	if len(lines) == 0 {
		lines = []string{"no jobs in this workspace; /job run COMMAND starts one"}
	}
	s.screen.line(strings.Join(lines, "\n"), false)
	return nil
}

func (s *Session) showJobOutput(ctx context.Context, m *jobs.Manager, id string, all bool) error {
	j, err := s.locate(ctx, m, id)
	if err != nil {
		return err
	}
	from := int64(0)
	if !all {
		from = max(j.OutputBytes-jobTail, 0)
	}
	var b bytes.Buffer
	info, err := m.Output(ctx, j.Workspace, j.ID, from, &b)
	if err != nil {
		return err
	}
	if text := plain(b.String()); text != "" {
		s.screen.line(strings.TrimSuffix(text, "\n"), false)
	}
	note := fmt.Sprintf("job %s · output bytes %d to %d", s.jobLine(info.Job, false), from, info.Next)
	if from > 0 {
		note += fmt.Sprintf(" · /job output %s all shows what is stored of the start", shortJob(j.ID))
	}
	if info.Job.Removed {
		note += " · its stored output was removed"
	}
	s.screen.line(note, true)
	return nil
}

func (s *Session) stopJob(ctx context.Context, m *jobs.Manager, id string) error {
	j, err := s.locate(ctx, m, id)
	if err != nil {
		return err
	}
	j, err = m.RequestStop(ctx, j.Workspace, j.ID)
	switch {
	case err != nil:
		return err
	case j.State.Settled():
		s.screen.line("job "+s.jobLine(j, false)+" · it had already ended", false)
	case s.owns(m, j.ID):
		s.screen.line("stopping job "+shortJob(j.ID)+" · its ending is shown here", false)
	default:
		s.screen.line("stopping job "+shortJob(j.ID)+" · the Callosum process that runs it stops it; /jobs shows the ending", false)
	}
	return nil
}

func (s *Session) removeJob(ctx context.Context, m *jobs.Manager, id string) error {
	j, err := s.locate(ctx, m, id)
	if err != nil {
		return err
	}
	if j, err = m.RemoveOutput(ctx, j.Workspace, j.ID); err != nil {
		return err
	}
	s.screen.line("job "+shortJob(j.ID)+" · stored output and command removed; its record stays", false)
	return nil
}

// locate names a job as the runtime resolves it for this workspace.
func (s *Session) locate(ctx context.Context, m *jobs.Manager, id string) (jobs.Job, error) {
	j, err := m.Locate(ctx, s.scope.Dir(), id)
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		return j, fmt.Errorf("no job %s in this workspace or running from this session (/jobs lists them)", plain(id))
	case errors.Is(err, jobs.ErrAmbiguous):
		return j, fmt.Errorf("%s names more than one job; use more of the ID", plain(id))
	}
	return j, err
}

func (s *Session) owns(m *jobs.Manager, id string) bool {
	for _, j := range m.Owned() {
		if j.ID == id {
			return true
		}
	}
	return false
}

// giveBack returns a refused line to the editor, as unsent does.
func (s *Session) giveBack(text string) {
	switch ed := s.edit.editor; {
	case ed == nil:
	case ed.Text() == "":
		ed.Set(text)
	default:
		ed.Remember(text)
	}
}

func shortJob(id string) string { return id[:min(8, len(id))] }

// jobLine describes j in one line: its short ID, state, how long it ran,
// its output size and, with command, its command. A job the session started
// in another workspace names that workspace.
func (s *Session) jobLine(j jobs.Job, command bool) string {
	state := string(j.State)
	switch {
	case j.ExitCode != nil && j.State == jobs.StateExited:
		state += fmt.Sprintf(" %d", *j.ExitCode)
	case j.State == jobs.StateUnknown:
		state += " (its owner is gone; it may have changed things and is never started again)"
	}
	parts := []string{shortJob(j.ID) + " " + state}
	if !j.StartedAt.IsZero() {
		end := j.EndedAt
		if end.IsZero() && j.State != jobs.StateUnknown {
			end = time.Now()
		}
		if !end.IsZero() {
			parts = append(parts, round(end.Sub(j.StartedAt)).String())
		}
	}
	parts = append(parts, fmt.Sprintf("%d bytes of output", j.OutputBytes))
	if j.OutputIncomplete {
		parts = append(parts, "output incomplete")
	}
	if dir, mine := s.jobs.started[j.ID]; mine && dir != s.scope.Dir() {
		parts = append(parts, "in "+dir)
	}
	if command {
		text := "command removed"
		if !j.Removed {
			text = string(prefixRunes(plain(strings.Join(j.Command, " ")), 60))
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " · ")
}

func prefixRunes(text string, n int) []rune {
	r := []rune(text)
	if len(r) > n {
		r = append(r[:n-1], '…')
	}
	return r
}

// escapes matches the terminal control sequences commands use for color
// and titles: CSI and OSC.
var escapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)

// plain is text as it may be shown: without terminal control sequences,
// with line ends as "\n", and with no other control character.
func plain(text string) string {
	text = escapes.ReplaceAllString(strings.ToValidUTF8(text, "�"), "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return '\n'
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, text)
}
