package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/jobs"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// jobFixtureEnv makes TestJobFixtureProcess act as a job's command.
const jobFixtureEnv = "CALLOSUM_TEST_JOB_FIXTURE"

// TestJobFixtureProcess is not a test: started by a job with jobFixtureEnv
// set, this test binary prints "ready" and blocks until it is stopped. It
// is the only command a job of these tests runs.
func TestJobFixtureProcess(t *testing.T) {
	if os.Getenv(jobFixtureEnv) == "" {
		t.Skip("only runs as the command of a job")
	}
	fmt.Println("ready")
	for {
		time.Sleep(time.Hour)
	}
}

// A whole session on the real runtime: while a job runs in a checkout, a
// coding turn there is refused at once, naming the job, and nothing is
// sent; after /cd the next checkout takes a coding turn, and the session
// still lists and ends the job of the first.
func TestJobHoldsItsCheckoutWhileAnotherTakesCodingTurns(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("edited") })
	tr, _ := transportFor(t, p)
	a, b := twoCheckouts(t)
	t.Setenv(jobFixtureEnv, "1")
	script := strings.Join([]string{
		"/job run " + os.Args[0] + " -test.run=^TestJobFixtureProcess$",
		"edit here",
		"/cd ../b",
		"edit there",
		"/jobs",
	}, "\n") + "\n"
	var out, diag strings.Builder
	s := &terminal.Session{Transport: tr, Jobs: tr.Jobs, In: strings.NewReader(script), Out: &out, Err: &diag, Workspace: a}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	d := diag.String()
	started := regexp.MustCompile(`(?m)^job ([0-9a-f]{8}) started`).FindStringSubmatch(d)
	if started == nil {
		t.Fatalf("no job started:\n%s", d)
	}
	id := started[1]
	if p.count() != 1 || !slices.Equal(p.texts(0), []string{"edit there"}) {
		t.Fatalf("%d requests, want only the turn in the other checkout:\n%s", p.count(), d)
	}
	for _, want := range []string{
		"job " + id + " is running in this workspace",
		"/job stop " + id,
		id + " running",
		" · in " + a,
		"stopping job " + id + " with the session",
		"job " + id + " stopped",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("diagnostics lack %q:\n%s", want, d)
		}
	}
	if out.String() != "edited\n" {
		t.Errorf("answers %q", out.String())
	}
	if na, nb := conversations(t, tr, a), conversations(t, tr, b); na != 0 || nb != 1 {
		t.Errorf("a has %d conversations and b %d, want 0 and 1: the refused turn left nothing", na, nb)
	}

	// The same transport gives a refused prompt back to an editing session.
	m, err := tr.Jobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }() // stops the job below
	argv := []string{os.Args[0], "-test.run=^TestJobFixtureProcess$"}
	if _, err = m.Start(t.Context(), jobs.Request{Workspace: a, Command: argv}); err != nil {
		t.Fatal(err)
	}
	_, err = tr.Send(t.Context(), terminal.Turn{Prompt: "again", Workspace: a}, func(terminal.Event) {})
	if !errors.Is(err, terminal.ErrUnsendable) || !strings.Contains(err.Error(), "is running in this workspace") {
		t.Fatalf("Send while a job holds the workspace: %v", err)
	}
	if p.count() != 1 {
		t.Fatalf("the refused turn sent a request")
	}
}

func TestJobsNeedADataDirectory(t *testing.T) {
	tr := &inProcess{}
	if _, err := tr.Jobs(t.Context()); err == nil || !strings.Contains(err.Error(), "CALLOSUM_HOME") {
		t.Fatalf("Jobs without a data directory: %v", err)
	}
}
