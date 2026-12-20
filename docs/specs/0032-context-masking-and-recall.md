# 0032 — Automatic context masking and recall

**Status:** Accepted; implemented · **Milestone:** M6 · Everyday use (P0 "Resume without losing the evidence or hitting a dead end")

A coding conversation with a few large tool results fills the continuation cap of [0009](0009-context-resume.md) quickly: four 64 KiB results are the whole default budget. Today the next `resume ID "msg"` is refused and the user must hand off ([0025](0025-context-headroom-and-handoff.md)), and inside one run nothing bounds the context at all. This spec lets a durable run keep going: when the model context would exceed the cap, Callosum masks older large tool results in the model context and gives the model a `context_recall` tool that reads any masked original back in bounded pages. Evidence: [context management experiment](0011-context-management.md) (compaction costs 74 to 157% more on a warm cache; recall returns the recorded result exactly), [context editing](../research/context-editing.md) (masking with recall is the baseline to keep; cache break-even; an edit is an event at the request-build boundary), [daily parity research](../research/axon-daily-parity.md), Axon `b2a3713` (`docs/configuration.md` Collapsing, `internal/compact/recall.go`, `internal/session/context.go`), [connected history](../adr/0005-connected-work-history.md).

## Contract

### When

- **Only under pressure.** Before each model request of a durable run (new prompt, continuation or handoff, and delegated children), Callosum counts the context as the cap counts it. While it is at most `--max-context-bytes` (default and maximum 262144), nothing changes: the request is byte for byte what it was before this spec, and `context_recall` is not offered. A conversation that never reaches the cap is never touched.
- **One batch.** When the context exceeds the cap, eligible results are masked oldest first until the context is at most three quarters of the cap, or none is left. Masking below the cap, rather than just to it, makes the next mask a later event, so a warm provider cache is invalidated once per batch and not once per request.
- **No extra model request.** Masking is computed by Callosum from sizes alone. No model writes a summary; nothing is compacted, reordered or dropped.

### What

- **Eligible:** the text of a tool result that the model has already been sent, is at least 2048 bytes, and in an earlier turn is a retained, confirmed result. Results of the reply the model has not answered yet (the newest batch) are masked only as described under *Newest batch*.
- **Never masked:** user prompts, steering, handoff records and follow-up snapshots, project guidance, delivered child notices, assistant text, tool calls and their arguments, and the fixed markers for calls that are unknown, not started or refused. Every tool call keeps exactly one result in call order; a masked result is still that call's result, with its error flag.
- **The mask** replaces the result text with one fixed line naming the tool, the original size, safe metadata Callosum already records (changed path, exit code or shell status), whether it was an error, the handle and how to recall it.
- **A mask is an event, not a mutation.** It is recorded with the model request that first sends it, before that request is sent. The stored result, reply and operation rows never change. Once recorded, the result stays masked in every later request and every later run of the conversation, including after a restart or a larger cap, so the sent prefix stays stable.
- **Handle.** The handle is the operation ID of the masked result, as shown by `history RUN_ID`. It never changes.

### Newest batch

- **Never silently over the cap.** If the context still exceeds the cap after the batch above, Callosum masks results of the newest batch in call order until the context is at most the cap (not three quarters). Only payloads are eligible: the output of a call the tool handler ran, at least 2048 bytes. Recalled pages, delegation results, and the markers of refused, not started, cancelled or unknown calls are never masked here. The mask is the same line with a handle; the model reads the original with `context_recall`, which runs nothing again. The mask is recorded with the request like any other.
- **Explicit failure.** If the context still exceeds the cap, the run fails with a limit (`callosum: limit: the next request would carry N bytes of context, over the context limit of L bytes, ...`) before that request is recorded or sent. Operations already recorded stay settled with their results unchanged; nothing is masked or recorded for the unsent request. A recalled page in the newest batch is never masked, because masking it would only invite the same recall again.

### Recall

