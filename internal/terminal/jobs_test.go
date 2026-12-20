package terminal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/jobs"
)

// TestMain runs a fixture instead of the tests when the binary is started
// as "job-fixture MODE ARG". It is the only command a job of these tests
// runs: no shell and no host tools.
//
//   - wait GATE: print "ready", wait until the file GATE exists, print
//     "released" and exit 0.
//   - fail WORD: print WORD in red, with terminal control sequences, a
//     carriage return and a bell, and exit 3.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "job-fixture" {
		switch os.Args[2] {
		case "wait":
			fmt.Println("ready")
			for {
				if _, err := os.Stat(os.Args[3]); err == nil { //nolint:gosec // G703: a fixture path in the test's temporary directory
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			fmt.Println("released")
			os.Exit(0)
		case "fail":
			fmt.Print("\x1b[31m" + os.Args[3] + "\x1b[0m one\r\ntwo\a")
			os.Exit(3)
		}
		os.Exit(2)
	}
	os.Exit(m.Run())
}

// jobSession is an editor session whose jobs are the runtime's, in a data
// directory of its own.
type jobSession struct {
	*editorSession
	home string
}

func startJobSession(t *testing.T) *jobSession {
	t.Helper()
	home := t.TempDir()
	e := startEditor(t, func(s *Session) {
		s.Jobs = func(ctx context.Context) (*jobs.Manager, error) { return jobs.Open(ctx, home) }
	})
	return &jobSession{editorSession: e, home: home}
}

// client is one more client of the session's data directory.
func (j *jobSession) client() *jobs.Manager {
	j.t.Helper()
	m, err := jobs.Open(j.t.Context(), j.home)
	if err != nil {
		j.t.Fatal(err)
	}
	j.t.Cleanup(func() { _ = m.Close() }) // owns nothing
	return m
}

// run starts the fixture as a job and returns the short ID the session
// showed.
func (j *jobSession) run(mode, arg string) string {
	j.t.Helper()
	j.press("/job run " + os.Args[0] + " job-fixture " + mode + " '" + arg + "'\r")
	j.expect("\njob ") // after the echo of the command
	out := j.screen.String()[j.pos:]
	deadline := time.Now().Add(wait)
	for len(out) < 8 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		out = j.screen.String()[j.pos:]
	}
	id := out[:8]
	j.expect(id + " started")
	return id
}

// awaitOutput waits until the job named id has written want, as a second
// client reads it.
func (j *jobSession) awaitOutput(id, want string) {
	j.t.Helper()
	m := j.client()
	for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Millisecond) {
		var b strings.Builder
		if _, err := m.Output(j.t.Context(), j.dir, id, 0, &b); err != nil {
			j.t.Fatal(err)
		}
		if b.String() == want {
			return
		}
		if time.Now().After(deadline) {
			j.t.Fatalf("job output = %q, want %q", b.String(), want)
		}
	}
}

func (j *jobSession) gate() string { return filepath.Join(j.t.TempDir(), "gate") }

