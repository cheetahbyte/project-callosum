package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/workspace"
)

type (
	// WorkspaceCleanupView previews which checkouts of the workspace's
	// repository hold finished work (spec 0091). Blockers apply to every
	// checkout. Retirements are newest first.
	WorkspaceCleanupView struct {
		Version     int                       `json:"version"`
		Policy      WorkspaceCleanupPolicy    `json:"policy"`
		Target      WorkspaceCleanupTarget    `json:"target"`
		Blockers    []WorkspaceCleanupBlocker `json:"blockers"`
		Checkouts   []WorkspaceCleanupItem    `json:"checkouts"`
		Retirements []WorkspaceRetirement     `json:"retirements"`
	}
	// WorkspaceCleanupTarget is the integration branch of the enabled policy,
	// else the detected one. It is empty when no single branch qualifies.
	WorkspaceCleanupTarget struct {
		Branch string `json:"branch"`
		Commit string `json:"commit"`
	}
	// WorkspaceCleanupItem is one registered checkout. Branch is empty when
	// detached. Activity is "idle", "in_use" or "unknown" and covers recorded
	// Callosum work; the "last_check" blocker reports what only a sweep sees,
	// such as an open terminal. Ownership is "managed" while the checkout is
	// provably the one the runtime created, else "unknown". RetireAt is set
	// once a sweep started the grace period.
	WorkspaceCleanupItem struct {
		Path          string                    `json:"path"`
		Branch        string                    `json:"branch"`
		Tip           string                    `json:"tip"`
		Primary       bool                      `json:"primary"`
		Activity      string                    `json:"activity"`
		Ownership     string                    `json:"ownership"`
		Eligible      bool                      `json:"eligible"`
		Kept          bool                      `json:"kept"`
		EligibleSince *time.Time                `json:"eligible_since,omitempty"`
		RetireAt      *time.Time                `json:"retire_at,omitempty"`
		Merge         WorkspaceCleanupMerge     `json:"merge"`
		Blockers      []WorkspaceCleanupBlocker `json:"blockers"`
		Threads       []ThreadItem              `json:"threads"`
	}
	// WorkspaceCleanupMerge is "merged", "unmerged" or "unknown", with
	// "ancestry" or "squash" evidence when merged.
	WorkspaceCleanupMerge struct {
		State    string `json:"state"`
		Evidence string `json:"evidence"`
		Commit   string `json:"commit"`
	}
	// WorkspaceCleanupBlocker is a stable code and a readable reason.
	WorkspaceCleanupBlocker struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
)

// ReadWorkspaceCleanup inspects the checkouts of the workspace's repository.
// It changes nothing and contacts no model or provider: a squash merge shows
// as merged only while the proof of the last sweep still fits.
func (rt *Runtime) ReadWorkspaceCleanup(ctx context.Context) (WorkspaceCleanupView, error) {
	store, dir, err := rt.openHistory(ctx)
	if err != nil {
		return WorkspaceCleanupView{}, err
	}
	defer func() { _ = store.Close() }()
	repository, err := cleanupRepository(ctx, store, dir)
	if err != nil {
		return WorkspaceCleanupView{}, err
	}
	policy, err := store.CleanupPolicyFor(ctx, repository)
	if err != nil {
		return WorkspaceCleanupView{}, err
	}
	report, err := workspace.InspectCleanupWith(ctx, repository, cleanupOptions(policy, nil))
	if err != nil {
		return WorkspaceCleanupView{}, err
	}
	records, err := store.ManagedCheckouts(ctx, repository)
	if err != nil {
		return WorkspaceCleanupView{}, err
	}
	retirements, err := store.Retirements(ctx, repository)
	if err != nil {
		return WorkspaceCleanupView{}, err
	}
	view := WorkspaceCleanupView{
		Version: ReadVersion, Policy: policyView(policy),
		Target:      WorkspaceCleanupTarget{Branch: report.Target.Branch, Commit: report.Target.Commit},
		Blockers:    []WorkspaceCleanupBlocker{},
		Checkouts:   make([]WorkspaceCleanupItem, 0, len(report.Checkouts)),
		Retirements: make([]WorkspaceRetirement, 0, len(retirements)),
	}
	if !policy.Enabled {
		view.Blockers = append(view.Blockers, WorkspaceCleanupBlocker{Code: "policy_off", Detail: "automatic cleanup is off for this project"})
	}
	for _, c := range report.Checkouts {
		item, err := cleanupItem(ctx, store, policy, c, recordOf(records, c.Path))
		if err != nil {
			return WorkspaceCleanupView{}, err
		}
		view.Checkouts = append(view.Checkouts, item)
	}
	for _, r := range retirements {
		view.Retirements = append(view.Retirements, retirementView(r))
	}
	return view, nil
}

func cleanupOptions(p history.CleanupPolicy, lookup workspace.SquashLookup) workspace.CleanupOptions {
	if !p.Enabled {
		return workspace.CleanupOptions{}
	}
	return workspace.CleanupOptions{Target: p.Target, Repository: p.GitHubRepository, Lookup: lookup}
}

func recordOf(records []history.ManagedCheckout, path string) *history.ManagedCheckout {
	if i := slices.IndexFunc(records, func(c history.ManagedCheckout) bool { return c.Path == path }); i >= 0 {
		return &records[i]
	}
	return nil
}

