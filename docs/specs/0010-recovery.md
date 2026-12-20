# 0010 — Recovery of interrupted work

**Status:** Accepted; implemented ([plan](../plans/2026-12-20-continuation-recovery.md)) · **Milestone:** M2.5

Kill Callosum during a durable terminal execution, then reopen it. Each call shows as confirmed, unknown, not started or refused, and a recovered run shows as interrupted or stopped. Continue only on request. Nothing whose effect is unknown runs again automatically. See the [roadmap](../roadmap.md), [evidence](../research/persistence-recovery.md), [local storage](../adr/0008-local-storage.md), [lifecycle](../adr/0006-run-lifecycle.md) and [recovery](../adr/0009-recovery.md).

## Contract

- **Durable facts.** These facts are each committed in one SQLite transaction that updates current state and history together: accepted input (deduplicated by client request ID), a completed assistant reply, an operation intent (tool, argument digest, attempt), its confirmation, accepted cancellation, and the terminal outcome. Wait for the commit with `synchronous=FULL` before acting. Power-loss durability also depends on the filesystem and device honoring sync requests. Managed files are written before any row that references them. Streaming text is not persisted fragment by fragment.
- **Commit failure.** If an intent commit fails, nothing is dispatched and the run fails with a storage reason. If any later commit fails, the run admits no new work and reports affected effects as unknown live. A store that has failed a commit is not written again in that process.
- **Classification on reopen,** derived only from persisted facts:
  - A call settled with an effect other than unknown is **confirmed**, except as below.
  - An intent without a settlement, or a settled unknown effect, means **unknown** ("may already have happened"). Cancellation while a handler runs leaves an unknown effect for any tool.
  - A call in a committed reply with no intent, or settled as cancelled with no effect, is **not started** (`not_started`).
  - A rejected call, or a denied call in a run saved before [trusted agents](../adr/0011-trusted-agents.md), is **refused**.
  - An uncommitted or partial reply is **incomplete** and authorized nothing.
  - A non-terminal run is **stopped** if cancellation was accepted and **interrupted** otherwise. These are distinct from failed.
  - A missing measurement stays unknown, not zero.
- **Liveness.** A run is never classified while its owning process lives. A second concurrent invocation leaves another live run untouched.
- **Recovery is a recorded decision.** It is linked to the run, is idempotent, and is safe to interrupt. Reopening twice gives the same states and creates no new effects. An undecodable record or unsupported run format fails closed for that run with a visible reason; other runs proceed.
- **Continuation is explicit.** Reopening only reports. Callosum never resumes a stopped run. A fresh prompt can continue the conversation in a new execution linked to its previous run. Context includes retained confirmed results or a safe summary, and marks uncertain effects so the agent can verify before retrying. Callosum never re-dispatches an unknown or not-started operation on its own. Workspace changes from confirmed operations remain; recovery does not roll anything back.
- **Ephemeral runs** leave nothing to recover. After a kill, no Callosum run record exists, but workspace changes persist.

## Visible behavior

On the next durable work invocation in the same data directory (not help, inspection or `--ephemeral`), Callosum reports any interrupted or stopped runs it recovered, without the user asking. `history RUN_ID` shows the outcome, derived call states, known workspace changes, reported usage, liveness, previous-run link and any recorded recovery decision. Inspection never records recovery. Each item is correlated through [0003 observability](0003-observability.md) without storing secrets or raw payloads.

## Acceptance cases

Run a real child process in a temporary data directory and workspace, with scripted model responses and a counting tool. Stop it with SIGKILL at named barriers, not with sleeps.

- [x] **Barrier sweep.** Kill at each point below, reopen, and assert the run state, every operation state and the effect count:
  - before input commit: no run
  - after input commit
  - after reply commit, before intent: not started
  - after intent, before dispatch: unknown, zero effects
  - after the effect, before confirmation: unknown, one effect
  - after confirmation: confirmed
  - while stopping: stopped
  - after the terminal outcome: unchanged
- [x] **No repeat.** The barrier sweep continues each case without increasing the effect count. The new run links to its predecessor and gets a summary with derived states. A separate retained-batch test checks the exact confirmed result after interruption.
- [x] **Commit failures.** Internal tests inject intent failures before dispatch. The CLI test holds a real SQLite write lock across confirmation: the effect is unknown live and on reopen, and no further request or tool starts.
- [x] **Idempotent and fail-closed.** Internal tests cover repeated reopening and per-run corrupt records. The CLI reports unsupported run formats without blocking other conversations.
- [x] **Killed recovery.** A real child process is SIGKILLed inside a recovery transaction, before commit. On reopen, only committed decisions exist. The next sweep decides the remaining run, a further reopen changes nothing, and no run fact is rewritten.
- [x] **Intent fault and corrupt JSON (CLI).** With the write lock held after the reply commit, the intent commit fails: the tool never runs, nothing more is sent, and reopening shows it not started. A retained reply with invalid JSON refuses continuation of its conversation, naming the run, while other conversations proceed.
- [x] **Liveness and dedupe.** A concurrent invocation leaves a blocked live owner alone. Resending an accepted request ID creates no second run.
- [x] **Ephemeral.** After a kill, no run record remains and the workspace edit persists.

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

## Decisions and proof

1. **Owner lock.** The process holds the conversation's OS advisory lock for the whole run. The kernel releases it on exit. The sweep skips held locks.
2. **Recorded decision, no replay.** One transaction records the disposition, call-state counts, instance and time once per dead unfinished run. Accepted `Cancel` makes the disposition `stopped`; otherwise it is `interrupted`. Outcomes and operations are not rewritten. Recovery only reports; continuation requires a fresh prompt.
3. **Durable intent and poisoned store.** Record the raw-argument SHA-256 digest and attempt 1 before dispatch. No retry. After a failed write, refuse later writes, including cancellation, finish and recovery, in that store. Report unconfirmed effects as unknown and let the next durable invocation classify the run from persisted facts.
4. **Request ID.** `--request-id` defaults to a random ID and is unique per store. A resend with the same target and prompt reports the original run without dispatch (exit 0 if completed, 1 otherwise). Different input under the same ID is rejected.
5. **Fail closed per run.** Report an unsupported run format or undecodable record without preventing recovery of other runs. Refuse continuation of the affected conversation before accepting a new run.

Proof: [CLI barriers, no replay, liveness, confirmation failure, dedupe and ephemeral kill](../../cmd/callosum/recovery_test.go), [CLI intent fault and corrupt JSON](../../cmd/callosum/faults_test.go), [crash inspection and cancellation after an edit](../../cmd/callosum/work_test.go), [history recovery, a killed recovery sweep, poisoning, corruption and cancellation](../../internal/history/recovery_test.go), [inference reply recording and markers](../../internal/inference/continuation_test.go), [intent fault ordering](../../internal/inference/durable_test.go).
