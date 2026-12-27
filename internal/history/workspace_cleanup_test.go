package history

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	cleanupRepo = "/repo/.git"
	cleanupPath = "/data/workspaces/one"
	cleanupKey  = "key-1"
)

var cleanupStart = time.Unix(1_800_000_000, 5)

func recordCheckout(t *testing.T, s *Store, path string) ManagedCheckout {
	t.Helper()
	c, err := s.RecordManagedCheckout(t.Context(), ManagedCheckout{Path: path, Repository: cleanupRepo, Branch: "fix/login", Base: "base", Creation: `{"inode":7}`})
	must(t, err)
	return c
}

func enableCleanup(t *testing.T, s *Store) CleanupPolicy {
	t.Helper()
	p, err := s.SaveCleanupPolicy(t.Context(), CleanupPolicy{Repository: cleanupRepo, Enabled: true, Target: "main", Grace: time.Hour, DeleteBranch: true})
	must(t, err)
	return p
}

func mark(t *testing.T, s *Store, id, key string, at time.Time) ManagedCheckout {
	t.Helper()
	c, err := s.MarkCheckout(t.Context(), id, key, "reason "+key, at)
	must(t, err)
	return c
}

func eligibleCheckout(t *testing.T, s *Store) (ManagedCheckout, CleanupPolicy) {
	t.Helper()
	p := enableCleanup(t, s)
	return mark(t, s, recordCheckout(t, s, cleanupPath).ID, cleanupKey, cleanupStart), p
}

func retirementOf(c ManagedCheckout) CheckoutRetirement {
	return CheckoutRetirement{
		CheckoutID: c.ID, Repository: c.Repository, Path: c.Path, Recovery: "/recovery/one", Branch: c.Branch,
		Tip: "tip", Target: "main", TargetCommit: "target", Evidence: "ancestry", Proof: `{"pr":1}`, DeleteBranch: true,
	}
}

func retire(t *testing.T, s *Store, c ManagedCheckout, p CleanupPolicy) CheckoutRetirement {
	t.Helper()
	r, err := s.BeginRetirement(t.Context(), retirementOf(c), p.Revision, cleanupKey)
	must(t, err)
	return r
}

func managed(t *testing.T, s *Store, repository string) []ManagedCheckout {
	t.Helper()
	list, err := s.ManagedCheckouts(t.Context(), repository)
	must(t, err)
	return list
}

func TestManagedCheckoutsPersistInCreationOrder(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	a := recordCheckout(t, s, "/data/workspaces/b")
	b := recordCheckout(t, s, "/data/workspaces/a")
	other, err := s.RecordManagedCheckout(t.Context(), ManagedCheckout{Path: "/data/workspaces/c", Repository: "/other/.git"})
	must(t, err)
	if a.ID == "" || a.ID == b.ID || a.CreatedAt.IsZero() || !a.EligibleSince.IsZero() || !a.CheckedAt.IsZero() {
		t.Fatalf("recorded = %+v", a)
	}
	_, err = s.RecordManagedCheckout(t.Context(), ManagedCheckout{Path: a.Path, Repository: cleanupRepo})
	wantErr(t, err, ErrInvalid)
	closeStore(t, s)

	s = open(t, dir)
	if got := managed(t, s, cleanupRepo); !slices.Equal(got, []ManagedCheckout{a, b}) {
		t.Fatalf("checkouts = %+v", got)
	}
	if got := managed(t, s, ""); !slices.Equal(got, []ManagedCheckout{a, b, other}) {
		t.Fatalf("all checkouts = %+v", got)
	}
}

