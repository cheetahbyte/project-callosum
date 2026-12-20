# 0009 — Continue a conversation

**Status:** Accepted; implemented ([plan](../plans/2026-12-20-continuation-recovery.md)) · **Milestone:** M2.4

After Callosum exits, a user can send a new prompt to an earlier durable conversation. The new execution sees the earlier exchanges, including how earlier work ended, and nothing from earlier work runs again. Evidence: [context resume research](../research/context-resume.md), [connected history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), [recovery](../adr/0009-recovery.md), [agent execution](0002-agent-execution.md).

## Contract

- **Explicit target.** Continuing names an existing durable conversation. An unknown, ephemeral or unreadable conversation fails before any model request, with a reason and no new execution. Picking "the latest" conversation is a client convenience, not part of this contract.
- **New execution.** The prompt starts a new execution linked to the conversation. Earlier executions keep their recorded terminal outcomes; continuing does not change them, resume them or mark them succeeded.
- **Context reconstruction.** The runtime rebuilds every earlier turn in order. A completed text-only turn stays `user, assistant`; a non-completed turn gets a Callosum ending note. Retained exchanges include replies, tool calls and paired results. Other exchanges use the answer, if present, and a labeled summary of calls, if any. The same retention rules apply after a restart. If a confirmed result was intentionally omitted, identify it as confirmed with payload unavailable, not an unknown effect. Never re-run a tool just to rebuild context. No raw request store is needed.
- **Role and tool integrity.** Every tool call in the snapshot gets exactly one result, in call order, before the next user message. Match results within the originating assistant reply, not by a globally unique model call ID. Two replies may reuse the same ID. A call without a confirmed result gets a model-only error result:
  - **cancelled** when the record shows it never started;
  - **rejected** when it was refused before dispatch;
  - **unknown** otherwise, stating that the action may have taken effect and must be verified.

  Orphan or duplicate results never reach the provider.
- **Provider metadata.** Keep provider, API, model and stop reason. Use only provider continuation data explicitly approved for retention; never persist opaque request envelopes by default. Retained aborted text stays marked aborted; calls from an aborted reply are never included. Summary mode uses the ending note instead.
- **No replay.** Reconstruction never dispatches a tool, retries an inference request or repeats an earlier prompt. The model may choose to call a tool again in the new execution. That call is a new operation, subject to current argument validation and limits.
- **Limits apply to the rebuilt context.** `--max-context-bytes` caps the bytes sent as text, arguments and results, including the new prompt (1–262144, default 262144). Refuse oversized context before accepting the new run or sending a request. No silent truncation or compaction. Since [0032](0032-context-masking-and-recall.md), older large tool results are first masked, visibly and with a recall handle, and only a context that still does not fit is refused.

## Progress and failure

Before the first request, the terminal shows the conversation being continued and any earlier operation whose effect is unknown. Progress, stop and failure then follow [0002](0002-agent-execution.md) for the new execution. A failure while rebuilding (corrupt or partial record) names the conversation and phase. It does not start a request and does not edit or delete the stored history. Cancelling during reconstruction leaves no new request and no new effects.

## Acceptance cases

Use a controlled Soma endpoint, scripted replies, a disposable workspace and a temporary store. Do not use a live model or timing sleeps.

- [x] **Text-only continuation.** From a new process, send the saved prompt and final answer followed by the new prompt. Listing and inspection send zero requests.
- [x] **Clean retained continuation.** After a read and an edit, a new process sends the earlier reply, calls and paired results in order, matching the original exchange. The barrier sweep checks that a new run links to its predecessor.
- [x] **Stopped mid-batch.** The new request gets a confirmed result, an unknown marker and a cancelled marker in call order. Earlier calls do not run again.
- [x] **Crash between dispatch and confirmation.** The CLI reports the unknown effect before dispatch, sends an unknown marker in the summary, and never repeats the effect. Retained unknown-result pairing is covered by inference tests.
- [x] **Aborted reply (inference).** Keep partial retained text marked aborted; incomplete calls are neither dispatched nor reconstructed.
- [x] **Stopped streaming reply (CLI).** Interrupting after streamed text leaves an aborted reply without calls; a new process sends the partial text marked aborted with the ending note, and the incomplete call never runs.
- [x] **Integrity guard (history and inference).** Out-of-order, duplicate and orphan operations pair in call order without rewriting rows. Inference sends one result per retained call.
- [x] **Refusals.** Unknown IDs, incompatible model or run format, and oversized context fail before dispatch; malformed records and messages are tested internally.
- [x] **No record to continue.** Continuing an ephemeral run's ID, or a conversation in a physically truncated store, fails before any request, names the target, accepts no run and leaves the store bytes unchanged.

## Non-goals

- Resuming or replaying an interrupted execution, retrying unconfirmed calls, or automatically continuing without a new prompt.
- Compaction and checkpoints ([0011](0011-context-management.md)). Masking with recall under pressure is [0032](0032-context-masking-and-recall.md). An explicit handoff to a new conversation is [0025](0025-context-headroom-and-handoff.md).
- Branching from earlier points, choosing which conversation to continue from a list, multi-client continuation, and switching models within a conversation.
- Retention or deletion policy, and reading Axon or other prior session formats.

## Decisions and proof

1. **Retention is per run.** `--retain-context` commits reply text, call names and raw arguments with the request settlement, and the exact result sent to the model with the operation settlement. Payloads stay transcript-side. Without retention, a summary uses safe metadata and never invents calls.
2. **Fresh prompt.** A follow-up links to the previous run (`follows=`). It is a new agent run with all local tools ([trusted agents](../adr/0011-trusted-agents.md); until then only an explicit tool flag granted tools for the new run). It records no grant and restores nothing from earlier runs. Recovery never dispatches anything.
3. **Binding and cap.** Match workspace, endpoint, upstream and model. Check the rebuilt context inside acceptance; refuse malformed or oversized context without inserting a run or sending a request.
4. **Ordered reconstruction.** Match operations within each originating reply and send one result per retained call. Unknown effects may have taken effect; verify before retrying. Not-started, refused and confirmed-without-payload calls get their own markers when needed. Aborted replies authorize no calls.

Proof: [text-only CLI](../../cmd/callosum/continuation_test.go), [CLI stopped stream, ephemeral and truncated targets, corrupt records](../../cmd/callosum/faults_test.go), [CLI follow-ups, links, agent-run continuations and refusals](../../cmd/callosum/recovery_test.go), [continuations as agent runs through the runtime directly](../../internal/runtime/workspace_test.go), [inspection flag rejection](../../cmd/callosum/work_test.go), [history retention and pairing](../../internal/history/recovery_test.go), [inference message order, markers, malformed history and byte limits](../../internal/inference/continuation_test.go).
