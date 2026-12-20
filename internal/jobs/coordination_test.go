package jobs_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/jobs"
)

// workspace makes one more disposable workspace.
func workspace(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// A stop request is answered at once; the owner's observer learns of the
// ending, so no client has to ask again.
func TestRequestStopReturnsBeforeTheSettlement(t *testing.T) {
	f := newFixture(t)
	owner, other := f.client(), f.client()
	var ev events
	// The command ignores SIGTERM, so the job cannot settle within the grace period.
	h := start(t, owner, jobs.Request{Workspace: f.dir, Command: helperCommand("stubborn", f.path("mark")), Grace: time.Second, Observe: ev.observe})
	eventually(t, "the command to ignore SIGTERM", func() bool { out, _ := output(t, owner, f.dir, h.ID, 0); return out != "" })

	for name, m := range map[string]*jobs.Manager{"a second client": other, "the owner": owner} {
		j, err := m.RequestStop(t.Context(), f.dir, h.ID)
		if err != nil || j.State != jobs.StateStopping || !j.StopRequested || j.ExitCode != nil {
			t.Fatalf("RequestStop by %s = %+v, %v", name, j, err)
		}
		select {
		case <-h.Done():
			t.Fatalf("RequestStop by %s waited for the settlement", name)
		default:
		}
	}
	if j := settled(t, h); j.State != jobs.StateStopped || exitCode(j) != 137 {
		t.Fatalf("settled job = %+v", j)
	}
	if last := ev.last(); last.Kind != jobs.EventSettled || last.Job.State != jobs.StateStopped {
		t.Fatalf("the owner's last event = %+v", last)
	}
	// A request for a settled job reports the ending and changes nothing.
	if j, err := other.RequestStop(t.Context(), f.dir, h.ID); err != nil || j.State != jobs.StateStopped {
		t.Fatalf("RequestStop after the ending = %+v, %v", j, err)
	}
}

// A job holds only its own workspace: another one takes a job meanwhile,
// and the manager that started both reaches each from either workspace
// without confusing them.
func TestJobsInTwoWorkspacesStayApart(t *testing.T) {
	f := newFixture(t)
	owner, other := f.client(), f.client()
	second := workspace(t)
	gate := f.path("gate")
	a := start(t, owner, jobs.Request{Workspace: f.dir, Command: helperCommand("wait", f.path("never"))})
	b := start(t, owner, jobs.Request{Workspace: second, Command: helperCommand("wait", gate)})

	if owned := owner.Owned(); len(owned) != 2 || owned[0].ID != b.ID || owned[1].ID != a.ID || owned[1].Workspace != f.dir {
		t.Fatalf("Owned = %+v, want the later job first", owned)
	}
	if owned := other.Owned(); len(owned) != 0 {
		t.Fatalf("a second client owns %+v", owned)
	}
	if list, err := owner.List(t.Context(), second); err != nil || len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("List of the second workspace = %+v, %v", list, err)
	}
	// From the second workspace the owner still reaches the first job...
	found, err := owner.Locate(t.Context(), second, a.ID[:8])
	if err != nil || found.ID != a.ID || found.Workspace != f.dir || found.State != jobs.StateRunning {
		t.Fatalf("Locate from another workspace = %+v, %v", found, err)
	}
	// ...which a client that does not own it does not.
	if _, err := other.Locate(t.Context(), second, a.ID); !errors.Is(err, history.ErrJobNotFound) {
		t.Fatalf("Locate by a client that owns nothing: %v", err)
	}
	if own, err := owner.Locate(t.Context(), second, b.ID); err != nil || own.Workspace != second {
		t.Fatalf("Locate of the workspace's own job = %+v, %v", own, err)
	}

	if _, err := owner.Stop(t.Context(), found.Workspace, found.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if j := status(t, other, second, b.ID); j.State != jobs.StateRunning || j.StopRequested {
		t.Fatalf("stopping the first job touched the second: %+v", j)
	}
	// Settled, the first job belongs to its workspace only.
	if _, err := owner.Locate(t.Context(), second, a.ID); !errors.Is(err, history.ErrJobNotFound) {
		t.Fatalf("Locate of a settled job of another workspace: %v", err)
	}
	f.release(gate)
	if j := settled(t, b); j.State != jobs.StateExited || exitCode(j) != 0 {
		t.Fatalf("second job = %+v", j)
	}
}

// A second job in a workspace is refused at once, naming the first; nothing
// waits for the slot and nothing is recorded.
func TestSecondJobInAWorkspaceIsRefusedNamingTheFirst(t *testing.T) {
	f := newFixture(t)
	owner, other := f.client(), f.client()
	mark := f.path("mark")
	first := start(t, owner, jobs.Request{Workspace: f.dir, Command: helperCommand("wait", f.path("never"))})
	for name, m := range map[string]*jobs.Manager{"the owner": owner, "a second client": other} {
		_, err := m.Start(t.Context(), jobs.Request{Workspace: f.dir, Command: helperCommand("stubborn", mark)})
		busy, ok := errors.AsType[*jobs.BusyError](err)
		if !ok || busy.JobID != first.ID || !errors.Is(err, jobs.ErrWorkspaceBusy) {
			t.Fatalf("Start by %s while a job runs: %v", name, err)
		}
	}
	if list, err := other.List(t.Context(), f.dir); err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v; want only the first job", list, err)
	}
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused command ran: %v", err)
	}
}

