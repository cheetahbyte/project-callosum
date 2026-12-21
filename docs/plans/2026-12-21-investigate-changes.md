# Change-driven investigations (#11, #14, #18, #19)

[Spec 0041](../specs/0041-investigate-changes.md), base f8db3e2. Parallel worktrees, Go runtime first. No migrations or new dependencies. Owners:

- A: Runtime Git watcher, observation and prompt, assistant on-commit CLI including dispatch. Direct tests: unchanged HEAD, concurrent owners, cancellation, ended and busy work. No watch on app startup.
- B: Runtime.FollowUpByName and `assistant ask NAME PROMPT` adapter in new files only; integration owns dispatch via `assistantAsk(args []string, out, errOut io.Writer) int` receiving args after ask. Direct scope and ambiguity tests.
- Brief: headless ReadDecision and read decision routing. Validate exact work attribution and final answer, no extra inference or tool payloads. Test malformed and unavailable results. No changes to assistant.go.
- C: Paired computer edit using existing read revisions, trace outcome through ordinary runtime. Direct loopback, stale revision, containment and disconnect tests. No arbitrary shell dispatch.
- D: Swift only, explicit show/hide decision in inbox using spec wire contract. Prevent stale checkout navigation and preserve drafts. Fixture Swift tests and warnings-as-errors build.
- Proof: scripts/commit-watch-smoke.py uses local-only Git commits and daily-smoke fixture. Assert baseline, next revision, one investigation and saved decision. Integration runs green with combined binary.
- Integration: reconcile combined branches and CLI, verify Go/race/vet/lint/SQLC, Swift and smoke tests; no GUI or external services. Report gaps before merge.