func cleanupItem(ctx context.Context, store *history.Store, policy history.CleanupPolicy, c workspace.CleanupCheckout, record *history.ManagedCheckout) (WorkspaceCleanupItem, error) {
	if record != nil && policy.Enabled && policy.GitHub {
		c = withSavedProof(c, record.EligibleKey)
	}
	state, err := assessCheckout(ctx, store, policy, c, record)
	if err != nil {
		return WorkspaceCleanupItem{}, err
	}
	item := WorkspaceCleanupItem{
		Path: c.Path, Branch: c.Branch, Tip: c.Tip, Primary: c.Primary, Ownership: "unknown",
		Merge:    WorkspaceCleanupMerge{State: c.Merge.State, Evidence: c.Merge.Evidence, Commit: c.Merge.Commit},
		Blockers: state.blockers, Activity: state.activity, Threads: []ThreadItem{},
	}
	if state.managed {
		item.Ownership = "managed"
	}
	if record != nil {
		item.Kept = record.Kept
		switch {
		case !policy.Enabled || state.key == "":
		case record.EligibleKey == state.key:
			since := record.EligibleSince.UTC()
			at := since.Add(policy.Grace)
			item.EligibleSince, item.RetireAt = &since, &at
		case record.Reason != "":
			item.Blockers = append(item.Blockers, WorkspaceCleanupBlocker{Code: "last_check", Detail: record.Reason})
		}
	}
	item.Eligible = policy.Enabled && len(item.Blockers) == 0
	rows, err := store.ListThreadPrompts(ctx, c.Path)
	if err != nil {
		return item, err
	}
	for _, row := range rows {
		item.Threads = append(item.Threads, threadItem(row, c.Path))
	}
	slices.SortFunc(item.Threads, func(a, b ThreadItem) int {
		return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(a.ID, b.ID))
	})
	return item, nil
}

// eligibility is every fact a countdown depends on. A change restarts it.
type eligibility struct {
	Policy   int64  `json:"policy"`
	Tip      string `json:"tip"`
	Evidence string `json:"evidence"`
	Proof    string `json:"proof"`
	Git      string `json:"git"`
	Work     string `json:"work"`
}

func withSavedProof(c workspace.CleanupCheckout, key string) workspace.CleanupCheckout {
	var saved eligibility
	if key == "" || json.Unmarshal([]byte(key), &saved) != nil || saved.Evidence != workspace.EvidenceSquash || saved.Tip != c.Tip {
		return c
	}
	var rest []workspace.CleanupBlocker
	for _, b := range c.Blockers {
		if !awaitsSquashProof(b) {
			rest = append(rest, b)
		}
	}
	if len(rest) == len(c.Blockers) {
		return c
	}
	c.Blockers, c.Merge = rest, workspace.CleanupMerge{State: workspace.MergeProven, Evidence: saved.Evidence, Commit: saved.Proof}
	return c
}

func awaitsSquashProof(b workspace.CleanupBlocker) bool {
	return b.Code == workspace.BlockNotMerged || b.Code == workspace.BlockSquashUnproven
}

type checkoutState struct {
	blockers []WorkspaceCleanupBlocker
	managed  bool
	activity string
	key      string // set only without blockers
}

// assessCheckout combines what Git shows about a checkout with its creation
// record and its recorded work.
func assessCheckout(ctx context.Context, store *history.Store, policy history.CleanupPolicy, c workspace.CleanupCheckout, record *history.ManagedCheckout) (checkoutState, error) {
	state := checkoutState{blockers: []WorkspaceCleanupBlocker{}}
	block := func(code, detail string) {
		state.blockers = append(state.blockers, WorkspaceCleanupBlocker{Code: code, Detail: detail})
	}
	if record == nil {
		block("ownership_unknown", "no record proves that Callosum created this checkout and branch together")
	} else {
		var created workspace.Creation
		err := json.Unmarshal([]byte(record.Creation), &created)
		if err == nil {
			err = workspace.VerifyCreation(ctx, c.Path, created)
		}
		switch {
		case ctx.Err() != nil:
			return state, ctx.Err()
		case err != nil:
			block("ownership_unknown", err.Error())
		case c.Branch != "" && c.Branch != record.Branch:
			block("ownership_unknown", "the checkout is no longer on "+record.Branch+", the branch created with it")
		default:
			state.managed = true
		}
		if record.Kept {
			block("kept", "kept until you release it")
		}
	}
	for _, b := range c.Blockers {
		block(b.Code, b.Detail)
	}
	pending, err := store.PendingWork(ctx, c.Path)
	if err != nil {
		return state, err
	}
	if state.activity, err = cleanupActivity(ctx, store, c.Path, pending); err != nil {
		return state, err
	}
	switch state.activity {
	case "in_use":
		block("in_use", "a Callosum run or background job is active here")
	case "unknown":
		block("activity_unknown", pending)
	}
	if len(state.blockers) > 0 {
		return state, nil
	}
	facts := eligibility{Policy: policy.Revision, Tip: c.Tip, Evidence: c.Merge.Evidence, Proof: c.Merge.Commit}
	if facts.Git, err = workspace.Fingerprint(ctx, c.Path); err != nil {
		if ctx.Err() != nil {
			return state, ctx.Err()
		}
		block(workspace.BlockInspection, "the Git history of the checkout could not be read")
		return state, nil
	}
	if facts.Work, err = store.WorkspaceRevision(ctx, c.Path); err != nil {
		return state, err
	}
	key, err := json.Marshal(facts)
	state.key = string(key)
	return state, err
}

// cleanupActivity tells live work from the pending work the store reports.
func cleanupActivity(ctx context.Context, store *history.Store, root, pending string) (string, error) {
	if pending == "" {
		return "idle", nil
	}
	runs, _, err := store.Timeline(ctx, root, TimelineLimit)
	if err != nil {
		return "", err
	}
	jobs, err := store.Jobs(ctx, root)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(runs, func(r history.TimelineRun) bool { return r.Live }) ||
		slices.ContainsFunc(jobs, func(j history.JobRecord) bool { return j.Live }) {
		return "in_use", nil
	}
	return "unknown", nil
}