- `context_recall {"handle": H, "offset"?: N}` returns one page of the original result: a header line `[Callosum recall: handle=H tool=T offset=N bytes=B total_bytes=S next_offset=M]` (or `end=true` on the last page), a newline, then the original bytes from `N`, at most 16384 and cut on a UTF-8 boundary. The pages of a result concatenate to exactly the recorded result.
- **Scope.** A handle resolves only among the results masked in the calling run's own model context. Results of another conversation, of a parent or child run, results that are not masked, and unknown handles are answered with an error and no content. A run without retained payloads has nothing to recall after it ends: its turn is sent as a summary as before.
- **Authority.** The tool reads no workspace state and returns only bytes that the run's context would have carried without masking, so it is offered whenever the context holds a mask, from that request on: beside the workspace tools in an agent run, and alone in a text-only durable run. It never reaches a tool handler. It grants nothing else. A recall is an ordinary tool call: it counts toward the run's call limits, is recorded as an operation and shown as progress.
- **No recursive expansion.** A recalled page is plain text; handles inside it are not expanded. A page can itself be masked later, but gets no handle of its own: its mask names the original handle and offset. Recall never returns a mask.

### Limits that remain

- A continuation whose context still exceeds the cap after everything eligible is masked is refused before acceptance, as in 0009 and 0025, with nothing sent and no mask recorded.
- Inside a run no request exceeds the cap: when even masking the newest batch's payloads cannot make it fit, the run fails before the request (see *Newest batch*).
- Ephemeral runs, side questions and contextual follow-ups are unchanged.

## Progress and failure

- A request that masks prints `context_masked request=ID results=K bytes=B context_bytes=N limit=L headroom=H` on stderr: the results newly masked, the original bytes hidden, and the context after masking. Text and payloads are never shown.
- `resume --context ID` counts masks as sent: each turn line ends `masked=M`, and the first line adds `masked=M masked_bytes=B`. When the earlier turns are at or over the limit it says how many results the next continuation would mask and the headroom after that, or, when masking cannot make room, names the handoff as before.
- `history RUN_ID` shows `masked_by=REQUEST` on the call line of a masked result.
- In the interactive terminal, `context_masked` appears as a notice, `/context [ID]` shows the `resume --context` view of the current conversation (or ID) under the default cap, and `/handoff PROMPT` starts a new conversation from a handoff record of the current one.
- If the mask cannot be recorded the request is not sent and the run stops as for any work history failure. A crash after the record and before the request leaves the mask recorded; the next run sends it.
- Cancelling changes nothing here: a recall in flight returns no workspace effect.

## Acceptance cases

Real child processes, a temporary store and a scripted loopback Soma provider; no live model or timing sleeps.

- [x] **Warm history untouched.** A retained history one byte within its cap is sent with every result in full, the same tools, no mask record and no `context_recall`; in the CLI proof the first two turns print no `context_masked` and no request offers the tool.
- [x] **Shrinking headroom, mask and recall.** Three turns each read a 20 KB file under a 50000-byte cap. `resume --context` shows `headroom=` shrinking after turns 1 and 2. In turn 3 the request that would exceed the cap masks the two older results in one batch, prints `context_masked ... results=2` with the sent `context_bytes=` and `headroom=`, and keeps the newest result and the standing prompt. In a new process the scripted model pages through the first result with `context_recall`; the pages equal the result originally sent. In the runtime tests a 44 KB multi-byte result is read back in three pages cut on rune boundaries, and steering and every call/result pair are still sent.
- [x] **In-run pressure.** Within one run of three 5 KB reads under 8000 bytes, each request masks only results the model has already answered, and the tool appears with the first mask.
- [x] **Resume.** After the store is reopened the recorded mask is sent again and not recorded again; the stored result, operation and reply-call rows are unchanged; `history` shows `masked_by=`; a version 7 store migrates to version 10 without changing data. A run stopped after its masking request was recorded and before it was sent leaves the mask recorded, and the next run sends it and can recall the original.
- [x] **Scope and bounds.** An unknown handle, the handle of another conversation in the same store, an offset inside a rune or at the end, and the operation ID of a recalled page are answered with an error and no content; a page never exceeds 16384 bytes; a recalled page masked later names the original handle and offset. The store refuses a mask of an operation of another conversation, an unknown or unsettled operation, a second mask of one result and a mask without a size, recording neither mask nor request. A run without retention recalls from memory and stores no payload; its turn is later sent as a summary without a mask or the tool.
- [x] **Newest batch over the cap.** Two 12 KB reads in one reply under 20000 bytes: the next request masks the first, unseen result in call order, keeps the second and the steering that arrived with the batch, offers `context_recall` beside the workspace tools, and stays within the cap; the recalled page equals the recorded original and the handler is not called again. Against the real store the mask of the newest batch is recorded, survives a restart and is recalled by a text-only run. Two recalled pages in one reply that cannot fit fail with a limit before the next request, with both recall operations settled and nothing masked.
- [x] **Unknown effects and refusal.** An unknown write keeps its exact marker and error flag beside masked results; a context that cannot fit after masking is refused with the number of results masking would hide, nothing sent and no mask recorded, at the runtime check and in the CLI. A mask record that cannot be saved sends nothing.

