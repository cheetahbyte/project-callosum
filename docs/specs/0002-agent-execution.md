# 0002 — Agent execution

**Status:** Proposed · **Milestone:** M1

Give the standalone CLI one instruction in a local workspace. Watch one agent inspect a failing test, edit a file and run the test again. Stop a separate execution and see which operations completed, which did not start, and which effects are uncertain. See the [roadmap](../roadmap.md) and [sibling evidence](../research/execution.md).

## Contract

- One invocation starts one execution with one responsible agent, one owning runtime, one local computer and one workspace. Bind the input, selected model and offered tools for this execution. Assign the run ID and establish cancellation before preparation that can block. No second prompt, steering or queued follow-up in M1.
- The runtime, not the terminal or provider, owns the loop. It uses [0001 model inference](0001-model-inference.md) for each request and its streaming, cancellation, failure and usage semantics. The runtime supplies a request snapshot: instructions, offered tools and the ordered exchanges so far in this execution. Provider-specific formats stay behind the inference boundary. Follow-up requests include the completed assistant reply and its matching tool results; model context does not replace conversation or work history. Apply 0001’s no-replay rule per logical request; the execution adds no inference retries or provider fallback.
- Stream text as provisional progress. Only a completed, structurally valid assistant reply with a finish outcome that permits tool use authorizes *considering* its calls. Never dispatch a call from a delta, cancelled stream, truncated reply or malformed call batch (including missing or ambiguous call IDs). A normal completed reply with no calls ends the execution; it does not certify that the user’s objective was met. Empty or incomplete output is not success.
- Resolve and execute calls serially in reply order. Each has a runtime operation ID linked to the request and its model call ID. Use [0004 local tools](0004-local-tools.md) for schema, resource binding and point-of-action authority. Unknown tools, invalid arguments, denials and known tool failures return one bounded, attributable result per call; the model can correct course on the next request. Authority never comes from model text or tool output. No automatic tool retry or tool batch replay. If an effect is unknown, stop the loop rather than asking the model to continue as if the action failed cleanly.
- Enforce finite elapsed-time, model-request and tool-call limits; recheck before admitting work. A result cap bounds bytes entering model context and marks truncation. An exhausted limit or oversized context ends the run with a reason, not a dropped exchange or silent compaction. If no follow-up request can be admitted, do not start a batch whose results could not be used. Limits do not turn an already complete final reply into failure.

## Progress, stop and failure

Expose preparing, waiting for the model, running a tool, stopping and terminal outcomes through [0003 observability](0003-observability.md). Show the active operation and known changes, with usage as reported (unknown is not zero). The [terminal](0005-terminal.md) interrupt explicitly cancels the run; losing an observer does not itself cancel work while the runtime lives. The owning runtime orders acceptance of cancellation, action admission and terminal completion. If cancellation wins, admit no new requests or tool operations, signal in-flight work, and remain **stopping** until the runtime-owned work settles. A provider abort reaching 0001’s settlement bound does not confirm that upstream work or charges stopped. Later or duplicate stops do not rewrite a terminal outcome. Mark partial text as incomplete; retain confirmed operations and identify skipped calls as not started. Report **stopped** separately from any unknown effects; cancellation is not rollback.

An unrecovered inference, protocol, limit or runtime failure ends the execution with its failing phase, safe reason and confirmed outcomes. For default durable work, record intent before consequential dispatch and confirmation afterward. If intent cannot be saved, do not dispatch; if dispatch was possible and confirmation is missing, report the effect as **unknown**, including on next inspection after an unexpected runtime exit. No automatic resume or replay in M1. Explicit ephemeral work has the same live facts, but leaves no Callosum-persisted conversation or execution history; it cannot be inspected after exit. See [ownership](../adr/0003-execution-ownership.md), [lifecycle](../adr/0006-run-lifecycle.md) and [recovery](../adr/0009-recovery.md).

## Acceptance cases

Use scripted model responses, a disposable workspace and controllable barriers, without live model access or timing sleeps.

- [ ] **Round trip.** Script read, edit and test calls, then a final answer. Assert the edit and passing test on disk, that each next request receives the preceding ID-paired results in order, and that progress and results share one run ID. A direct answer makes one request and no tool operations.
- [ ] **Rejected vs. incomplete.** Return an unknown tool, invalid arguments and a denied valid call; assert paired errors and zero effects, then let the model recover. Separately drop or truncate a stream after it proposes a valid mutating call; assert no dispatch and an incomplete, unsuccessful reply. Duplicate call IDs likewise dispatch nothing.
- [ ] **Stop boundaries.** Stop during preparation (zero requests), during streaming (no proposed call runs), and while the first tool of a batch is blocked (stopping is visible; no later tool or model request starts). Exercise stop racing final completion; exactly one terminal outcome wins. Confirmed edits remain visible.
- [ ] **Limits and uncertain effects.** Drive repeated calls into configured small limits; assert a visible limit failure and no extra dispatch. Fail a durable intent write (zero effects), then separately lose confirmation after a counted mutation; reopen and assert unknown for that operation, earlier confirmations intact and no repeat. Ephemeral success and failure leave no retained run record or diagnostic payloads.

## Non-goals

Conversation reopening and automatic continuation, multi-client interaction, parallel calls, remote computers, delegation, scheduling, Code Mode, interactive planning or supervision, context checkpoints/recall, sandboxing native commands, and prior-tool compatibility.

## Open questions

1. **Which Soma upstream/model combination should M1 support for tools?** Recommend starting with one that can accept a self-contained request through the tool round trip. A text-stream success in 0001 does not prove that the same upstream can return a call ID and consume its paired result on the next request. Verify that exchange before committing to an upstream that requires held conversation state.
2. **Do we need a per-reply call cap as well as a run-wide one?** Recommend a lower per-reply cap, rejecting an oversized batch before any call rather than running a prefix. A 40-call reply could otherwise consume the whole run even if a targeted read would suffice. Use the M1 demo to choose the initial cap and test whether a model-visible correction is more useful than stopping.