func TestMarkCheckoutKeepsOrRestartsTheCountdown(t *testing.T) {
	at := func(minutes int) time.Time { return cleanupStart.Add(time.Duration(minutes) * time.Minute) }
	type step struct {
		key       string
		at, since int
	}
	for name, steps := range map[string][]step{
		"same key keeps it":              {{"a", 0, 0}, {"a", 5, 0}, {"a", 9, 0}},
		"another key restarts it":        {{"a", 0, 0}, {"b", 5, 5}},
		"clock before start restarts it": {{"a", 5, 5}, {"a", 3, 3}},
		"clock before the last check":    {{"a", 0, 0}, {"a", 9, 0}, {"a", 5, 5}},
		"lost eligibility restarts it":   {{"a", 0, 0}, {"", 2, -1}, {"a", 5, 5}},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t, t.TempDir())
			c := recordCheckout(t, s, cleanupPath)
			for _, st := range steps {
				got := mark(t, s, c.ID, st.key, at(st.at))
				want := at(st.since)
				if st.since < 0 {
					want = time.Time{}
				}
				if !got.EligibleSince.Equal(want) || got.EligibleKey != st.key || !got.CheckedAt.Equal(at(st.at)) || got.Reason != "reason "+st.key {
					t.Fatalf("after %+v: %+v", st, got)
				}
				if saved := managed(t, s, ""); saved[0] != got {
					t.Fatalf("saved %+v, returned %+v", saved[0], got)
				}
			}
		})
	}
}

func TestKeepClearsEligibilityAndRefusesMarks(t *testing.T) {
	s := open(t, t.TempDir())
	c, p := eligibleCheckout(t, s)
	for _, kept := range []bool{true, false} {
		must(t, s.SetCheckoutKept(t.Context(), cleanupRepo, cleanupPath, kept))
		got := managed(t, s, "")[0]
		if got.Kept != kept || !got.EligibleSince.IsZero() || got.EligibleKey != "" {
			t.Fatalf("kept %t: %+v", kept, got)
		}
		_, err := s.BeginRetirement(t.Context(), retirementOf(c), p.Revision, cleanupKey)
		wantErr(t, err, ErrCleanupChanged)
		_, err = s.MarkCheckout(t.Context(), c.ID, cleanupKey, "", cleanupStart)
		if kept {
			wantErr(t, err, ErrCleanupChanged)
			mark(t, s, c.ID, "", cleanupStart)
		} else {
			must(t, err)
		}
	}
	wantErr(t, s.SetCheckoutKept(t.Context(), cleanupRepo, "/absent", true), ErrCheckoutNotManaged)
	wantErr(t, s.SetCheckoutKept(t.Context(), "/other/.git", cleanupPath, true), ErrCheckoutNotManaged)
	_, err := s.MarkCheckout(t.Context(), "absent", "", "", cleanupStart)
	wantErr(t, err, ErrCheckoutNotManaged)
	if s.Failed() {
		t.Fatal("a refusal failed the store")
	}
}

func TestPolicyChangesBumpTheRevisionAndClearEligibility(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	none, err := s.CleanupPolicyFor(t.Context(), cleanupRepo)
	if err != nil || none != (CleanupPolicy{Repository: cleanupRepo}) {
		t.Fatalf("no policy = %+v, %v", none, err)
	}
	c, p := eligibleCheckout(t, s)
	other, err := s.RecordManagedCheckout(t.Context(), ManagedCheckout{Path: "/else", Repository: "/other/.git"})
	must(t, err)
	mark(t, s, other.ID, cleanupKey, cleanupStart)

	again := p
	again.Revision, again.UpdatedAt = 99, time.Time{}
	same, err := s.SaveCleanupPolicy(t.Context(), again)
	if err != nil || same != p || managed(t, s, cleanupRepo)[0].EligibleKey != cleanupKey {
		t.Fatalf("identical save = %+v, %v", same, err)
	}
	for name, change := range map[string]func(*CleanupPolicy){
		"target":            func(p *CleanupPolicy) { p.Target = "release" },
		"grace":             func(p *CleanupPolicy) { p.Grace *= 2 },
		"branch":            func(p *CleanupPolicy) { p.DeleteBranch = !p.DeleteBranch },
		"github":            func(p *CleanupPolicy) { p.GitHub = !p.GitHub },
		"github repository": func(p *CleanupPolicy) { p.GitHubRepository = "o/r" },
		"enabled":           func(p *CleanupPolicy) { p.Enabled = !p.Enabled },
	} {
		mark(t, s, c.ID, cleanupKey, cleanupStart)
		next := p
		change(&next)
		saved, saveErr := s.SaveCleanupPolicy(t.Context(), next)
		must(t, saveErr)
		if saved.Revision != p.Revision+1 {
			t.Errorf("%s: revision %d after %d", name, saved.Revision, p.Revision)
		}
		if got := managed(t, s, cleanupRepo)[0]; got.EligibleKey != "" || !got.EligibleSince.IsZero() {
			t.Errorf("%s: still eligible: %+v", name, got)
		}
		p = saved
	}
	if got := managed(t, s, "/other/.git")[0]; got.EligibleKey != cleanupKey {
		t.Fatalf("another repository lost eligibility: %+v", got)
	}
	p.Enabled = true
	p, err = s.SaveCleanupPolicy(t.Context(), p)
	must(t, err)
	_, err = s.SaveCleanupPolicy(t.Context(), CleanupPolicy{Repository: "/off/.git"})
	must(t, err)
	closeStore(t, s)
	s = open(t, dir)
	if got, err := s.CleanupPolicies(t.Context()); err != nil || !slices.Equal(got, []CleanupPolicy{p}) {
		t.Fatalf("policies = %+v, %v; want %+v", got, err, p)
	}
	if got, err := s.CleanupPolicyFor(t.Context(), cleanupRepo); err != nil || got != p {
		t.Fatalf("policy = %+v, %v; want %+v", got, err, p)
	}
}

