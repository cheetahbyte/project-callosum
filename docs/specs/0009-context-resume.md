# 0009 — Continue a conversation

**Status:** Accepted for completed text exchanges; tool reconstruction proposed · **Milestone:** M2.4

After Callosum exits, a user can send a new prompt to an earlier durable conversation. The new execution sees the earlier exchanges, including how earlier work ended, and nothing from earlier work runs again. Evidence: [context resume research](../research/context-resume.md), [connected history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), [recovery](../adr/0009-recovery.md), [agent execution](0002-agent-execution.md).

## First text-only slice

Send only completed prompt/answer pairs and the new user prompt. Incomplete exchanges remain inspectable but are not model input. Cap that text at 256 KiB pending model-specific budgeting. Refuse rather than truncate.

## Contract

- **Explicit target.** Continuing names an existing durable conversation. An unknown, ephemeral or unreadable conversation fails before any model request, with a reason and no new execution. Picking "the latest" conversation is a client convenience, not part of this contract.
- **New execution.** The prompt starts a new execution linked to the conversation. Earlier executions keep their recorded terminal outcomes; continuing does not change them, resume them or mark them succeeded.
- **Context reconstruction.** The runtime rebuilds the request snapshot from durable records in recorded order: user prompts, assistant replies and their tool results. After a restart the same retention rules apply as for an in-process continuation. If a confirmed result was intentionally omitted, identify it as confirmed with payload unavailable, not an unknown effect. Never re-run a tool just to rebuild context. No raw request store is needed.
- **Role and tool integrity.** Every tool call in the snapshot gets exactly one result, in call order, before the next user message. Match results within the originating assistant reply, not by a globally unique model call ID. Two replies may reuse the same ID. A call without a confirmed result gets a model-only error result:
  - **cancelled** when the record shows it never started;
  - **rejected** when it was refused before dispatch;
  - **unknown** otherwise, stating that the action may have taken effect and must be verified.

  Orphan or duplicate results never reach the provider.
- **Provider metadata.** Keep provider, API, model and stop reason. Use only provider continuation data explicitly approved for retention; never persist opaque request envelopes by default. An aborted partial reply is included only if it has text or complete calls, and stays marked aborted.
- **No replay.** Reconstruction never dispatches a tool, retries an inference request or repeats an earlier prompt. The model may choose to call a tool again in the new execution. That call is a new operation, subject to current authority.
- **Limits apply to the rebuilt context.** If the rebuilt context exceeds the model's admitted size, the execution ends with a visible limit reason before any request is sent. No silent truncation, summarization or compaction.

## Progress and failure

Before the first request, the terminal shows the conversation being continued and any earlier operation whose effect is unknown. Progress, stop and failure then follow [0002](0002-agent-execution.md) for the new execution. A failure while rebuilding (corrupt or partial record) names the conversation and phase. It does not start a request and does not edit or delete the stored history. Cancelling during reconstruction leaves no new request and no new effects.

## Acceptance cases

Use a controlled Soma endpoint, scripted replies, a disposable workspace and a temporary store. Do not use a live model or timing sleeps.

- [ ] **First proof without tools.** Save a distinctive user message and final answer, exit, then continue with a new prompt from another process. A controlled provider receives exactly those two messages followed by the new prompt. Listing or inspecting history makes zero requests.
- [ ] **Clean continue.** Finish a durable run with a read and an edit, restart the process, then continue with a new prompt. Assert that the first request contains the earlier prompt, reply, calls and paired results in order, followed by the new prompt, and that it matches a no-restart baseline. Assert that it has a new execution ID linked to the conversation.
- [ ] **Stopped mid-batch.** Stop while the second call of a three-call batch is blocked. Continue the conversation. Assert that the first call's confirmed result is present, the second is **unknown**, the third is **cancelled**, all three are in call order, and no tool runs before the model replies.
- [ ] **Crash between dispatch and confirmation.** Kill the process after a mutating call is dispatched but before it is confirmed. Continue the conversation. Assert that the call is paired with **unknown**, the terminal reports it before the request, the old run's outcome still shows it as unknown, and no earlier effect is automatically retried. A model request alone cannot authorize a retry.
- [ ] **Aborted reply.** Stop while the model is streaming text, and separately while it streams a call that is not complete. Assert that the text-only partial reply is kept and marked aborted, and that an incomplete call is neither dispatched nor sent as a call.
- [ ] **Integrity guard.** Seed records containing results written out of order, a duplicate result and an orphan result. Assert that the request has one result per call, in call order, and that the stored records are unchanged.
- [ ] **Refusals.** Try to continue an unknown ID, an ephemeral run and a truncated store. Each fails with a reason, zero requests and no new execution. Try one whose rebuilt context exceeds a small configured limit, and assert a limit failure before dispatch.

## Non-goals

- Resuming or replaying an interrupted execution, retrying unconfirmed calls, or automatically continuing without a new prompt.
- Compaction, checkpoints, collapse or recall ([0011](0011-context-management.md)).
- Branching from earlier points, choosing which conversation to continue from a list, multi-client continuation, and switching models within a conversation.
- Retention or deletion policy, and reading Axon or other prior session formats.

## Decisions and follow-up

1. **Tool payloads?** Retain relevant original results separately under explicit context retention controls. Keep the operational history free of raw payloads and never log secrets. When exact replay needs omitted arguments, represent the whole exchange as a labeled summary, not an invented tool call. Apply exact pairing tests to retained exchanges only.
2. **Same model only?** Continue on the recorded endpoint, upstream and model. Keep canonical messages independent of that binding; switching is deferred. Example: an aborted OpenAI reply continued on Claude Code becomes a text replay with its reasoning dropped, which is harder to test and explain.
3. **Wording of the model-only result.** Recommend Axon's tested message ("may have taken effect, verify before retrying") for **unknown**, and short fixed texts for the other cases. This needs one controlled check that the selected upstream accepts an error result for an aborted reply.
