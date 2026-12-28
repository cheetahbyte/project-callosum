package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

const (
	cleanupInterval = time.Minute
	// proofLifetime bounds how long the automatic loop reuses a provider's
	// answer. A retirement always asks again.
	proofLifetime = 10 * time.Minute
	retiredDir    = "retired"
)

// ServeWorkspaceCleanup sweeps now and then every minute until ctx ends. The
// host runs it without any client. observe, if non-nil, is called after each
// pass and must return promptly.
func (rt *Runtime) ServeWorkspaceCleanup(ctx context.Context, observe func(WorkspaceSweepView, error)) error {
	return rt.serveCleanup(ctx, observe, func() func() { return func() {} })
}

// ServeHostedCleanup lets the host restart between passes, never during retirement.
func (rt *Runtime) ServeHostedCleanup(ctx context.Context, begin func() func()) error {
	return rt.serveCleanup(ctx, nil, begin)
}

func (rt *Runtime) serveCleanup(ctx context.Context, observe func(WorkspaceSweepView, error), begin func() func()) error {
	if observe == nil {
		observe = func(WorkspaceSweepView, error) {}
	}
	sleep := rt.opt.Seams.Sleep
	if sleep == nil {
		sleep = sleepCheckIn
	}
	lookup := rememberProofs(rt.squashProof(), rt.clock())
	for ctx.Err() == nil {
		done := begin()
		if done == nil {
			return nil
		}
		view, err := rt.sweepWorkspaces(ctx, lookup, 5*cleanupInterval)
		done()
		if ctx.Err() != nil {
			break
		}
		observe(view, err)
		sleep(ctx, cleanupInterval)
	}
	return ctx.Err()
}

// SweepWorkspaces makes one pass over the repositories of this data directory
// that opted in: it settles interrupted retirements, starts or resets grace
// periods and retires what is due. It needs no workspace. ErrCleanupBusy
// means that another process is sweeping.
func (rt *Runtime) SweepWorkspaces(ctx context.Context) (WorkspaceSweepView, error) {
	return rt.sweepWorkspaces(ctx, rt.squashProof(), 0)
}

func (rt *Runtime) squashProof() workspace.SquashLookup {
	if rt.opt.Seams.SquashProof != nil {
		return rt.opt.Seams.SquashProof
	}
	return workspace.GitHubSquashProof
}

func rememberProofs(lookup workspace.SquashLookup, now func() time.Time) workspace.SquashLookup {
	type answer struct {
		proofs []workspace.SquashProof
		at     time.Time
	}
	var mu sync.Mutex
	known := map[workspace.SquashQuery]answer{}
	fresh := func(a answer) bool {
		age := now().Sub(a.at)
		return age >= 0 && age < proofLifetime
	}
	return func(ctx context.Context, q workspace.SquashQuery) ([]workspace.SquashProof, error) {
		mu.Lock()
		a, ok := known[q]
		mu.Unlock()
		if ok && fresh(a) {
			return a.proofs, nil
		}
		proofs, err := lookup(ctx, q)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		for old, a := range known {
			if !fresh(a) {
				delete(known, old)
			}
		}
		known[q] = answer{proofs, now()}
		return proofs, nil
	}
}

type workspaceSweep struct {
	maxGap time.Duration
	rt     *Runtime
	store  *history.Store
	now    func() time.Time
	lookup workspace.SquashLookup
	view   WorkspaceSweepView
}

func (rt *Runtime) sweepWorkspaces(ctx context.Context, lookup workspace.SquashLookup, maxGap time.Duration) (WorkspaceSweepView, error) {
	now := rt.clock()
	s := &workspaceSweep{rt: rt, maxGap: maxGap, now: now, lookup: lookup, view: WorkspaceSweepView{
		Version: ReadVersion, CheckedAt: now().UTC(), Retirements: []WorkspaceRetirement{}, Failures: []WorkspaceSweepFailure{},
	}}
	store, err := rt.openStore(ctx)
	if err != nil {
		return s.view, err
	}
	defer func() { _ = store.Close() }()
	s.store = store
	release, err := store.TryCleanupSweep(ctx)
	if errors.Is(err, history.ErrConflict) {
		return s.view, ErrCleanupBusy
	}
	if err != nil {
		return s.view, err
	}
	defer release()
	retirements, err := store.Retirements(ctx, "")
	if err != nil {
		return s.view, err
	}
	for _, r := range retirements {
		if r.State == history.RetirementRetiring {
			if err = s.resume(ctx, r); err != nil {
				s.fail(r.Path, err)
			}
		}
	}
	policies, err := store.CleanupPolicies(ctx)
	if err != nil {
		return s.view, err
	}
	for _, p := range policies {
		if err = s.repository(ctx, p); err != nil {
			s.fail(p.Repository, err)
		}
	}
	return s.view, ctx.Err()
}