func TestBeginRetirementRechecksEverything(t *testing.T) {
	s := open(t, t.TempDir())
	c, p := eligibleCheckout(t, s)
	r := retirementOf(c)
	elsewhere, unknown := r, r
	elsewhere.Path = "/elsewhere"
	unknown.CheckoutID = "absent"
	for name, try := range map[string]struct {
		r        CheckoutRetirement
		revision int64
		key      string
	}{
		"revision":         {r, p.Revision + 1, cleanupKey},
		"key":              {r, p.Revision, "other"},
		"blank key":        {r, p.Revision, ""},
		"path":             {elsewhere, p.Revision, cleanupKey},
		"unknown checkout": {unknown, p.Revision, cleanupKey},
	} {
		if _, err := s.BeginRetirement(t.Context(), try.r, try.revision, try.key); !errors.Is(err, ErrCleanupChanged) {
			t.Errorf("%s: %v", name, err)
		}
	}
	disabled := p
	disabled.Enabled = false
	disabled, err := s.SaveCleanupPolicy(t.Context(), disabled)
	must(t, err)
	mark(t, s, c.ID, cleanupKey, cleanupStart)
	_, err = s.BeginRetirement(t.Context(), r, disabled.Revision, cleanupKey)
	wantErr(t, err, ErrCleanupChanged)
	if list, err := s.Retirements(t.Context(), ""); err != nil || len(list) != 0 || s.Failed() {
		t.Fatalf("refusals recorded %+v, %v, failed %t", list, err, s.Failed())
	}
}