// Clients name a workspace as they know it; its jobs are found under any
// path to the same directory.
func TestWorkspaceReachedThroughASymlinkIsTheSameWorkspace(t *testing.T) {
	f := newFixture(t)
	m := f.client()
	link := filepath.Join(workspace(t), "link")
	if err := os.Symlink(f.dir, link); err != nil {
		t.Fatal(err)
	}
	h := start(t, m, jobs.Request{Workspace: link, Command: helperCommand("print", "out\n", "", "0")})
	if j := settled(t, h); j.Workspace != f.dir {
		t.Fatalf("job workspace = %q, want %q", j.Workspace, f.dir)
	}
	for _, dir := range []string{f.dir, link} {
		if j, err := m.Status(t.Context(), dir, h.ID); err != nil || j.Workspace != f.dir {
			t.Errorf("Status through %s = %+v, %v", dir, j, err)
		}
		if list, err := m.List(t.Context(), dir); err != nil || len(list) != 1 {
			t.Errorf("List through %s = %+v, %v", dir, list, err)
		}
	}
	if _, err := m.List(t.Context(), "relative"); !errors.Is(err, jobs.ErrInvalid) {
		t.Errorf("List of a relative workspace: %v", err)
	}
}

func TestParseCommand(t *testing.T) {
	for line, want := range map[string][]string{
		"go test ./...":                     {"go", "test", "./..."},
		"  make   -j4\ttest ":               {"make", "-j4", "test"},
		`sh -c 'go test ./... 2>&1 | tail'`: {"sh", "-c", "go test ./... 2>&1 | tail"},
		`echo "a \"quoted\" $HOME" 'it''s'`: {"echo", `a "quoted" $HOME`, "its"},
		`run a\ b "" c\\d '\n'`:             {"run", "a b", "", `c\d`, `\n`},
		`printf "%s\n" ~ * $(id)`:           {"printf", `%s\n`, "~", "*", "$(id)"},
		"über 'näive café'":                 {"über", "näive café"},
	} {
		got, err := jobs.ParseCommand(line)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseCommand(%q) = %q, %v; want %q", line, got, err, want)
		}
	}
	for _, line := range []string{"", "   ", `echo 'open`, `echo "open`, `echo trailing\`, `'' x`} {
		if got, err := jobs.ParseCommand(line); !errors.Is(err, jobs.ErrInvalid) {
			t.Errorf("ParseCommand(%q) = %q, %v; want ErrInvalid", line, got, err)
		}
	}
}