func (s *workspaceSweep) fail(path string, err error) {
	s.view.Failures = append(s.view.Failures, WorkspaceSweepFailure{Path: path, Detail: err.Error()})
}

func (s *workspaceSweep) report(r history.CheckoutRetirement) {
	s.view.Retirements = append(s.view.Retirements, retirementView(r))
}

func (s *workspaceSweep) repository(ctx context.Context, p history.CleanupPolicy) error {
	records, err := s.candidates(ctx, p.Repository)
	if err != nil || len(records) == 0 {
		return err
	}
	report, err := workspace.InspectCleanupWith(ctx, p.Repository, cleanupOptions(p, nil))
	if err == nil && p.GitHub {
		report, err = s.withProofs(ctx, p, report, records)
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for _, record := range records {
			err = errors.Join(err, s.mark(ctx, record, "", "the repository could not be inspected"))
		}
		return err
	}
	for _, record := range records {
		if err = s.checkout(ctx, p, record, report); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.fail(record.Path, err)
		}
	}
	return nil
}

func (s *workspaceSweep) candidates(ctx context.Context, repository string) ([]history.ManagedCheckout, error) {
	records, err := s.store.ManagedCheckouts(ctx, repository)
	if err != nil {
		return nil, err
	}
	var out []history.ManagedCheckout
	for _, record := range records {
		_, retiring, err := s.store.RetiredWorkspace(ctx, record.Path)
		if err != nil {
			return nil, err
		}
		if !record.Kept && !retiring {
			out = append(out, record)
		}
	}
	return out, nil
}

// withProofs asks the provider only about managed checkouts that nothing but
// the missing merge keeps.
func (s *workspaceSweep) withProofs(ctx context.Context, p history.CleanupPolicy, report workspace.CleanupReport, records []history.ManagedCheckout) (workspace.CleanupReport, error) {
	tips := map[string]bool{}
	for _, c := range report.Checkouts {
		record := recordOf(records, c.Path)
		if record == nil || !slices.ContainsFunc(c.Blockers, awaitsSquashProof) {
			continue
		}
		c.Blockers = slices.DeleteFunc(slices.Clone(c.Blockers), awaitsSquashProof)
		state, err := assessCheckout(ctx, s.store, p, c, record)
		if err != nil {
			return report, err
		}
		if len(state.blockers) == 0 {
			tips[c.Tip] = true
		}
	}
	if len(tips) == 0 {
		return report, nil
	}
	return workspace.InspectCleanupWith(ctx, p.Repository, cleanupOptions(p, func(ctx context.Context, q workspace.SquashQuery) ([]workspace.SquashProof, error) {
		if !tips[q.Head] {
			return nil, nil
		}
		return s.lookup(ctx, q)
	}))
}

func (s *workspaceSweep) mark(ctx context.Context, record history.ManagedCheckout, key, reason string) error {
	_, err := s.store.MarkCheckout(ctx, record.ID, key, reason, s.now())
	if errors.Is(err, history.ErrCleanupChanged) {
		return nil
	}
	return err
}

func (s *workspaceSweep) checkout(ctx context.Context, p history.CleanupPolicy, record history.ManagedCheckout, report workspace.CleanupReport) error {
	c, state, reason, err := s.assess(ctx, p, record, report)
	if err != nil {
		return err
	}
	if reason == "" {
		var release func()
		if release, reason, err = s.claim(ctx, record.Path); err != nil {
			return err
		}
		release()
	}
	if reason != "" {
		return s.mark(ctx, record, "", reason)
	}
	if s.maxGap > 0 && record.EligibleKey != "" && s.now().Sub(record.CheckedAt) > s.maxGap {
		if err = s.mark(ctx, record, "", "automatic checks interrupted"); err != nil {
			return err
		}
	}
	marked, err := s.store.MarkCheckout(ctx, record.ID, state.key, "", s.now())
	if errors.Is(err, history.ErrCleanupChanged) {
		return nil
	}
	if err != nil || s.now().Before(marked.EligibleSince.Add(p.Grace)) {
		return err
	}
	return s.retire(ctx, p, marked, c)
}