func TestRetirementLifecyclePersists(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	c, p := eligibleCheckout(t, s)
	want := retirementOf(c)
	want.ID, want.StartedAt = "chosen", cleanupStart
	r, err := s.BeginRetirement(t.Context(), want, p.Revision, cleanupKey)
	must(t, err)
	if r.ID != "chosen" || r.State != RetirementRetiring || r.Tip != "tip" || r.Proof != want.Proof || !r.DeleteBranch || !r.StartedAt.Equal(cleanupStart) {
		t.Fatalf("begun = %+v", r)
	}
	_, err = s.BeginRetirement(t.Context(), retirementOf(c), p.Revision, cleanupKey)
	wantErr(t, err, ErrCleanupChanged)
	if len(managed(t, s, "")) != 1 {
		t.Fatal("a checkout being retired is no longer listed")
	}
	steps := []RetirementStep{{Name: "checkout", Outcome: "done", Detail: "moved", At: cleanupStart.Add(1)}, {Name: "branch", Outcome: "failed", At: cleanupStart.Add(2)}}
	_, err = s.RecordRetirementStep(t.Context(), r.ID, steps[0], RetirementRetiring)
	must(t, err)
	r, err = s.RecordRetirementStep(t.Context(), r.ID, steps[1], RetirementPartial)
	must(t, err)
	closeStore(t, s)

	s = open(t, dir)
	got, found, err := s.RetiredWorkspace(t.Context(), cleanupPath)
	if err != nil || !found || got.State != RetirementPartial || !slices.Equal(got.Steps, steps) || !got.UpdatedAt.Equal(r.UpdatedAt) {
		t.Fatalf("reopened = %+v, %t, %v", got, found, err)
	}
	if len(managed(t, s, "")) != 0 {
		t.Fatal("a partially retired checkout is still listed")
	}
	wantErr(t, s.SetCheckoutKept(t.Context(), cleanupRepo, cleanupPath, true), ErrCheckoutNotManaged)
	_, err = s.RecordRetirementStep(t.Context(), r.ID, steps[0], "done")
	wantErr(t, err, ErrInvalid)
	_, err = s.RecordRetirementStep(t.Context(), "absent", steps[0], RetirementRetired)
	wantErr(t, err, ErrRetirementNotFound)

	_, err = s.RecordRetirementStep(t.Context(), r.ID, RetirementStep{Name: "restore", Outcome: "done"}, RetirementRestored)
	must(t, err)
	if _, found, err = s.RetiredWorkspace(t.Context(), cleanupPath); err != nil || found {
		t.Fatalf("restored workspace is retired: %t, %v", found, err)
	}
	if list := managed(t, s, ""); len(list) != 1 || !list[0].EligibleSince.IsZero() {
		t.Fatalf("restored checkout = %+v, want a fresh countdown", list)
	}
	_, err = s.RecordRetirementStep(t.Context(), r.ID, steps[0], RetirementRetired)
	wantErr(t, err, ErrCleanupChanged)

	mark(t, s, c.ID, cleanupKey, cleanupStart)
	second := retire(t, s, c, p)
	list, err := s.Retirements(t.Context(), cleanupRepo)
	if err != nil || len(list) != 2 || list[0].ID != second.ID || list[1].ID != "chosen" || len(list[1].Steps) != 3 {
		t.Fatalf("retirements = %+v, %v", list, err)
	}
	if list, err = s.Retirements(t.Context(), "/other/.git"); err != nil || len(list) != 0 {
		t.Fatalf("other repository = %+v, %v", list, err)
	}
}

func TestRetiredWorkspaceRefusesNewWorkUntilRestored(t *testing.T) {
	for _, state := range []string{RetirementRetiring, RetirementRetired, RetirementPartial, RetirementAbandoned, RetirementRestored} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			s := open(t, t.TempDir())
			old := turn(t, s, bind(cleanupPath), "", "before", "answer", "completed")
			c, p := eligibleCheckout(t, s)
			r := retire(t, s, c, p)
			_, err := s.RecordRetirementStep(ctx, r.ID, RetirementStep{Name: "checkout", Outcome: "done"}, state)
			must(t, err)
			var want error
			if state != RetirementAbandoned && state != RetirementRestored {
				want = ErrWorkspaceRetired
			}
			a := scheduled("automation")
			a.Workspace = cleanupPath
			for name, accept := range map[string]func() error{
				"agent run":    func() error { return beginAndClose(ctx, s, "", agentRun) },
				"text run":     func() error { return beginAndClose(ctx, s, "", textRun) },
				"continuation": func() error { return beginAndClose(ctx, s, old.ID, agentRun) },
				"job":          func() error { return jobAndClose(ctx, s) },
				"automation":   func() error { return automationAndClose(ctx, s, a) },
			} {
				if err := accept(); !errors.Is(err, want) {
					t.Errorf("%s: %v, want %v", name, err, want)
				}
			}
			begin(t, s, "", "elsewhere", agentRun)
			if turns := show(t, s, cleanupPath, old.ID); turns[0].Answer != "answer" {
				t.Fatalf("saved chat = %+v", turns)
			}
			if s.Failed() {
				t.Fatal("a refusal failed the store")
			}
		})
	}
}

func beginAndClose(ctx context.Context, s *Store, id string, tools bool) error {
	p, err := s.Begin(ctx, bind(cleanupPath), id, "work", opts(tools))
	if err != nil {
		return err
	}
	return p.Close()
}

