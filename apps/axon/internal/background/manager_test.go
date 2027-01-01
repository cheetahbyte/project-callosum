package background

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestStartedJobSettlesExactlyOnce(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	for _, mode := range []string{"foreground", "background", "killed", "closed"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			f, err := os.CreateTemp(dir, "log")
			if err != nil {
				t.Fatal(err)
			}
			m := New(Options{Cwd: dir})
			defer m.Close()
			var starts atomic.Int32
			outcomes := make(chan core.Outcome, 2)
			command := "exit 0"
			if mode == "background" {
				command = "exit 4"
			}
			if mode == "killed" || mode == "closed" {
				command = "sleep 5"
			}
			spec := core.JobSpec{Command: command, Dir: dir, Log: f, Started: func() func(core.Outcome) { starts.Add(1); return func(o core.Outcome) { outcomes <- o } }}
			if mode == "foreground" {
				_, _, detached, err := m.Run(context.Background(), spec, 0)
				if err != nil || detached {
					t.Fatalf("detached %v err %v", detached, err)
				}
			} else {
				info, err := m.Start(spec)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "killed" && !m.Kill(info.ID) {
					t.Fatal("kill failed")
				}
				if mode == "closed" {
					m.Close()
				}
			}
			var got core.Outcome
			select {
			case got = <-outcomes:
			case <-time.After(5 * time.Second):
				t.Fatal("no settlement")
			}
			m.Close()
			want := core.Outcome{Kind: "exit"}
			if mode == "background" {
				want.Code = 4
			}
			if mode == "killed" || mode == "closed" {
				want = core.Outcome{Kind: "cancelled"}
			}
			if got != want || starts.Load() != 1 {
				t.Fatalf("outcome %+v starts %d", got, starts.Load())
			}
			select {
			case extra := <-outcomes:
				t.Fatalf("extra settlement %+v", extra)
			default:
			}
			_, err = m.Start(core.JobSpec{Started: func() func(core.Outcome) { starts.Add(1); return nil }})
			if err == nil || starts.Load() != 1 {
				t.Fatal("closed manager started a job")
			}
		})
	}
}

func TestRunEndCarriesOutcome(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	dir := t.TempDir()
	log, err := os.CreateTemp(dir, "job")
	if err != nil {
		t.Fatal(err)
	}
	m := New(Options{Cwd: dir})
	defer m.Close()
	_, end, detached, err := m.Run(context.Background(), core.JobSpec{Command: "exit 4", Dir: dir, Log: log}, 0)
	if err != nil || detached || end.Outcome != (core.Outcome{Kind: "exit", Code: 4}) {
		t.Fatalf("end = %+v detached = %v err = %v", end, detached, err)
	}
}

func TestDetachAssignsIDs(t *testing.T) {
	m := New(Options{})
	a, b := newJob(core.JobSpec{}), newJob(core.JobSpec{})
	if !m.detach(a) || !m.detach(b) {
		t.Fatal("detach failed")
	}
	if a.info.ID != "bg-1" || b.info.ID != "bg-2" {
		t.Fatalf("ids = %q, %q", a.info.ID, b.info.ID)
	}
	if m.detach(a) {
		t.Fatal("detached twice")
	}
	ended := newJob(core.JobSpec{})
	ended.finish(core.JobEnd{}, time.Now())
	if m.detach(ended) || ended.info.ID != "" || m.next != 2 {
		t.Fatalf("finished job detached: id %q, next %d", ended.info.ID, m.next)
	}
}

func TestFinishNotifies(t *testing.T) {
	cases := []struct {
		name     string
		detached bool
		reason   string
		notify   bool
		state    string
	}{
		{"detached exit", true, "", true, "exited"},
		{"detached timeout", true, stopTimeout, true, "timed_out"},
		{"detached kill", true, stopKilled, false, "killed"},
		{"foreground exit", false, "", false, "exited"},
		{"foreground timeout", false, stopTimeout, false, "timed_out"},
		{"foreground abort", false, stopAborted, false, "killed"},
	}
	for _, c := range cases {
		m := New(Options{})
		j := newJob(core.JobSpec{})
		if c.detached {
			m.detach(j)
		}
		if c.reason != "" && !j.stop(c.reason) {
			t.Fatalf("%s: stop failed", c.name)
		}
		recorded, notify := j.finish(core.JobEnd{ExitCode: 3}, time.Now())
		if !recorded || notify != c.notify {
			t.Errorf("%s: recorded %v notify %v, want notify %v", c.name, recorded, notify, c.notify)
		}
		if s := j.snapshot(); s.State != c.state || s.ExitCode != 3 {
			t.Errorf("%s: state %q code %d", c.name, s.State, s.ExitCode)
		}
		if recorded, notify := j.finish(core.JobEnd{}, time.Now()); recorded || notify {
			t.Errorf("%s: second finish recorded %v notify %v", c.name, recorded, notify)
		}
	}
}

func TestStopAfterEndIsRefused(t *testing.T) {
	j := newJob(core.JobSpec{})
	j.settled = true
	if j.stop(stopKilled) {
		t.Fatal("stopped a job whose end is fixed")
	}
	if !New(Options{}).detach(newJob(core.JobSpec{})) {
		t.Fatal("fresh job not detachable")
	}
	k := newJob(core.JobSpec{})
	if !k.stop(stopKilled) || k.stop(stopKilled) {
		t.Fatal("stop must succeed exactly once")
	}
}

func TestNotice(t *testing.T) {
	start := time.Now()
	info := core.JobInfo{ID: "bg-2", Command: "make", LogPath: "/abs/blobs/x.log", State: "exited", ExitCode: 2, Started: start, Ended: start.Add(5 * time.Second)}
	n := notice(info, 0, "a\nb\n")
	for _, want := range []string{"Background command bg-2 (`make`) exited with code 2 after 5s.", "```\na\nb\n```", "Full output: /abs/blobs/x.log. Read it with bash."} {
		if !strings.Contains(n, want) {
			t.Errorf("notice %q lacks %q", n, want)
		}
	}
	info.State = "timed_out"
	n = notice(info, 90*time.Second, "")
	for _, want := range []string{"stopped at its 90-second timeout", "It printed no output.", "/abs/blobs/x.log"} {
		if !strings.Contains(n, want) {
			t.Errorf("notice %q lacks %q", n, want)
		}
	}
}