// assess returns why the checkout is not eligible, or its state.
func (s *workspaceSweep) assess(ctx context.Context, p history.CleanupPolicy, record history.ManagedCheckout, report workspace.CleanupReport) (workspace.CleanupCheckout, checkoutState, string, error) {
	i := slices.IndexFunc(report.Checkouts, func(c workspace.CleanupCheckout) bool { return c.Path == record.Path })
	if i < 0 {
		return workspace.CleanupCheckout{}, checkoutState{}, "Git has no usable worktree registered at this path", nil
	}
	c := report.Checkouts[i]
	state, err := assessCheckout(ctx, s.store, p, c, &record)
	if err != nil || len(state.blockers) == 0 {
		return c, state, "", err
	}
	return c, state, state.blockers[0].Detail, nil
}

// claim excludes terminals, runs and jobs from the checkout until release, or
// says who is using it.
func (s *workspaceSweep) claim(ctx context.Context, path string) (release func(), busy string, err error) {
	hold, err := s.store.TryRetireCheckout(ctx, path)
	if errors.Is(err, history.ErrConflict) {
		return func() {}, "a terminal is open here", nil
	}
	if err != nil {
		return func() {}, "", err
	}
	slot, err := localtools.OpenWritable(path)
	if err != nil {
		hold()
		if errors.Is(err, localtools.ErrBusy) {
			return func() {}, "a Callosum run or background job is active here", nil
		}
		return func() {}, "the checkout could not be reserved", nil
	}
	return func() {
		_ = slot.Close()
		hold()
	}, "", nil
}

// retire checks everything again while no Callosum work can enter the
// checkout. The provider is asked before that, so that nobody waits for it:
// what it merged at an exact head does not change.
func (s *workspaceSweep) retire(ctx context.Context, p history.CleanupPolicy, record history.ManagedCheckout, seen workspace.CleanupCheckout) error {
	var lookup workspace.SquashLookup
	if seen.Merge.Evidence == workspace.EvidenceSquash {
		proofs, err := s.rt.squashProof()(ctx, workspace.SquashQuery{Repository: p.GitHubRepository, Branch: p.Target, Head: seen.Tip})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return s.mark(ctx, record, "", "the pull request provider is unavailable")
		}
		lookup = func(_ context.Context, q workspace.SquashQuery) ([]workspace.SquashProof, error) {
			if q.Head != seen.Tip {
				return nil, nil
			}
			return proofs, nil
		}
	}
	release, busy, err := s.claim(ctx, record.Path)
	if err != nil {
		return err
	}
	defer release()
	if busy != "" {
		return s.mark(ctx, record, "", busy)
	}
	options := cleanupOptions(p, lookup)
	options.Only = record.Path
	report, err := workspace.InspectCleanupWith(ctx, p.Repository, options)
	if err != nil {
		return err
	}
	c, state, reason, err := s.assess(ctx, p, record, report)
	if err != nil {
		return err
	}
	if reason != "" || state.key != record.EligibleKey {
		return s.mark(ctx, record, state.key, reason)
	}
	r, git, err := s.begin(ctx, p, record, c, report.Target)
	if errors.Is(err, history.ErrCleanupChanged) {
		return s.mark(ctx, record, "", "the workspace changed just before its retirement")
	}
	if err != nil {
		return err
	}
	s.rt.hit("retirement-recorded")
	late, err := workspace.RetireCheckout(ctx, git, s.rt.hit)
	if err != nil {
		return errors.Join(err, s.settle(ctx, r, git, err.Error()))
	}
	return s.finish(ctx, r, git, p.Revision, late)
}