func jobAndClose(ctx context.Context, s *Store) error {
	o, err := s.AcceptJob(ctx, jobRequest(cleanupPath))
	if err != nil {
		return err
	}
	return o.Close()
}

func automationAndClose(ctx context.Context, s *Store, a Automation) error {
	r, _, err := s.AcceptAutomation(ctx, a)
	if err != nil {
		return err
	}
	return r.Close()
}

func TestPendingWorkBlocksRetirementUntilItSettles(t *testing.T) {
	assistant := func(t *testing.T, s *Store) (Assistant, Responsibility) {
		t.Helper()
		a, err := s.CreateAssistant(t.Context(), "ada")
		must(t, err)
		r, err := s.Assign(t.Context(), a.ID, cleanupPath, "keep it green")
		must(t, err)
		return a, r
	}
	for name, start := range map[string]func(t *testing.T, s *Store) func(){
		"run": func(t *testing.T, s *Store) func() {
			t.Helper()
			p, err := s.Begin(t.Context(), bind(cleanupPath), "", "work", opts(textRun))
			must(t, err)
			return func() { must(t, p.Finish(t.Context(), "done", "completed")); closePending(t, p) }
		},
		"dead run": func(t *testing.T, s *Store) func() {
			t.Helper()
			must(t, beginAndClose(t.Context(), s, "", agentRun))
			return func() { _, _, err := s.Recover(t.Context()); must(t, err) }
		},
		"job": func(t *testing.T, s *Store) func() {
			t.Helper()
			o, err := s.AcceptJob(t.Context(), jobRequest(cleanupPath))
			must(t, err)
			return func() {
				must(t, o.Settle(t.Context(), JobSettlement{State: JobExited}))
				must(t, o.Close())
			}
		},
		"automation": func(t *testing.T, s *Store) func() {
			t.Helper()
			a := scheduled("auto")
			a.Workspace = cleanupPath
			must(t, automationAndClose(t.Context(), s, a))
			return func() { recoverAutomations(t, s) }
		},
		"assistant trigger": func(t *testing.T, s *Store) func() {
			t.Helper()
			_, r := assistant(t, s)
			_, err := s.BeginAssistantWork(t.Context(), cleanupPath, r.ID, "t1", "req-1")
			must(t, err)
			return func() {
				p, err := s.Begin(t.Context(), bind(cleanupPath), "", "keep it green", Options{Tools: true, ClientRequest: "req-1", AssistantTriggerID: "t1"})
				must(t, err)
				must(t, p.Finish(t.Context(), "done", "completed"))
				closePending(t, p)
			}
		},
		"ended responsibility": func(t *testing.T, s *Store) func() {
			t.Helper()
			_, r := assistant(t, s)
			_, err := s.BeginAssistantWork(t.Context(), cleanupPath, r.ID, "t1", "req-1")
			must(t, err)
			return func() { _, err := s.EndResponsibility(t.Context(), cleanupPath, r.ID); must(t, err) }
		},
		"repeat": func(t *testing.T, s *Store) func() {
			t.Helper()
			_, r := assistant(t, s)
			_, err := s.SaveRepeat(t.Context(), cleanupPath, r.ID, time.Hour, time.Minute, time.Now)
			must(t, err)
			return func() { must(t, s.DropRepeat(t.Context(), cleanupPath, r.ID)) }
		},
		"matched event": func(t *testing.T, s *Store) func() {
			t.Helper()
			_, r := assistant(t, s)
			_, err := s.AddEventRule(t.Context(), cleanupPath, EventRule{ResponsibilityID: r.ID, Kind: "push", Sources: []string{"ci"}})
			must(t, err)
			d, err := s.RecordEvent(t.Context(), cleanupPath, AssistantEvent{Source: "ci", Kind: "push", Key: "1"})
			must(t, err)
			return func() { must(t, s.SettleEvent(t.Context(), d[0].ID, EventRefused, "no")) }
		},
		"assignment": func(t *testing.T, s *Store) func() {
			t.Helper()
			a, _ := assistant(t, s)
			pr, err := s.CreateProject(t.Context(), cleanupPath, "callosum")
			must(t, err)
			_, err = s.AddProjectAgent(t.Context(), pr.ID, a.ID)
			must(t, err)
			_, err = s.BeginAssignment(t.Context(), cleanupPath, pr.ID, a.ID, "w1", "req-1")
			must(t, err)
			return func() { must(t, s.ForgetAgentRun(t.Context(), "req-1")) }
		},
		"chat assignment": func(t *testing.T, s *Store) func() {
			t.Helper()
			a, _ := assistant(t, s)
			pr, err := s.CreateProject(t.Context(), cleanupPath, "callosum")
			must(t, err)
			_, err = s.AddProjectAgent(t.Context(), pr.ID, a.ID)
			must(t, err)
			p, err := s.Begin(t.Context(), bind("/private"), "", "start it", Options{AssistantChatID: a.ID, ClientRequest: "chat"})
			must(t, err)
			must(t, p.Finish(t.Context(), "starting", "completed"))
			closePending(t, p)
			must(t, s.RecordAssistantChatWork(t.Context(), a.ID, p.RunID, pr.ID, cleanupPath, "w1"))
			return func() {
				_, err := s.BeginAssignment(t.Context(), cleanupPath, pr.ID, a.ID, "w1", "req-1")
				must(t, err)
				must(t, s.ForgetAgentRun(t.Context(), "req-1"))
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t, t.TempDir())
			c, p := eligibleCheckout(t, s)
			settle := start(t, s)
			reason, err := s.PendingWork(t.Context(), cleanupPath)
			if err != nil || reason == "" {
				t.Fatalf("PendingWork = %q, %v", reason, err)
			}
			_, err = s.BeginRetirement(t.Context(), retirementOf(c), p.Revision, cleanupKey)
			if !errors.Is(err, ErrCleanupChanged) || !strings.Contains(err.Error(), reason) {
				t.Fatalf("BeginRetirement = %v, want %q", err, reason)
			}
			if other, otherErr := s.PendingWork(t.Context(), "/ws"); otherErr != nil || other != "" {
				t.Fatalf("another workspace = %q, %v", other, otherErr)
			}
			settle()
			if reason, err = s.PendingWork(t.Context(), cleanupPath); err != nil || reason != "" {
				t.Fatalf("PendingWork after settling = %q, %v", reason, err)
			}
			retire(t, s, c, p)
		})
	}
}