func release(t *testing.T, gate string) {
	t.Helper()
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A job runs beside the session: the prompt takes commands and prompts
// meanwhile, and the ending is shown when it happens, unasked.
func TestJobRunsWhileThePromptStaysResponsive(t *testing.T) {
	j := startJobSession(t)
	gate := j.gate()
	id := j.run("wait", gate)

	j.press("/jobs\r")
	j.expect(id + " running")
	j.awaitOutput(id, "ready\n")
	j.press("/job output " + id + "\r")
	j.expect("ready\n")
	// An ordinary prompt is still sent; the runtime decides about it.
	j.press("what now\r")
	ft := j.sent()
	if ft.turn.Prompt != "what now" {
		t.Fatalf("sent %+v", ft.turn)
	}
	ft.end(completed, nil)
	j.expect("completed · ")

	release(t, gate)
	j.expect("job " + id + " exited 0")
	j.press("/job output " + id + "\r")
	j.expect("ready\nreleased\n")
	j.press("/jobs\r")
	j.expect(id + " exited 0")
	// A second client of the data directory sees the same ending.
	list, err := j.client().List(t.Context(), j.dir)
	if err != nil || len(list) != 1 || list[0].State != jobs.StateExited || !strings.HasPrefix(list[0].ID, id) {
		t.Fatalf("jobs seen by a second client = %+v, %v", list, err)
	}
}

// A failing check reports its exit code, and what it printed is shown
// without the terminal control sequences it contained.
func TestFailedJobShowsItsExitCodeAndPlainOutput(t *testing.T) {
	j := startJobSession(t)
	id := j.run("fail", "FAIL")
	j.expect("job " + id + " exited 3")
	mark := len(j.screen.String())
	j.press("/job output " + id + "\r")
	j.expect("FAIL one\ntwo\n")
	if shown := j.screen.String()[mark:]; strings.Contains(shown, "\x1b[31m") || strings.Contains(shown, "\a") {
		t.Fatalf("output shown as %q", shown)
	}
}

// Stopping names a job; the session that started it reaches it after /cd
// to another checkout, where another job runs untouched.
func TestStopReachesTheJobOfAnEarlierWorkspace(t *testing.T) {
	j := startJobSession(t)
	first := j.run("wait", j.gate())
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j.press("/cd " + elsewhere + "\r")
	j.expect("workspace " + elsewhere)
	gate := j.gate()
	second := j.run("wait", gate)

	j.press("/jobs\r")
	j.expect(second + " running")
	j.expect(first + " running")
	j.expect("in " + j.dir)

	j.press("/job stop " + first + "\r")
	j.expect("stopping job " + first)
	j.expect("job " + first + " stopped")
	j.expect("in " + j.dir)
	m := j.client()
	if got, err := m.Status(t.Context(), elsewhere, second); err != nil || got.State != jobs.StateRunning || got.StopRequested {
		t.Fatalf("the other workspace's job = %+v, %v", got, err)
	}
	if got, err := m.Status(t.Context(), j.dir, first); err != nil || got.State != jobs.StateStopped {
		t.Fatalf("the stopped job = %+v, %v", got, err)
	}
	// Settled, it is a job of its own workspace only.
	j.press("/job stop " + first + "\r")
	j.expect("no job " + first)
	release(t, gate)
	j.expect("job " + second + " exited 0")
}

// What cannot start is said at once and the line comes back as a draft.
func TestRefusedJobCommandsComeBack(t *testing.T) {
	j := startJobSession(t)
	first := j.run("wait", j.gate())
	line := "/job run " + os.Args[0] + " job-fixture fail again"
	j.press(line + "\r")
	j.expect("job " + first + " is running in this workspace")
	j.expect("nothing was started")
	j.expect("job-fixture fail again\r") // the draft, in the input row
	j.press("\x15/job run 'open\r")      // Ctrl-U clears the draft
	j.expect("not closed")
	j.expect("nothing was started")
	j.press("\x15/job frobnicate\r")
	j.expect("/job run COMMAND")
	j.press("/job stop\r")
	j.expect("/job stop ID")
	if list, err := j.client().List(t.Context(), j.dir); err != nil || len(list) != 1 {
		t.Fatalf("jobs = %+v, %v; want only the first", list, err)
	}
}

// Leaving the session ends the jobs it owns: they are stopped and their
// ending is recorded before the session returns.
func TestLeavingTheSessionStopsItsJobs(t *testing.T) {
	j := startJobSession(t)
	id := j.run("wait", j.gate())
	m := j.client()
	j.exit()
	list, err := m.List(t.Context(), j.dir)
	if err != nil || len(list) != 1 || list[0].State != jobs.StateStopped {
		t.Fatalf("jobs after the session = %+v, %v", list, err)
	}
	if out := j.screen.String(); !strings.Contains(out, "stopping job "+id) || !strings.Contains(out, "job "+id+" stopped") {
		t.Fatalf("the session did not report the stop:\n%q", out)
	}
}

// Without a job host the commands say so and start nothing.
func TestJobCommandsNeedAHost(t *testing.T) {
	e := startEditor(t, nil)
	e.press("/jobs\r")
	e.expect("jobs are not available")
}
