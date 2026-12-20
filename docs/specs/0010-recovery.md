# 0010 — Recovery of interrupted work

**Status:** Proposed · **Milestone:** M2.5

Kill Callosum during a durable terminal execution, then reopen it. Each operation shows as confirmed, unknown or not started, and the run shows as interrupted or stopped. Continue only on request. Nothing whose effect is unknown runs again automatically. See the [roadmap](../roadmap.md), [evidence](../research/persistence-recovery.md), [local storage](../adr/0008-local-storage.md), [lifecycle](../adr/0006-run-lifecycle.md) and [recovery](../adr/0009-recovery.md).

## Contract

- **Durable facts.** These facts are each committed in one SQLite transaction that updates current state and history together: accepted input (deduplicated by client request ID), a completed assistant reply, an operation intent (tool, argument digest, attempt), its confirmation, accepted cancellation, and the terminal outcome. Wait for the commit with `synchronous=FULL` before acting. Power-loss durability also depends on the filesystem and device honoring sync requests. Managed files are written before any row that references them. Streaming text is not persisted fragment by fragment.
- **Commit failure.** If an intent commit fails, nothing is dispatched and the run fails with a storage reason. If any later commit fails, the run admits no new work and reports affected effects as unknown live. A store that has failed a commit is not written again in that process.
- **Classification on reopen,** derived only from persisted facts:
  - A confirmation means **confirmed**.
  - An intent without a confirmation means **unknown** ("may already have happened").
  - A call in a committed reply that has no intent means **not started**.
  - An uncommitted or partial reply is **incomplete** and authorized nothing.
  - A non-terminal run is **stopped** if cancellation was accepted and **interrupted** otherwise. These are distinct from failed.
  - A missing measurement stays unknown, not zero.
- **Liveness.** A run is never classified while its owning process lives. A second concurrent invocation leaves another live run untouched.
- **Recovery is a recorded decision.** It is linked to the run, is idempotent, and is safe to interrupt. Reopening twice gives the same states and creates no new effects. An undecodable record or unknown schema version fails closed for that run with a visible reason. It is never skipped.
- **Continuation is explicit.** Reopening only reports. Callosum never resumes a stopped run. The user can continue an interrupted run as a new execution in the same conversation, linked to the interrupted one. Its model context includes confirmed results and an explicit unknown marker for each uncertain operation, so the agent verifies before retrying. Callosum never re-dispatches an unknown or not-started operation on its own. Workspace changes from confirmed operations remain; recovery does not roll anything back.
- **Ephemeral runs** leave nothing to recover. After a kill, no Callosum run record exists, but workspace changes persist.

## Visible behavior

On the next durable work invocation in the same data directory (not help, inspection or `--ephemeral`), Callosum reports any interrupted or stopped runs it recovered, without the user asking. Inspecting a run shows its outcome, each operation's state with its ID and tool, known workspace changes, usage as reported, and the recovery decision. Each item is correlated through [0003 observability](0003-observability.md) without storing secrets or raw payloads.

## Acceptance cases

Run a real child process in a temporary data directory and workspace, with scripted model responses and a counting tool. Stop it with SIGKILL at named barriers, not with sleeps.

- [ ] **Barrier sweep.** Kill at each point below, reopen, and assert the run state, every operation state and the effect count:
  - before input commit: no run
  - after input commit
  - after reply commit, before intent: not started
  - after intent, before dispatch: unknown, zero effects
  - after the effect, before confirmation: unknown, one effect
  - after confirmation: confirmed
  - while stopping: stopped
  - after the terminal outcome: unchanged
- [ ] **No repeat.** Continue each interrupted case. Assert that the counting tool's total does not grow from unknown operations, that the first request of the new execution carries the unknown markers and confirmed results, and that the two executions are linked.
- [ ] **Commit failures.** Inject a failed intent commit (zero effects, storage failure). Separately, inject a failed confirmation commit after an effect: it is reported unknown live and on reopen, and no further request or tool starts.
- [ ] **Idempotent and fail-closed.** Reopen twice and get identical results. Kill during recovery, then reopen. Corrupt one record, or write a newer schema version, and get a visible failure for that run only.
- [ ] **Liveness and dedupe.** A second invocation while the first run is blocked does not mark it interrupted. Resending an accepted request ID creates no second run.
- [ ] **Ephemeral.** Kill an ephemeral run: no run record is retained, and the workspace edit remains.

## Non-goals

- automatic resume or replay of any operation, including read-only ones
- provider reconciliation or idempotency keys
- scheduled-work policy
- daemon or multi-client recovery
- remote computers
- workspace restore or rollback
- backups
- importing Axon or Crumble data
- persisting stream fragments

## Recovery choices

1. **How does Callosum detect that an owner is still alive?** Use an OS advisory lock held for the run by the owning process. The kernel releases it on any exit, including SIGKILL. Storing a PID with a heartbeat risks PID reuse, and a timeout can misclassify a run that is blocked on a long test.
2. **Should reopening offer to continue an interrupted run, or only report it?** Recommend reporting plus an explicit continue command in this slice. A prompt is a terminal UX choice that can follow.
