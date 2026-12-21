package runtime_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestWatchCommitsCompetingOwnersCancelOnlyTheAcceptedRun(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect changes")
	g := lifeNewGate()
	gateway := newScripted(t, func(_ int, _ wire.Request) string {
		g.hold()
		return answer("done")
	})
	t.Cleanup(g.openGate)
	ctx := deadline(t)
	poll := make(chan struct{})
	sleep := func(ctx context.Context, _ time.Duration) {
		select {
		case <-poll:
		case <-ctx.Done():
		}
	}
	opt := runtime.CommitWatchOptions{Timeout: time.Minute}
	// Use separate runtime instances with the same store and checkout.
	type watcher struct {
		cancel context.CancelFunc
		events chan runtime.CommitWatchEvent
		done   chan error
	}
	var owners [2]watcher
	for i := range owners {
		owner := repeatOwner(data, dir, gateway, runtime.Seams{Sleep: sleep})
		run, cancel := context.WithCancel(ctx)
		w := watcher{cancel: cancel, events: make(chan runtime.CommitWatchEvent, 4), done: make(chan error, 1)}
		t.Cleanup(cancel)
		owners[i] = w
		go func() {
			w.done <- owner.WatchCommits(run, r.ID, opt, func(e runtime.CommitWatchEvent) { w.events <- e })
		}()
		if ev := nextCommitEvent(ctx, t, w.events); ev.Status != "watching" {
			t.Fatalf("initial event = %+v", ev)
		}
	}
	fixtureGit(t, dir, "commit", "-q", "--allow-empty", "-m", "one shared occurrence")
	for range owners {
		select {
		case poll <- struct{}{}:
		case <-ctx.Done():
			t.Fatal("owners did not poll")
		}
	}
	select {
	case <-g.entered:
	case <-ctx.Done():
		t.Fatal("run did not reach gateway")
	}
	var started, refused runtime.CommitWatchEvent
	var winner, loser *watcher
	for i := range owners {
		w := &owners[i]
		ev := nextCommitEvent(ctx, t, w.events)
		switch ev.Status {
		case "started":
			started, winner = ev, w
		case "settled":
			if ev.Err == nil || ev.Result.RunID != "" {
				t.Fatalf("competing occurrence was not refused: %+v", ev)
			}
			refused, loser = ev, w
		}
	}
	if winner == nil || loser == nil || len(gateway.requests()) != 1 {
		t.Fatal("expected exactly one accepted investigation")
	}
	if refused.Work.RunID != "" && refused.Work.RunID != started.Work.RunID {
		t.Fatalf("duplicate named a different run: %+v", refused)
	}
	loser.cancel()
	winner.cancel()
	settled := nextCommitEvent(ctx, t, winner.events)
	if settled.Status != "settled" || settled.Work.RunID != started.Work.RunID || settled.Work.Outcome != "cancelled" {
		t.Fatalf("cancelled run was not settled: %+v", settled)
	}
	for _, w := range owners {
		if err := <-w.done; !errors.Is(err, context.Canceled) {
			t.Errorf("watcher stopped with %v", err)
		}
	}
	if list, err := rt.Conversations(t.Context()); err != nil || len(list) != 1 || list[0].ID != started.Work.ConversationID {
		t.Errorf("saved conversations = %+v, %v; want one attributed conversation", list, err)
	}
}

func nextCommitEvent(ctx context.Context, t *testing.T, events <-chan runtime.CommitWatchEvent) runtime.CommitWatchEvent {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-ctx.Done():
		t.Fatal("no watcher event before deadline")
		return runtime.CommitWatchEvent{}
	}
}