func TestWorkspaceRevisionChangesWithRunsAndJobs(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	seen := map[string]string{}
	changed := func(event string) {
		t.Helper()
		rev, err := s.WorkspaceRevision(ctx, cleanupPath)
		must(t, err)
		if before, ok := seen[rev]; ok {
			t.Fatalf("%s: revision %q unchanged since %s", event, rev, before)
		}
		seen[rev] = event
	}
	changed("empty")
	p, err := s.Begin(ctx, bind(cleanupPath), "", "work", opts(textRun))
	must(t, err)
	changed("run accepted")
	must(t, p.Finish(ctx, "", "failed"))
	closePending(t, p)
	changed("run finished")
	must(t, beginAndClose(ctx, s, p.ID, textRun))
	changed("run abandoned")
	_, _, err = s.Recover(ctx)
	must(t, err)
	changed("run recovered")
	o, err := s.AcceptJob(ctx, jobRequest(cleanupPath))
	must(t, err)
	changed("job accepted")
	must(t, o.Settle(ctx, JobSettlement{State: JobStopped}))
	must(t, o.Close())
	changed("job settled")
	a := scheduled("auto")
	a.Workspace = cleanupPath
	must(t, automationAndClose(ctx, s, a))
	changed("automation accepted")
	recoverAutomations(t, s)
	changed("automation recovered")

	before, err := s.WorkspaceRevision(ctx, cleanupPath)
	must(t, err)
	turn(t, s, bind("/ws"), "", "elsewhere", "", "completed")
	if after, err := s.WorkspaceRevision(ctx, cleanupPath); err != nil || after != before {
		t.Fatalf("another workspace changed the revision: %q to %q, %v", before, after, err)
	}
}

