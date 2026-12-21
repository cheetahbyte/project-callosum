# Assistant check-ins (#11, #18, #19)

[Spec 0037](../specs/0037-assistant-check-ins.md). Base 8f52fd2 combines runtime scheduling seams and paired computers. Keep the two slices independent.

1. Runtime worker owns internal/runtime, cmd/callosum/assistant* and tests. Add a bounded foreground trigger using Runtime.Trigger and the injected clock. Test progress, deadlines, cancellation, ended responsibilities and deduplication before adding the thin CLI. Run targeted Go tests, race and lint.
2. Desktop worker owns apps/desktop only. Use existing typed assistant work links to navigate to a result, not a new message or execution. Test checkout identity, unaccepted work and opening the saved conversation. Swift build and test. No dependency on scheduling: ordinary triggers produce the same records.
3. Integration owns scripts, docs and merges. Exercise the built command offline with a scripted provider and fresh store. Reconcile #11 collision fix before integration. Run full Go checks and desktop e2e; record remaining gaps.