func (s *workspaceSweep) begin(ctx context.Context, p history.CleanupPolicy, record history.ManagedCheckout, c workspace.CleanupCheckout, target workspace.CleanupTarget) (history.CheckoutRetirement, workspace.Retirement, error) {
	data, err := filepath.EvalSymlinks(s.rt.opt.DataDir)
	if err != nil {
		return history.CheckoutRetirement{}, workspace.Retirement{}, err
	}
	id := strings.ToLower(rand.Text())
	r, err := s.store.BeginRetirement(ctx, history.CheckoutRetirement{
		ID: id, CheckoutID: record.ID, Repository: record.Repository, Path: record.Path, Recovery: filepath.Join(data, retiredDir, id),
		Branch: c.Branch, Tip: c.Tip, Target: target.Branch, TargetCommit: target.Commit,
		Evidence: c.Merge.Evidence, Proof: c.Merge.Commit, DeleteBranch: p.DeleteBranch, StartedAt: s.now(),
	}, p.Revision, record.EligibleKey)
	if err != nil {
		return r, workspace.Retirement{}, err
	}
	git, err := gitRetirement(r, record)
	return r, git, err
}

func gitRetirement(r history.CheckoutRetirement, record history.ManagedCheckout) (workspace.Retirement, error) {
	git := workspace.Retirement{Repository: r.Repository, Path: r.Path, Recovery: r.Recovery, Branch: r.Branch, Tip: r.Tip}
	if err := json.Unmarshal([]byte(record.Creation), &git.Created); err != nil {
		return git, fmt.Errorf("the creation record of %s is unreadable: %w", r.Path, err)
	}
	return git, nil
}

func (s *workspaceSweep) record(ctx context.Context, r history.CheckoutRetirement, name, outcome, detail, state string) (history.CheckoutRetirement, error) {
	bounded, cancel := s.rt.bounded(ctx)
	defer cancel()
	return s.store.RecordRetirementStep(bounded, r.ID, history.RetirementStep{Name: name, Outcome: outcome, Detail: detail, At: s.now()}, state)
}

// finish records the moved checkout and, only if chosen, removes its branch.
func (s *workspaceSweep) finish(ctx context.Context, r history.CheckoutRetirement, git workspace.Retirement, policy int64, late string) error {
	state := history.RetirementRetired
	if r.DeleteBranch {
		state = history.RetirementRetiring
	}
	r, err := s.record(ctx, r, "checkout", "done", late, state)
	if err != nil {
		return err
	}
	if r.DeleteBranch {
		s.rt.hit("retirement-checkout-recorded")
		outcome, detail := s.removeBranch(ctx, r, git, policy, late)
		state = history.RetirementRetired
		if outcome != "done" || detail != "" {
			state = history.RetirementPartial
		}
		if r, err = s.record(ctx, r, "branch", outcome, detail, state); err != nil {
			return err
		}
	}
	s.report(r)
	return nil
}

func (s *workspaceSweep) removeBranch(ctx context.Context, r history.CheckoutRetirement, git workspace.Retirement, policy int64, late string) (outcome, detail string) {
	if late != "" {
		return "kept", "the checkout changed during its retirement"
	}
	now, err := s.store.CleanupPolicyFor(ctx, r.Repository)
	switch {
	case ctx.Err() != nil:
		return "kept", "cleanup stopped before the branch was removed"
	case err != nil:
		return "kept", "the cleanup policy could not be read again"
	case !now.Enabled || now.Revision != policy:
		return "kept", "the cleanup policy changed"
	}
	proof := ""
	if r.Evidence == workspace.EvidenceSquash {
		proof = r.Proof
	}
	deleted, detail, err := workspace.RetireBranch(ctx, git, r.Target, proof, s.rt.hit)
	if err != nil {
		detail = strings.TrimPrefix(detail+": "+err.Error(), ": ")
	}
	switch {
	case deleted:
		return "done", detail
	case err != nil:
		return "failed", detail
	}
	return "kept", detail
}

// resume settles a retirement whose process ended.
func (s *workspaceSweep) resume(ctx context.Context, r history.CheckoutRetirement) error {
	record, err := s.store.ManagedCheckoutByID(ctx, r.CheckoutID)
	if err != nil {
		return err
	}
	git, err := gitRetirement(r, record)
	if err != nil {
		return err
	}
	release, err := s.store.TryRetireCheckout(ctx, r.Path)
	if err != nil {
		return err
	}
	defer release()
	return s.settle(ctx, r, git, "")
}