func TestRetirementAndNewWorkExcludeEachOther(t *testing.T) {
	a := scheduled("race")
	a.Workspace = cleanupPath
	for name, accept := range map[string]func(context.Context, *Store) error{
		"run":        func(ctx context.Context, s *Store) error { return beginAndClose(ctx, s, "", agentRun) },
		"job":        jobAndClose,
		"automation": func(ctx context.Context, s *Store) error { return automationAndClose(ctx, s, a) },
	} {
		t.Run(name, func(t *testing.T) {
			workFirst := 0
			for i := range 24 {
				dir := t.TempDir()
				s, other := open(t, dir), open(t, dir)
				c, p := eligibleCheckout(t, s)
				var workErr, retireErr error
				var wg sync.WaitGroup
				ready := make(chan struct{})
				wg.Go(func() { <-ready; workErr = accept(t.Context(), other) })
				wg.Go(func() {
					<-ready
					time.Sleep(time.Duration(i) * 100 * time.Microsecond)
					_, retireErr = s.BeginRetirement(t.Context(), retirementOf(c), p.Revision, cleanupKey)
				})
				close(ready)
				wg.Wait()
				started := workErr == nil && errors.Is(retireErr, ErrCleanupChanged)
				retired := retireErr == nil && errors.Is(workErr, ErrWorkspaceRetired)
				if started == retired {
					t.Fatalf("work: %v; retirement: %v", workErr, retireErr)
				}
				if started {
					workFirst++
				}
			}
			t.Logf("work came first in %d of 24 races", workFirst)
		})
	}
}

func TestOnlyOneConcurrentRetirementBegins(t *testing.T) {
	dir := t.TempDir()
	s, other := open(t, dir), open(t, dir)
	c, p := eligibleCheckout(t, s)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, store := range []*Store{s, other} {
		wg.Go(func() { _, errs[i] = store.BeginRetirement(t.Context(), retirementOf(c), p.Revision, cleanupKey) })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrCleanupChanged) {
		t.Fatalf("errors = %v", errs)
	}
}

func TestVersionThirtyFiveStoreAddsWorkspaceCleanup(t *testing.T) {
	dir := t.TempDir()
	s, err := openWith(t.Context(), dir, migrations[:35])
	must(t, err)
	old := turn(t, s, bind(cleanupPath), "", "before", "answer", "completed")
	closeStore(t, s)
	dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
	before := dump()

	s = open(t, dir)
	if v := rawVersion(t, dir); v != latestVersion {
		t.Fatalf("version = %d, want %d", v, latestVersion)
	}
	if got, want := schemaText(t, dir), freshSchema(t); got != want {
		t.Fatalf("upgraded schema differs from a fresh store:\ngot  %s\nwant %s", got, want)
	}
	if after := dump(); after != before {
		t.Fatalf("upgrade changed saved history:\nbefore %s\nafter  %s", before, after)
	}
	c, p := eligibleCheckout(t, s)
	retire(t, s, c, p)
	wantErr(t, beginAndClose(t.Context(), s, old.ID, agentRun), ErrWorkspaceRetired)
}

func TestCheckoutLocksShareAndExclude(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, other := open(t, dir), open(t, dir)
	first, err := s.HoldCheckout(ctx, cleanupPath)
	must(t, err)
	second, err := other.HoldCheckout(ctx, cleanupPath)
	must(t, err)
	closeStore(t, s)
	first()
	first()
	_, err = other.TryRetireCheckout(ctx, cleanupPath)
	wantErr(t, err, ErrConflict)
	elsewhere, err := other.TryRetireCheckout(ctx, "/elsewhere")
	must(t, err)
	elsewhere()
	second()

	exclusive, err := other.TryRetireCheckout(ctx, cleanupPath)
	must(t, err)
	s = open(t, dir)
	_, err = s.TryRetireCheckout(ctx, cleanupPath)
	wantErr(t, err, ErrConflict)
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	_, err = s.HoldCheckout(short, cleanupPath)
	wantErr(t, err, context.DeadlineExceeded)
	time.AfterFunc(20*time.Millisecond, exclusive)
	waited, err := s.HoldCheckout(ctx, cleanupPath)
	must(t, err)
	waited()

	sweep, err := s.TryCleanupSweep(ctx)
	must(t, err)
	_, err = other.TryCleanupSweep(ctx)
	wantErr(t, err, ErrConflict)
	sweep()
	sweep, err = other.TryCleanupSweep(ctx)
	must(t, err)
	sweep()
}