## Non-goals

- Compaction, model-written summaries or checkpoints, and any extra model request ([0011](0011-context-management.md)).
- Masking before the cap is reached, a percentage threshold, or a setting to tune or disable masking.
- Agent-directed masking or unmasking; token-based accounting.
- Recalling results of runs that did not retain context after they ended, or anything from another conversation.
- Masking assistant text, prompts or steering to make room.

## Decisions

The user's direction for this gap fixed the consequential choices: automatic, at budget pressure only, no eager compaction of warm history, no extra model call, explicit stable handles, bounded paged retrieval, no recursive expansion, originals immutable. Choices the direction left open:

1. **Pressure is the existing cap.** The byte cap is already Callosum's stand-in for the window, so no second threshold is introduced; the low-water mark of three quarters only batches.
2. **Masks are stored without payloads** in their own table (migration 10, `0010_context_masks.sql`, shared with the jobs and Code Mode migrations; see [0034](0034-storage-integration.md)), keyed by the masked operation and naming the request that first sent the mask. Insertion checks that the operation belongs to the masking run's conversation.
3. **`context_recall` is offered only once a mask exists.** Offering it always would change every tool request of conversations that never need it.
4. **Offered in text-only runs too.** A text-only durable run of a masked conversation would otherwise carry masks it cannot read. Recall reads the conversation's own retained context, not the workspace.
5. **Pages are raw text under a header line,** not JSON, so that a page is exactly the recorded bytes and costs no escaping.
6. **Where it lives.** The policy and the recall operation are in `internal/inference`, mask storage and scoping in `internal/history`, and the headless runtime (`internal/runtime`) records masks with each request, rebuilds earlier turns with them and plans the relief its context view reports. Each is tested there without the command. `cmd/callosum` and the interactive terminal only parse `--max-context-bytes` and print.
7. **A mask is permanent for the conversation.** Raising the cap later does not unmask: the sent prefix stays stable, and the model can recall. There is no unmask operation.

## Limits

- Pressure is measured in bytes against `--max-context-bytes`, not in tokens against the model's window.
- A turn of a run without `--retain-context` has nothing to mask or recall after the run ends.
- Inside a run, a newest batch whose recalled pages, small results or markers alone exceed the cap ends the run with a limit failure; the model cannot shrink a page. A cap below about 17 KB cannot carry one recalled page.
- Recall calls count toward the run's request and call limits.
- There is no setting to disable masking or tune its 2048-byte, three-quarter and 16384-byte constants.
- Assistant text, prompts and steering are never masked, so a conversation made of long text still needs a handoff.

Proof: [headless runtime: masks recorded across runs, recall of the stored original, context view, refusal masking cannot relieve](../../internal/runtime/masking_test.go); [policy, masks, recall pages, in-run pressure, refusal, measuring and planning](../../internal/inference/masking_test.go); [runtime and real store together: restart, recall of the stored original, foreign conversation, stop after the mask record, no retention](../../internal/inference/masking_store_test.go); [mask storage, immutability of originals, scope and migration of a version 7 store](../../internal/history/masks_test.go); [scripted command line: shrinking headroom, `context_masked`, `resume --context`, `history`, recall in a new process](../../cmd/callosum/masking_test.go); [over-limit refusal after masking](../../cmd/callosum/handoff_test.go) (`TestOverLimitResumeIsNotADeadEnd`); [terminal `/context` and `/handoff`](../../cmd/callosum/session_inprocess_test.go) (`TestSessionContextAndHandoff`, and `TestContextAndHandoffInTerminal` in `terminal_test.go`).