// settle records what an unfinished retirement really did. It completes the
// preservation of a moved checkout but never removes a branch.
func (s *workspaceSweep) settle(ctx context.Context, r history.CheckoutRetirement, git workspace.Retirement, failure string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	moved := slices.ContainsFunc(r.Steps, func(step history.RetirementStep) bool { return step.Name == "checkout" && step.Outcome == "done" })
	place, err := workspace.LocateCheckout(ctx, git)
	if err != nil {
		return err
	}
	switch {
	case place == workspace.PlaceOriginal && !moved:
		if err = workspace.AbandonRetirement(ctx, git); err != nil {
			return err
		}
		outcome := "failed"
		if failure == "" {
			outcome, failure = "kept", "cleanup was interrupted before the checkout was moved"
		}
		if r, err = s.record(ctx, r, "checkout", outcome, failure, history.RetirementAbandoned); err == nil {
			s.report(r)
		}
		return err
	case place != workspace.PlaceRecovered:
		detail := "the checkout is neither usable at its path nor at " + r.Recovery
		if place == workspace.PlaceOriginal {
			detail = "the checkout is back at its original path; restore it to use it again"
		}
		if r, err = s.record(ctx, r, "checkout", "unknown", detail, history.RetirementPartial); err == nil {
			s.report(r)
		}
		return err
	}
	late, err := workspace.FinishRetirement(ctx, git)
	if err != nil {
		return s.unsettled(ctx, r, err.Error())
	}
	state := history.RetirementRetired
	if r.DeleteBranch {
		state = history.RetirementRetiring
	}
	if !moved {
		if r, err = s.record(ctx, r, "checkout", "done", late, state); err != nil {
			return err
		}
	}
	if r.DeleteBranch {
		return s.leaveBranch(ctx, r)
	}
	s.report(r)
	return nil
}

func (s *workspaceSweep) leaveBranch(ctx context.Context, r history.CheckoutRetirement) error {
	outcome, detail := "kept", "cleanup was interrupted before the branch was removed"
	commit, err := workspace.LocalBranch(ctx, r.Repository, r.Branch)
	if err != nil {
		return err
	}
	if commit == "" {
		outcome, detail = "unknown", "the branch is gone; cleanup was interrupted before it recorded a removal"
	}
	if r, err = s.record(ctx, r, "branch", outcome, detail, history.RetirementPartial); err == nil {
		s.report(r)
	}
	return err
}

// unsettled leaves the retirement open for the next sweep and records the
// same problem once.
func (s *workspaceSweep) unsettled(ctx context.Context, r history.CheckoutRetirement, detail string) error {
	if n := len(r.Steps); n == 0 || r.Steps[n-1].Outcome != "failed" || r.Steps[n-1].Detail != detail {
		if _, err := s.record(ctx, r, "checkout", "failed", detail, history.RetirementRetiring); err != nil {
			return err
		}
	}
	return errors.New(detail)
}

// RestoreWorkspace moves a retired checkout back to its path, which must be
// free, and keeps it from cleanup until it is released. It also ends a
// retirement that cannot be completed.
func (rt *Runtime) RestoreWorkspace(ctx context.Context, retirement string) error {
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	all, err := store.Retirements(ctx, "")
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(r history.CheckoutRetirement) bool { return r.ID == retirement })
	if i < 0 {
		return ErrRetirementNotFound
	}
	release, err := store.TryRetireCheckout(ctx, all[i].Path)
	if errors.Is(err, history.ErrConflict) {
		return ErrCleanupBusy
	}
	if err != nil {
		return err
	}
	defer release()
	r, retired, err := store.RetiredWorkspace(ctx, all[i].Path)
	if err != nil {
		return err
	}
	if !retired || r.ID != retirement {
		return &inference.InputError{Field: "retirement", Message: "only a retired workspace can be restored"}
	}
	record, err := store.ManagedCheckoutByID(ctx, r.CheckoutID)
	if err != nil {
		return err
	}
	git, err := gitRetirement(r, record)
	if err != nil {
		return err
	}
	if err = workspace.RestoreCheckout(ctx, git); err != nil && !errors.Is(err, workspace.ErrNotRetired) {
		return err
	}
	s := workspaceSweep{rt: rt, store: store, now: rt.clock()}
	if _, err = s.record(ctx, r, "restore", "done", "", history.RetirementRestored); err != nil {
		return err
	}
	bounded, cancel := rt.bounded(ctx)
	defer cancel()
	return store.SetCheckoutKept(bounded, r.Repository, r.Path, true)
}
