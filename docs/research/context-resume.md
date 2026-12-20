# Rebuilding model context to continue a conversation

Research note, 2026-12-20. Source review only, no prototype. Question: after Callosum exits, what must it record and reconstruct so that a new prompt in the same conversation reaches the model as a valid, honest request? Builds on [Soma integration](soma.md) and [context editing](context-editing.md); compaction, collapse and recall evidence is not repeated here.

Revisions read:
- **C** = this repository at `9e1d8fb3247f300d13e8ec1646991cbd1e43d41c`.
- **S** = `github.com/cheetahbyte/soma@v0.1.4-0.20261213083854-d96eef20e169`, pinned by C `go.mod`.
- **A** = Axon at `b2a3713e875221a15486abb641046e4283f5a91a` (same revision as [soma.md](soma.md)).

Paths are relative to those revisions.

## Findings

| Concern | Observed in source |
| --- | --- |
| Callosum today | C `cmd/callosum/main.go`: `--ephemeral` is required; nothing is persisted. C `internal/inference/tools.go` (`runTools`): the request snapshot is an in-memory `[]soma.Message` that starts with one user message. A reply and its results are appended only after the **whole** batch is dispatched; `dispatch` returns `nil, false` on stop, so a stopped batch's completed results never enter the snapshot. No `System`, `SessionID` or `Epoch` is set on `soma.Request`. |
| Soma does not repair history | S `pkg/soma/message.go` (`Message`: `Role`, `CallID`, `ToolName`, `IsError`, `Provider`, `API`, `Model`, `StopReason`). S `pkg/provider/chat/messages.go` (`writeMessages`) and `pkg/provider/openai/client.go` turn each message into a provider item in order. They map call IDs across providers but do not add missing results, drop orphan results or reorder them. The client is responsible for role order and call/result pairing. |
| Provider-bound fields | S `pkg/provider/wire/replay.go` (`Replayable`): reasoning and item IDs are sent back only when provider, API and model match and the reply was not `StopAborted` ("an aborted reply may hold an unpaired reasoning item"). Persist `Provider`, `API`, `Model`, `StopReason` and opaque block data unchanged, so Soma can make this decision after a restart. |
| Held conversations | S `pkg/provider/claudecode/plan.go` (`decide`, `newConversation`, `lateResults`, `historyText`): the Claude Code upstream resumes its own session from opaque data on the last matching reply when `Request.Epoch` matches. Otherwise it starts a new session and sends earlier history as `<conversation_history>` text, with tool results clipped to 8,000 bytes. Results after the last reply are sent as text. `Request.Epoch` is documented as "id of the log's latest compaction entry" (S `pkg/soma/provider.go`). Changing the context requires a new epoch, and resuming without a change requires the stored opaque blocks. |
| Axon reconstruction | A `internal/session/log.go`: an append-only JSONL log, replayed at `Open`. `answered` keeps results in call order whatever order they were written in. `answerDangling` adds an `IsError` result with `UnknownOutcomeText` ("Tool outcome unknown: no result was saved. The action may have taken effect. Verify before retrying.") for each call without a result, before the next non-tool message. A `stop` entry separates a user abort from a crash. `KindToolIntent` is saved before a call runs. |
| Axon replay | A `internal/session/log.go` (`keepReplayable`, `Replays`, `MaxToolAttempts = 3`): an interrupted log can rerun calls whose intent was marked replay-safe. Callosum's M2.4 scope excludes this; ADR 0009 allows automatic retry only when it is demonstrably safe. |
| Aborted partial replies | A `internal/agent/agent.go` (`keepAborted`): a cancelled reply is kept only if it has text or complete tool calls. It is marked `StopAborted` and followed by an aborted result for each call. |
| Tests to adapt | A `internal/session/log_test.go`: `TestReplayAnswersDanglingCalls`, `TestReplayDistinguishesMissingOutcomeFromRecordedAbort`, `TestResultsWrittenOutOfOrderKeepCallOrder`, `TestReplayDropsTornLine`, `TestReplayCompactionKeepsPairs`, `TestReplayDanglingCallsAfterCompaction`. Check reuse rights before copying. |

## Implications for Callosum (inference)

1. **Model context is derived, not stored.** Rebuild the snapshot from durable conversation and execution records in recorded order, following [ADR 0005](../adr/0005-connected-work-history.md) and [ADR 0008](../adr/0008-local-storage.md). Do not keep a separate copy of raw requests.
2. **Make the batch boundary durable.** Today's snapshot drops results when a batch stops partway. A durable run must record the assistant reply before dispatch and each result when it is confirmed. Otherwise a reopened conversation either loses confirmed edits from the model's view or pairs nothing.
3. **Pair every call exactly once, in call order.** A call without a confirmed result gets a synthetic error result. It says "cancelled before start" only when the record proves the call never started. Otherwise it says the outcome is unknown. This synthetic result exists only in model context and does not change the recorded outcome ([ADR 0009](../adr/0009-recovery.md)). Drop duplicate and orphan results before they reach Soma.
4. **Keep provider metadata unchanged.** Store each assistant message's `Provider`, `API`, `Model`, `StopReason` and opaque block bytes. Let Soma's `Replayable` decide what to send back. Do not strip or rewrite them in Callosum.
5. **The new prompt is a new execution.** Continuing does not resume the old one. The old run keeps its terminal outcome, and unknown effects stay unknown and visible.
6. **Ephemeral stays ephemeral.** An ephemeral conversation leaves nothing to continue.

## Gaps

- No Callosum store exists yet (`experiments/sqlite-drivers/` is untracked and unread here). The record shape belongs to the storage spec.
- I did not verify live upstream behavior for a synthetic error result after an aborted reply. Prove it with a controlled endpoint (S `pkg/somatest/model`) before an opt-in live check.
- The Claude Code held-session path (opaque resume vs. text replay) was read, not exercised.