func TestWatchCommitsStopsWhenResponsibilityEnds(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect changes")
	gateway := done(t)
	opt := runtime.CommitWatchOptions{Timeout: time.Minute}
	owner := repeatOwner(data, dir, gateway, runtime.Seams{Sleep: func(_ context.Context, _ time.Duration) {
		if _, err := rt.EndResponsibility(t.Context(), r.ID); err != nil {
			t.Fatal(err)
		}
		fixtureGit(t, dir, "commit", "-q", "--allow-empty", "-m", "after end")
	}})
	count := 0
	observe := func(e runtime.CommitWatchEvent) {
		if e.Status != "watching" {
			t.Fatalf("ended responsibility dispatched: %+v", e)
		}
		count++
	}
	for range 2 {
		if err := owner.WatchCommits(deadline(t), r.ID, opt, observe); !errors.Is(err, runtime.ErrResponsibilityEnded) {
			t.Fatalf("watch = %v, want ended responsibility", err)
		}
	}
	if count != 1 || len(gateway.requests()) != 0 {
		t.Fatalf("ready count = %d, requests = %d; want one and zero", count, len(gateway.requests()))
	}
}

func TestWatchCommitsDoesNotDispatchHeadAlreadyPresentWhenOwnRunSettles(t *testing.T) {
	_, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	gateway := done(t)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	polls := 0
	owner := repeatOwner(data, dir, gateway, runtime.Seams{Sleep: func(_ context.Context, _ time.Duration) {
		polls++
		switch polls {
		case 1:
			fixtureGit(t, dir, "commit", "-q", "--allow-empty", "-m", "investigate")
		case 3:
			cancel()
		}
	}})
	a := createAssistant(t, owner, "ada")
	r := assign(t, owner, a.ID, "inspect changes")
	starts := 0
	err := owner.WatchCommits(ctx, r.ID, runtime.CommitWatchOptions{Timeout: time.Minute}, func(e runtime.CommitWatchEvent) {
		if e.Status == "started" {
			starts++
			fixtureGit(t, dir, "commit", "-q", "--allow-empty", "-m", "change while working")
		}
	})
	if !errors.Is(err, context.Canceled) || starts != 1 || len(gateway.requests()) != 1 {
		t.Fatalf("watch = %v, starts = %d, requests = %d; want one run", err, starts, len(gateway.requests()))
	}
}