func TestReleaseUnlocksADescriptorSharedWithAChild(t *testing.T) {
	s := open(t, t.TempDir())
	must(t, s.root.MkdirAll(checkoutLocks, 0o700))
	f, err := lockShared(t.Context(), s.root, checkoutLock(cleanupPath), time.Second, ErrConflict)
	must(t, err)
	child := exec.CommandContext(t.Context(), "cat")
	child.ExtraFiles = []*os.File{f}
	in, err := child.StdinPipe()
	must(t, err)
	must(t, child.Start())
	_, err = s.TryRetireCheckout(t.Context(), cleanupPath)
	wantErr(t, err, ErrConflict)
	releaseLock(f)()
	release, err := s.TryRetireCheckout(t.Context(), cleanupPath)
	must(t, err)
	release()
	must(t, in.Close())
	must(t, child.Wait())
}

func TestCheckoutIsSharedAcrossProcesses(t *testing.T) {
	const env = "CLEANUP_LOCK_DIR"
	if dir := os.Getenv(env); dir != "" {
		s := open(t, dir)
		release, err := s.HoldCheckout(t.Context(), cleanupPath)
		must(t, err)
		_, _ = os.Stdout.WriteString("held\n")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		release()
		return
	}
	dir := t.TempDir()
	s := open(t, dir)
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCheckoutIsSharedAcrossProcesses$") //nolint:gosec // Re-executes this test binary.
	child.Env = append(os.Environ(), env+"="+dir)
	in, err := child.StdinPipe()
	must(t, err)
	out, err := child.StdoutPipe()
	must(t, err)
	must(t, child.Start())
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "held\n" {
		t.Fatalf("child: %q, %v", line, err)
	}
	shared, err := s.HoldCheckout(t.Context(), cleanupPath)
	must(t, err)
	shared()
	_, err = s.TryRetireCheckout(t.Context(), cleanupPath)
	wantErr(t, err, ErrConflict)
	must(t, child.Process.Kill())
	_ = child.Wait()
	_ = in.Close()
	release, err := s.TryRetireCheckout(t.Context(), cleanupPath)
	must(t, err)
	release()
}

func TestWorkBelowACheckoutBelongsToIt(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	c, p := eligibleCheckout(t, s)
	before, err := s.WorkspaceRevision(ctx, cleanupPath)
	must(t, err)
	start := func(workspace string) (*Pending, error) {
		return s.Begin(ctx, bind(workspace), "", "work", opts(agentRun))
	}
	sibling, err := start(cleanupPath + "-other")
	must(t, err)
	if reason, pendingErr := s.PendingWork(ctx, cleanupPath); pendingErr != nil || reason != "" {
		t.Fatalf("a sibling counts as pending: %q, %v", reason, pendingErr)
	}
	run, err := start(cleanupPath + "/sub")
	must(t, err)
	_, err = s.BeginRetirement(ctx, retirementOf(c), p.Revision, cleanupKey)
	wantErr(t, err, ErrCleanupChanged)
	must(t, run.Finish(ctx, "done", "completed"))
	closePending(t, run)
	closePending(t, sibling)
	if after, revisionErr := s.WorkspaceRevision(ctx, cleanupPath); revisionErr != nil || after == before {
		t.Fatalf("revision = %q, %v", after, revisionErr)
	}
	retire(t, s, c, p)
	_, err = start(cleanupPath + "/sub")
	wantErr(t, err, ErrWorkspaceRetired)
	if _, found, readErr := s.RetiredWorkspace(ctx, cleanupPath+"/sub"); readErr != nil || !found {
		t.Fatalf("retired below = %v, %v", found, readErr)
	}
	if _, found, readErr := s.RetiredWorkspace(ctx, cleanupPath+"-other"); readErr != nil || found {
		t.Fatalf("sibling retired = %v, %v", found, readErr)
	}
}