func TestWatchCommitsDoesNotRetryBusyOccurrenceAcrossOwners(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	baseline := fixtureGit(t, dir, "rev-parse", "HEAD")
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "inspect changes")
	g := lifeNewGate()
	busy := newScripted(t, func(_ int, _ wire.Request) string {
		g.hold()
		return answer("done")
	})
	held := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: busy.model()}, g)
	held.seen.accepted(t)
	gateway := done(t)
	opt := runtime.CommitWatchOptions{Timeout: time.Minute}
	var revision string
	for _, first := range []bool{true, false} {
		ctx, cancel := context.WithCancel(deadline(t))
		t.Cleanup(cancel)
		fixtureGit(t, dir, "checkout", "--detach", baseline)
		owner := repeatOwner(data, dir, gateway, runtime.Seams{Sleep: func(_ context.Context, _ time.Duration) {
			if first {
				fixtureGit(t, dir, "commit", "-q", "--allow-empty", "-m", "busy occurrence")
				revision = fixtureGit(t, dir, "rev-parse", "HEAD")
			} else {
				fixtureGit(t, dir, "checkout", "--detach", revision)
			}
		}})
		var settled runtime.CommitWatchEvent
		var started bool
		err := owner.WatchCommits(ctx, r.ID, opt, func(e runtime.CommitWatchEvent) {
			if e.Status == "started" {
				started = true
			}
			if e.Status == "settled" {
				settled = e
				cancel()
			}
		})
		if !errors.Is(err, context.Canceled) || started || settled.Head != revision || settled.Work.RunID != "" || settled.Err == nil ||
			first && !errors.Is(settled.Err, runtime.ErrWorkspaceBusy) {
			t.Fatalf("first=%t: watch = %v, started = %t, settled = %+v", first, err, started, settled)
		}
		if first {
			if _, err := held.finish(t, g); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(gateway.requests()) != 0 {
		t.Fatal("an owner retried work on the busy occurrence")
	}
}

func TestWatchCommitsBaselinesSelectedWorktreeWithoutReplay(t *testing.T) {
	_, source, data := host(t, runtime.Seams{})
	commitFixture(t, source)
	checkout := filepath.Join(t.TempDir(), "linked checkout ; literal")
	fixtureGit(t, source, "worktree", "add", "--detach", checkout)
	baseline := fixtureGit(t, checkout, "rev-parse", "HEAD")
	fixtureGit(t, source, "commit", "-q", "--allow-empty", "-m", "source only")
	linkedGitDir := fixtureGit(t, checkout, "rev-parse", "--absolute-git-dir")
	t.Setenv("GIT_DIR", filepath.Join(source, ".git"))
	t.Setenv("GIT_WORK_TREE", source)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	const decision = "Finding: fixture passed\nEvidence: fixture check\nRecommendation: no change\nAlternative: rerun the check"
	gateway := newScripted(t, func(_ int, _ wire.Request) string { return answer(decision) })
	var revision string
	polls := 0
	rt := repeatOwner(data, checkout, gateway, runtime.Seams{Sleep: func(_ context.Context, _ time.Duration) {
		polls++
		switch polls {
		case 1:
			// Dirty files are not HEAD changes.
			if err := os.WriteFile(filepath.Join(checkout, "README.md"), []byte("dirty\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		case 2:
			if len(gateway.requests()) != 0 {
				t.Fatal("baseline or dirty edit started work")
			}
			fixtureGit(t, checkout, "--git-dir", linkedGitDir, "--work-tree", checkout, "commit", "-q", "--allow-empty", "-m", "intermediate")
			fixtureGit(t, checkout, "--git-dir", linkedGitDir, "--work-tree", checkout, "commit", "-q", "--allow-empty", "-m", "investigate")
			revision = fixtureGit(t, checkout, "--git-dir", linkedGitDir, "rev-parse", "HEAD")
		default:
			cancel()
		}
	}})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "investigate synthetic regressions")
	sibling := assign(t, rt, a.ID, "other work")
	remember(t, rt, a.ID, r.ID, "scoped memory")
	remember(t, rt, a.ID, sibling.ID, "sibling secret")
	var seen []runtime.CommitWatchEvent
	err := rt.WatchCommits(ctx, r.ID, runtime.CommitWatchOptions{Timeout: time.Minute}, func(e runtime.CommitWatchEvent) {
		seen = append(seen, e)
	})
	if !errors.Is(err, context.Canceled) || len(seen) != 3 || seen[0].Status != "watching" || seen[0].Head != baseline ||
		seen[1].Status != "started" || seen[1].Head != revision || seen[2].Status != "settled" || seen[2].Head != revision {
		t.Fatalf("watch = %v, events = %+v; want baseline %s, then one run for %s", err, seen, baseline, revision)
	}
	work := seen[2].Work
	if work.ResponsibilityID != r.ID || work.RunID == "" || work.ConversationID == "" || work.Outcome != "completed" || work.RunID != seen[1].Work.RunID {
		t.Fatalf("work = %+v, started = %+v", work, seen[1])
	}
	turns, err := reopen(data, checkout).Turns(t.Context(), work.ConversationID)
	if err != nil || len(turns) != 1 || turns[0].RunID != work.RunID || turns[0].Answer != decision {
		t.Fatalf("saved turns = %+v, %v; want the ordinary decision reply", turns, err)
	}
	reqs := gateway.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want one", len(reqs))
	}
	prompt := promptOf(reqs[0])
	for _, want := range []string{revision, "investigate synthetic regressions", "scoped memory", "Finding:", "Evidence:", "Recommendation:", "Alternative:"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q: %s", want, prompt)
		}
	}
	if strings.Contains(prompt, "sibling secret") {
		t.Errorf("prompt leaked sibling memory: %s", prompt)
	}
}
