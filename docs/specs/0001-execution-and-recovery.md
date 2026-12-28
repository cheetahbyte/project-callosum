# 0001 — Execution, live control and recovery

Model inference, agent loop, observability, budgets, delegation, side questions, steering, live sessions, user questions, session authority, recovery, and proof of finished work.

## Contents

- [Model inference (0001)](#model-inference-0001)
- [Agent execution (0002)](#agent-execution-0002)
- [Observability (0003)](#observability-0003)
- [Recovery (0010)](#recovery-0010)
- [Side questions (0012)](#side-questions-0012)
- [Follow-ups and steering (0013)](#follow-ups-and-steering-0013)
- [Delegation (0014)](#delegation-0014)
- [Run budgets and long checks (0026)](#run-budgets-and-long-checks-0026)
- [Interactive questions (0082)](#interactive-questions-0082)
- [Session authority (0084)](#session-authority-0084)
- [Proof for finished work (0090)](#proof-for-finished-work-0090)
- [Live sessions (0093)](#live-sessions-0093)

---

## Model inference (0001)

**Status:** Accepted · **Milestone:** M1

See the [first M1 slice](../roadmap.md#first-m1-slice) and [M0 Soma research](../research/soma.md).

### Observable behavior

- From a standalone terminal, a user explicitly starts an ephemeral run with one text prompt and an explicitly configured Soma endpoint, upstream and model. The same operation is callable through the headless runtime without a terminal. No workspace or conversation is required. (Since [trusted agents](../adr/0011-trusted-agents.md), the CLI's ephemeral prompt is an agent run in the current directory, its workspace; see [0005](0005-terminal.md#one-shot-terminal-command-0005).)
- The owning runtime reports that the user initiated the run, which model was selected, and whether it is requesting, waiting for Soma to return from a restart, streaming, or stopping. Text appears in order as it arrives, before completion. Keepalives, reasoning and tool payloads are not answer text.
- Each started run has one terminal outcome: completed, incomplete (output limit), cancelled or failed. Completion requires a valid final response with no provider error. The terminal result does not print streamed text a second time. Text already shown remains visible for the invocation and is marked partial on non-success. Report a usable final text response even if the provider sent no text deltas.
- Local observations correlate the run and model request with elapsed time, time from request start to first visible text (unknown if none), finish reason when supplied, and reported input, output and cache-read/write counts. Missing usage is unknown, not zero. If presenting cache share, use Soma's denominator; no input means unknown. Do not present zero cost as proof of a free request.

### Constraints

- One prompt, one logical inference request, at most one dispatch to an upstream. Only the Soma client's confirmed pre-dispatch retries are allowed; no Callosum retry, fallback or replay. The request has a finite deadline. Explicit cancellation stops new visible deltas and asks Soma to abort, with bounded settlement; cancellation does not guarantee no upstream work or charge.
- The runtime uses a provider-neutral streaming boundary; the adapter owns Soma credentials, transport and any discovery. Use an already provisioned credential, never a command-line secret. Require HTTPS except for loopback development/tests; do not follow redirects with credentials.
- Ephemeral mode writes no Callosum conversation, run history or persistent per-run diagnostics. Do not put credentials, raw prompts or raw provider payloads in diagnostics. Ephemeral mode does not imply remote non-retention. No Callosum daemon, database or monitoring service is required.

### Failure cases

- Reject empty input, missing configuration or an invalid endpoint before dispatch. Invalid credentials, unknown upstream/model or incompatible protocol get a safe diagnostic indicating what to check.
- Distinguish rate limits/quota, context overflow, service/transport failure, timeout and user cancellation. A quiet, malformed or prematurely closed stream is not success; after possible dispatch flag upstream outcome and unreported usage as unknown. Do not silently continue after a tool call or present a provider error as a finished answer.
- Cancellation accepted before submission sends no inference request. In flight, report stopping until settlement or the abort bound; retain any reported usage even if cancelled. A later prompt is a fresh run, not recovery of the previous stream.

### Acceptance tests

Use a loopback Soma fixture and scripted upstream; synchronize on observed events, not sleeps. No live model or real credential.

1. Gate completion until the observer receives the first text fragment. Verify ordered text, one terminal success, no duplicated output, and one upstream call. Check correlated timings and usage, including a reported zero cache count; repeat without usage and without text deltas.
2. Exercise invalid config, rejected auth, incompatible protocol and unknown model. Verify actionable diagnostics, no unauthorized upstream call, and no fake credential in output or diagnostics even if echoed in an error or redirected. Check that the ephemeral run leaves no Callosum history or trace on disk.
3. Cancel before dispatch and after a fragment. Verify no dispatch in the first case; in the second, observe stopping, upstream abort, retained partial text and reported usage, and one cancelled outcome. Repeat with no abort reply and verify bounded settlement and unknown usage.
4. Simulate an explicit drain then readiness: observe waiting, recovery and one upstream dispatch. Simulate an ambiguous gateway response, malformed stream and EOF after text: no replay, one failed outcome, partial text remains partial. Exercise timeout, quota/context rejection and output-limit completion; a subsequent fresh invocation succeeds.

### Non-goals

Tools or agent loops, multi-turn history, durable runs or crash recovery, interactive login or model browsing, cache control, billing reconciliation, and remote client protocols.

### Configuration

Start with `SOMA_TOKEN` in the process environment and explicit `SOMA_URL`, `SOMA_UPSTREAM` and `SOMA_MODEL`. Default to a five-minute deadline; `--timeout` accepts a positive Go duration. See the [implementation plan](../plans/2026-12-20-first-stream.md).

---

## Agent execution (0002)

**Status:** Proposed · **Milestone:** M1

Give the standalone CLI one instruction in a local workspace. Watch one agent inspect a failing test, edit a file and run the test again. Stop a separate execution and see which operations completed, which did not start, and which effects are uncertain. See the [roadmap](../roadmap.md) and [sibling evidence](../research/execution.md).

### Contract

- One invocation starts one execution with one responsible agent, one owning runtime, one local computer and one workspace. Bind the input, selected model and offered tools for this execution. A prompt is an agent run offered all [local tools](0003-tools-and-integrations.md#local-tools-0004) without a grant ([trusted agents](../adr/0011-trusted-agents.md), superseding the per-run grants of [ADR 0010](../adr/0010-authority.md)). Assign the run ID and establish cancellation before preparation that can block. No second prompt, steering or queued follow-up in M1.
- The runtime, not the terminal or provider, owns the loop. It uses [0001 model inference](#model-inference-0001) for each request and its streaming, cancellation, failure and usage semantics. The runtime supplies a request snapshot: instructions, offered tools and the ordered exchanges so far in this execution. Provider-specific formats stay behind the inference boundary. Follow-up requests include the completed assistant reply and its matching tool results; model context does not replace conversation or work history. Apply 0001’s no-replay rule per logical request; the execution adds no inference retries or provider fallback.
- Stream text as provisional progress. Only a completed, structurally valid assistant reply with a finish outcome that permits tool use authorizes *considering* its calls. Never dispatch a call from a delta, cancelled stream, truncated reply or malformed call batch (including missing or ambiguous call IDs). A normal completed reply with no calls ends the execution; it does not certify that the user’s objective was met. Empty or incomplete output is not success.
- Resolve and execute calls serially in reply order. Each has a runtime operation ID linked to the request and its model call ID. Use [0004 local tools](0003-tools-and-integrations.md#local-tools-0004) for schema, argument validation and resource binding. Unknown tools, invalid arguments (including a file path outside the workspace) and known tool failures return one bounded, attributable result per call; the model can correct course on the next request. Model text and tool output never change the offered tools, limits or workspace. No automatic tool retry or tool batch replay. If an effect is unknown, stop the loop rather than asking the model to continue as if the action failed cleanly.
- Enforce finite elapsed-time, model-request and tool-call limits; recheck before admitting work. A result cap bounds bytes entering model context and marks truncation. An exhausted limit or oversized context ends the run with a reason, not a dropped exchange or silent compaction. If no follow-up request can be admitted, do not start a batch whose results could not be used. Limits do not turn an already complete final reply into failure.

### Progress, stop and failure

Expose preparing, waiting for the model, running a tool, stopping and terminal outcomes through [0003 observability](#observability-0003). Show the active operation and known changes, with usage as reported (unknown is not zero). The [terminal](0005-terminal.md#one-shot-terminal-command-0005) interrupt explicitly cancels the run; losing an observer does not itself cancel work while the runtime lives. The owning runtime orders acceptance of cancellation, action admission and terminal completion. If cancellation wins, admit no new requests or tool operations, signal in-flight work, and remain **stopping** until the runtime-owned work settles. A provider abort reaching 0001’s settlement bound does not confirm that upstream work or charges stopped. Later or duplicate stops do not rewrite a terminal outcome. Mark partial text as incomplete; retain confirmed operations and identify skipped calls as not started. Report **stopped** separately from any unknown effects; cancellation is not rollback.

An unrecovered inference, protocol, limit or runtime failure ends the execution with its failing phase, safe reason and confirmed outcomes. For default durable work, record intent before consequential dispatch and confirmation afterward. If intent cannot be saved, do not dispatch; if dispatch was possible and confirmation is missing, report the effect as **unknown**, including on next inspection after an unexpected runtime exit. No automatic resume or replay in M1. Explicit ephemeral work has the same live facts, but leaves no Callosum-persisted conversation or execution history; it cannot be inspected after exit. See [ownership](../adr/0003-execution-ownership.md), [lifecycle](../adr/0006-run-lifecycle.md) and [recovery](../adr/0009-recovery.md).

### Acceptance cases

Use scripted model responses, a disposable workspace and controllable barriers, without live model access or timing sleeps.

- [ ] **Round trip.** Script read, edit and test calls, then a final answer. Assert the edit and passing test on disk, that each next request receives the preceding ID-paired results in order, and that progress and results share one run ID. A direct answer makes one request and no tool operations.
- [ ] **Rejected vs. incomplete.** Return an unknown tool, invalid arguments and a file path that leaves the workspace; assert paired errors and zero effects, then let the model recover. Separately drop or truncate a stream after it proposes a valid mutating call; assert no dispatch and an incomplete, unsuccessful reply. Duplicate call IDs likewise dispatch nothing.
- [ ] **Stop boundaries.** Stop during preparation (zero requests), during streaming (no proposed call runs), and while the first tool of a batch is blocked (stopping is visible; no later tool or model request starts). Exercise stop racing final completion; exactly one terminal outcome wins. Confirmed edits remain visible.
- [ ] **Limits and uncertain effects.** Drive repeated calls into configured small limits; assert a visible limit failure and no extra dispatch. Fail a durable intent write (zero effects), then separately lose confirmation after a counted mutation; reopen and assert unknown for that operation, earlier confirmations intact and no repeat. Ephemeral success and failure leave no retained run record or diagnostic payloads.

### Non-goals

Conversation reopening and automatic continuation, multi-client interaction, parallel calls, remote computers, delegation, scheduling, Code Mode, interactive planning or supervision, context checkpoints/recall, sandboxing native commands, and prior-tool compatibility.

### Open questions

1. **Which Soma upstream/model combination should M1 support for tools?** Recommend starting with one that can accept a self-contained request through the tool round trip. A text-stream success in 0001 does not prove that the same upstream can return a call ID and consume its paired result on the next request. Verify that exchange before committing to an upstream that requires held conversation state.
2. **Do we need a per-reply call cap as well as a run-wide one?** Recommend a lower per-reply cap, rejecting an oversized batch before any call rather than running a prefix. A 40-call reply could otherwise consume the whole run even if a targeted read would suffice. Use the M1 demo to choose the initial cap and test whether a model-visible correction is more useful than stopping.

---

## Observability (0003)

**Status:** Proposed · **Milestone:** M1

From the first model request, including an execution that never reaches a tool, a user can tell what started the run, what is happening or blocking it, what changed and what remains uncertain. This works in the standalone terminal without a daemon, an external database or a monitoring service. See the [product commitments](../architecture.md#observability), [M1 roadmap](../roadmap.md#first-m1-slice) and [sibling research](../research/observability.md).

### Acceptance criteria

- [ ] **Correlated trace.** Before first dispatch, the runtime assigns a run ID and records the initiating kind and safe instruction reference (when available). A local terminal user can follow progress before the first token and inspect the outcome by ID. Once retention lands, the same inspection works after restart for durable runs. An ordered record links the trigger, run state, individual model request attempts, tool dispatch decisions and operations, and reported results or effects. Each attempt has its own ID and a link to the run and its initiating operation where applicable. When delegation or recovery are exercised, record the parent/child run link or recovery disposition respectively. The trace works without parsing the transcript. A disconnected client does not report a stopped run; on reconnect it shows authoritative state.
- [ ] **Privacy and retention.** Default diagnostics use allowlisted metadata and bounded, safe error codes/summaries; no raw prompts, responses, tool arguments/results, headers, credentials or provider error bodies in traces or routine logs. Only authorized clients may inspect the same local diagnostic data, and nothing is exported by default. Durable runs retain meaningful outcomes, not streaming fragments; diagnostic retention is separate from durable work history. Ephemeral runs show live progress but leave no Callosum-persisted conversation or execution history, including in diagnostic logs, caches or managed files, on success or failure. This does not undo external effects or govern provider retention.
- [ ] **Measurements.** Per model attempt, show dispatch-to-end latency and dispatch-to-first-output-token latency (not connection, metadata or empty chunks). If no token arrived, TTFT is unavailable. Show provider/model and provider-reported input/output/cache usage, by category when available. Preserve explicit zero; label missing values and partial aggregates; count each attempt's reported usage only once. Report context selection changes, when present, as a reason and before/after counts in the same unit, without copying content. Record elapsed time for tool operations and recovery attempts when exercised. Name units and distinguish estimates from provider-reported counts.
- [ ] **Failure and recovery.** Distinguish active, waiting (with reason), stopping, stopped, failed and successful work; record a safe failure category and whether it was retried, needs input or is terminal. After accepted cancellation, no new actions start. When consequential actions are supported, persist intent before dispatch and confirmation afterward for durable runs. On losing confirmation, show an unknown effect separately from the run outcome. Where restart recovery is supported, show the recovered facts and disposition; do not silently replay an uncertain effect or resume cancelled work. If the diagnostic record is incomplete, say so rather than showing a complete-looking trace or a zero total.
- [ ] **Deterministic evidence.** With a scripted provider and temporary data directory, assert first-request progress, same-ID outcome inspection (including after reopening when retained), present/zero/missing usage, failure before the first token, and distinct retry and cancellation outcomes. Inject sentinel secrets into inputs and error text and check diagnostics; run ephemeral success and failure and verify there is no retained trace or history. For supported consequential actions and restart recovery, interrupt after dispatch but before confirmation; reopening must show the unknown effect and the fake target must receive no duplicate action.

### Scope

The first streaming slice needs live progress and an inspectable outcome, not a database: exercise success, failure and cancellation against a controlled endpoint. Add retained outcomes to the installation store when durable runs land. Conversation reopening and restart recovery belong to M2; reconnect and delegation criteria apply when those paths land. The runtime remains the source of truth. No dashboard, exporter, collector, distributed tracing protocol, token-by-token persistence, analytics backend or fixed performance budgets in M1. Establish baselines before setting budgets.

Related decisions: [connected work history](../adr/0005-connected-work-history.md), [run lifecycle](../adr/0006-run-lifecycle.md), [local storage](../adr/0008-local-storage.md), [recovery](../adr/0009-recovery.md) and [trusted agents](../adr/0011-trusted-agents.md), which superseded [authority](../adr/0010-authority.md).

---

## Recovery (0010)

**Status:** Accepted; implemented ([plan](../plans/2026-12-20-continuation-recovery.md)) · **Milestone:** M2.5

Kill Callosum during a durable terminal execution, then reopen it. Each call shows as confirmed, unknown, not started or refused, and a recovered run shows as interrupted or stopped. Continue only on request. Nothing whose effect is unknown runs again automatically. See the [roadmap](../roadmap.md), [evidence](../research/persistence-recovery.md), [local storage](../adr/0008-local-storage.md), [lifecycle](../adr/0006-run-lifecycle.md) and [recovery](../adr/0009-recovery.md).

### Contract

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

### Visible behavior

On the next durable work invocation in the same data directory (not help, inspection or `--ephemeral`), Callosum reports any interrupted or stopped runs it recovered, without the user asking. `history RUN_ID` shows the outcome, derived call states, known workspace changes, reported usage, liveness, previous-run link and any recorded recovery decision. Inspection never records recovery. Each item is correlated through [0003 observability](#observability-0003) without storing secrets or raw payloads.

### Acceptance cases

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

### Non-goals

- automatic resume or replay of any operation, including read-only ones
- provider reconciliation or idempotency keys
- scheduled-work policy
- daemon or multi-client recovery
- remote computers
- workspace restore or rollback
- backups
- importing Axon or Crumble data
- persisting stream fragments

### Decisions and proof

1. **Owner lock.** The process holds the conversation's OS advisory lock for the whole run. The kernel releases it on exit. The sweep skips held locks.
2. **Recorded decision, no replay.** One transaction records the disposition, call-state counts, instance and time once per dead unfinished run. Accepted `Cancel` makes the disposition `stopped`; otherwise it is `interrupted`. Outcomes and operations are not rewritten. Recovery only reports; continuation requires a fresh prompt.
3. **Durable intent and poisoned store.** Record the raw-argument SHA-256 digest and attempt 1 before dispatch. No retry. After a failed write, refuse later writes, including cancellation, finish and recovery, in that store. Report unconfirmed effects as unknown and let the next durable invocation classify the run from persisted facts.
4. **Request ID.** `--request-id` defaults to a random ID and is unique per store. A resend with the same target and prompt reports the original run without dispatch (exit 0 if completed, 1 otherwise). Different input under the same ID is rejected.
5. **Fail closed per run.** Report an unsupported run format or undecodable record without preventing recovery of other runs. Refuse continuation of the affected conversation before accepting a new run.

Proof: [CLI barriers, no replay, liveness, confirmation failure, dedupe and ephemeral kill](../../cmd/callosum/recovery_test.go), [CLI intent fault and corrupt JSON](../../cmd/callosum/faults_test.go), [crash inspection and cancellation after an edit](../../cmd/callosum/work_test.go), [history recovery, a killed recovery sweep, poisoning, corruption and cancellation](../../internal/history/recovery_test.go), [inference reply recording and markers](../../internal/inference/continuation_test.go), [intent fault ordering](../../internal/inference/durable_test.go).

---

## Side questions (0012)

**Status:** Accepted; implemented · **Milestone:** M3.1

While a durable execution is working, ask its agent a separate text-only question from another terminal and get the answer right away. The primary execution keeps running: it does not wait, see the question or change. See the [roadmap](../roadmap.md), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [recovery](#recovery-0010).

### Contract

```sh
callosum [--request-id ID] [--timeout 30m] ask RUN_ID "question"
```

- **Target.** `RUN_ID` (or a unique prefix of at least four characters) names a durable run that is live: unfinished, without a recovery decision, and with its owning process holding the conversation lock. The asker must be in the run's workspace and use the same Soma endpoint, upstream and model. Otherwise nothing is accepted or sent.
- **Separate execution.** The answer is its own tracked run in a new conversation with the same workspace and model binding. Its work history records the primary's agent ID (the same responsible agent) and `side_of=RUN_ID`. It has its own run ID, request records, usage, cancellation, outcome and recovery.
- **Separate context.** The model receives only the question. The primary's transcript, tool results and context are not sent, and the question and answer never enter the primary's conversation or its later continuations.
- **Text-only.** A side question is not an agent run, so it offers no tools, whatever the primary can use. This is not a permission: agents are trusted ([ADR 0011](../adr/0011-trusted-agents.md), superseding the grant `none` of [ADR 0010](../adr/0010-authority.md)). It records no grant. `ask` rejects `--retain-context`, `--max-context-bytes` and `--ephemeral`; the removed grant flags are usage errors.
- **Non-interference.** Acceptance probes the primary's lock without waiting for it and only writes short SQLite transactions. The primary's run, requests, operations and outcome are unaffected by asking, answering, cancelling or killing the side run.
- **Idempotency.** `--request-id` deduplicates a resend of the same question for the same run, even after the primary finished: the original side run is reported, nothing is sent, and the exit status follows its outcome (0 if completed, else 1). The same ID with a different question, target or command is rejected.
- **Recovery and cancellation.** A durable `ask` first reports recovered dead runs, like any durable prompt. Interrupting `ask` cancels only the side run (exit 130). A killed `ask` is recovered later as interrupted. A dead primary is never treated as active.

### Visible behavior

The answer streams to stdout. stderr shows `conversation=... run=...`, then `side_of=RUN_ID`, then the usual run report. A refusal names the reason and ends with `nothing was sent` (exit 1; usage errors exit 2). `history SIDE_RUN` shows `side_of=` and the shared `agent=`; other runs show `side_of=none`. The side conversation appears in `resume` and can be continued explicitly like any conversation; that continuation is not linked to the primary.

### Acceptance cases

Run real child processes with a loopback provider. Synchronize with gates on provider requests, not sleeps.

- [x] **Concurrent answer.** While the primary (an agent run started without flags) is blocked inside a model request, `ask` completes with exit 0. The side request contains only the question and no tools. Then the primary is released and completes with its own answer; its request never contains the question.
- [x] **Isolation in history.** The side run is in another conversation, shares the primary's agent ID, records `side_of` and no grant, and the primary's transcript excludes the question.
- [ ] **Refusals send nothing.** A finished run, an unknown run, another workspace, a different model, a request ID already used by another command, the removed grant flags, and context, retention or ephemeral flags are refused before any request.
- [x] **Dedupe.** Resending an accepted `ask` request ID after the primary finished reports the original side run without a request.
- [x] **Cancellation.** Interrupting a blocked `ask` stops only the side run (`cancelled`, exit 130); the primary then completes.

### Non-goals

- answering from the primary's progress or context (inspect progress with `history RUN_ID`)
- steering, redirecting or stopping the primary
- delegation, automatic continuation, or answers injected into the primary
- tools for side questions
- a daemon, IPC to the owning process or multiple clients
- `--ephemeral` side questions

### Decisions

1. **New conversation, not a turn of the primary's.** The primary holds its conversation lock for the whole run, and its continuation context is rebuilt from its conversation. A separate conversation gives independent ownership and keeps the question out of the primary's context without new locking.
2. **Liveness from the owner lock, at acceptance only.** The same non-blocking probe as `history` decides "active", before the side run is accepted and outside its transaction. If the primary finishes in that gap, or is dead while a newer turn holds its conversation lock before recording recovery, the side question is still accepted. Both windows are milliseconds; the only consequence is a side answer linked to a run that has already ended.
3. **Agent identity by copy.** The side run records the primary's agent ID. There is no agent registry yet; this is attribution, not shared memory.
4. **Question only.** A separate context means no primary context. Progress questions are served deterministically by `history`; answering from live progress needs IPC and is deferred.
5. **Run IDs resolve store-wide,** like `history RUN_ID`, then the workspace is checked. A prefix can therefore be ambiguous because of a run in another workspace; use more characters.

These choices were made under the user's instruction to pick the simplest coherent CLI after M2; no open question blocked acceptance.

Proof: [CLI concurrent answer, isolation, dedupe, refusals and cancellation](../../cmd/callosum/ask_test.go) with real child processes and gated loopback requests; [`ask` while the workspace is busy](../../internal/runtime/workspace_test.go) through the runtime directly; [migration of an earlier store](../../internal/history/recovery_test.go).

---

## Follow-ups and steering (0013)

**Status:** Accepted; implemented · **Milestone:** M3.2

While a durable execution is working, send its conversation an ordinary follow-up and get an answer that knows what the work is doing, without changing it. To change the work instead, steer it explicitly: the run takes the correction at its next safe boundary, and a reply based on the old objective cannot complete the revised work. Builds on [side questions](#side-questions-0012); see the [roadmap](../roadmap.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [recovery](#recovery-0010).

### Contract

```sh
callosum [--request-id ID] [--timeout 30m] [--max-context-bytes N] resume CONVERSATION "message"
callosum [--request-id ID] steer RUN_ID "message"
```

#### Contextual follow-up

- **Routing.** `resume CONVERSATION "message"` checks, before acceptance, whether the conversation's latest run is live (unfinished, undecided, owner lock held; the same non-blocking probe as `ask`). If not, it is an ordinary continuation, unchanged. If it is, the message becomes a **contextual follow-up**: never steering, whatever it says.
- **Separate execution.** Like `ask`: a new tracked run in a new conversation with the same workspace, binding and agent, linked by `side_of=RUN_ID` with `side_kind=follow_up` (`ask` records `side_kind=question`). It is not an agent run, so it offers no tools and records no grant; this is not a permission ([ADR 0011](../adr/0011-trusted-agents.md) superseded the grant `none` of [ADR 0010](../adr/0010-authority.md)). `--retain-context` and the budget flags are refused while the conversation is live, before anything is sent, with a hint to drop them or to use `steer`.
- **Snapshot.** In its acceptance transaction the follow-up records a snapshot of the primary as committed at that moment, and the model receives the snapshot, then the message. The snapshot holds: the earlier turns of the primary's conversation (prompts, answers and the safe tool summary that continuations already use), the live run's objective (its prompt), its steering messages with their states, and its progress as metadata only (requests sent, and per operation: tool, decision, outcome, effect, changed path, shell status and exit code, or `in progress`). It never holds tool arguments, tool results, file contents, commands or output, or the live run's reply text, even for a run that retains context. It is capped at 32768 bytes: the oldest earlier turns are dropped first with a fixed omission note, then long texts are cut on a rune boundary with a fixed marker. `--max-context-bytes` bounds snapshot plus message as usual.
- **Non-interference.** The primary's lock is only probed; the follow-up writes short SQLite transactions and never waits for, signals or changes the primary. The message and answer never enter the primary's conversation or its later continuations.
- **Durability.** The snapshot is stored with the follow-up run, so continuing the follow-up conversation later rebuilds the same context. `history` shows `side_kind=follow_up snapshot_bytes=N`.
- **Idempotency, recovery, cancellation** as for `ask`. Resending the request ID after the primary finished reports the original follow-up and sends nothing.

#### Steering

- **Explicit only.** `steer RUN_ID "message"` (or a unique prefix) records a correction for a live run in the current workspace. It contacts no model and does not need Soma settings. The message is at most 16384 bytes.
- **Acceptance** commits one transaction that checks the run has no outcome, no recovery decision and has not closed acceptance; the owner lock is probed without waiting just before. Accepted steering is `pending`. Steering never changes the run's tools, model or limits.
- **Report.** stderr shows `steering=ID run=RUN conversation=C state=pending in_flight=…`, where `in_flight` is `request` (a model request is outstanding), `operation:OP tool=T` (a tool is running and will finish first) or `none`, then that it applies at the run's next safe boundary. Exit 0.
- **Safe boundaries.** The run reads pending steering before every model request and delivers it in acceptance order in that request: each message is appended as a labeled user message (`[Callosum steering ID from the user; it revises the objective of this work]`) after the latest message, or as an extra block when the latest message is already a user message. Recording the request marks exactly those steering messages `delivered` with the request ID in the same transaction, so nothing is delivered twice.
- **Stale replies.** A reply is stale when steering is pending, which means it was accepted after the reply's request was recorded.
  - Tool intent: recording an operation intent fails while steering is pending. That call and the rest of its batch do not start, have no operation record (derived state `not_started`) and are answered to the model with a fixed `not started: the user steered this work before the call started` error. Calls already settled keep their results.
  - Completion: before a final reply completes the run, one transaction either finds pending steering, and the run continues with another request that delivers it, or closes acceptance. After that, `steer` is refused (`the run is finishing`). A final reply is therefore never the outcome of a run with pending steering.
  - Request limits still apply. A run that ends without completing (cancelled, failed, limit, interrupted) leaves its pending steering `undelivered`; nothing replays it later.
- **Visible progress.** The primary's stderr shows `steering=ID delivered request=REQ`, `steering pending: call position=N tool=T not started` and `steering pending: reply superseded before completion`. Text already streamed from a superseded reply stays visible.
- **History.** `history RUN` lists `steering ID seq=N state=delivered|pending|undelivered request=REQ|none` without the text. `resume CONVERSATION` shows `steer [state]: text` in its turn. A later continuation rebuilds delivered steering where it was sent: exactly for a retained run, appended to the prompt for a summarized run. Undelivered steering is shown but never sent.
- **Idempotency.** `--request-id` deduplicates a resent steer for the same run and message, reporting the original steering and its current state (exit 0); the same ID with other input is refused. Request IDs are unique across runs and steering.

### Acceptance cases

Real child processes and a gated, scripted loopback Soma provider; synchronize on provider requests and test barriers, not sleeps.

- [x] **Follow-up during live work.** While a `--retain-context` primary is blocked in request 2 after reading a file containing a secret marker, `resume CONV "q"` exits 0. Its single request offers no tools and contains the objective and `tool=read … outcome=ok`, but neither the marker nor the tool arguments. History shows `side_kind=follow_up` and no grant; the primary then completes and never sees `q`. Retention flags are refused while live, with nothing sent.
- [x] **Stale final reply.** Steering accepted while request 1 is outstanding prevents reply 1 from completing; request 2 contains reply 1 and the steering; reply 2 completes. History shows the steering delivered with request 2.
- [x] **Stale tool reply.** In a run started without flags, steering accepted during request 1 stops reply 1's write from starting: no file, no operation, derived `not_started`, and request 2 carries the fixed result and the steering.
- [x] **During a tool.** Steering accepted while a tool runs reports `in_flight=operation`; the tool finishes and request 2 delivers the steering.
- [x] **Order and dedupe.** Two steers are delivered in order in one request; resending one reports it without a second record; reusing its ID for another message is refused.
- [ ] **Limits unchanged.** After steering is delivered, the run offers the same tools and keeps the same request and call limits.
- [x] **Refusals.** Unknown, finished, killed, other-workspace and finishing runs are refused with nothing recorded.
- [x] **Cancellation and recovery.** Steering pending when the primary is cancelled stays `undelivered`; a later resume shows it and does not send it.
- [x] **Continuation.** Resuming a steered, completed conversation sends the delivered steering in place.
- [ ] **Text-only primary.** A side run (`ask`), which has no tools, can be steered the same way.
- [x] **Migration.** An earlier store opens and keeps its runs.

### Non-goals

- interpreting ordinary messages as corrections, stops or progress questions
- steering a finished, recovered or remote run, or changing tools, model or limits by steering
- interrupting an in-flight request or tool to apply steering sooner
- live reply text or tool payloads in snapshots
- delegation (M3.3), a daemon or IPC to the owning process

### Decisions

1. **Follow-ups are side runs with a snapshot.** Reuses M3.1's ownership and isolation; the only addition is a bounded, payload-free snapshot read from committed rows, so the follow-up never needs the primary's lock or memory.
2. **Explicit steering command.** An ordinary message during work is answered, not obeyed. Corrections are unambiguous only when explicitly targeted at a run.
3. **SQLite as the only channel.** The primary consults the store at boundaries it already records (request intent, operation intent, completion). Immediate transactions serialize steering acceptance against delivery, tool intent and completion without IPC.
4. **Snapshot excludes live reply text.** Unretained runs never store it, and retained text can quote file contents; metadata is enough to say what the work is doing.
5. **Liveness from the owner lock at acceptance only,** with the same millisecond windows as decision 2 of spec 0012. Steering accepted for a run that dies in that window ends `undelivered`.

Chosen under the user's instruction to implement M3.2 end to end with explicit steering; no open question blocked acceptance.

Implementation notes (choices the contract left open):

- After all earlier turns are dropped, an oversized snapshot is cut once at its end, on a rune boundary, with the fixed marker. Earlier turns in a snapshot also list their steering with its state.
- A continuation of a retained run sends steering exactly where it was delivered. Calls that steering kept from starting are sent again with the existing not-started marker (`cancelled: this call never started`), not the live fixed text.
- The text of a superseded reply stays part of the run's answer text, as tool-use reply text already does. A summarized continuation therefore sends both replies as the answer.
- `steer` takes only `--request-id`; any other flag, including `--timeout`, is a usage error. Side runs (`ask`, follow-ups) are durable runs and can be steered too. `ask` now reports `side_of=RUN side_kind=question` on one line. A text-only run that sends more than one request reports `requests=N`.
- Steering is marked delivered when its request's record commits. A cancellation between that commit and dispatch leaves it delivered with a `not_dispatched` request.

Proof: [CLI follow-up during live work, stale final reply with retained continuation, stale tool reply, steering during a tool, order and dedupe, tools unchanged by steering, refusals, cancellation and summarized continuation](../../cmd/callosum/steer_test.go), using real child processes, gated loopback requests and a FIFO barrier; [follow-up refusals and steering delivery through the runtime directly](../../internal/runtime/lifecycle_test.go); [store serialization of steering with requests, tool intents and completion, refusals, undelivered steering, snapshot content and cap, and migration of a version 4 store](../../internal/history/steering_test.go); [rebuilding snapshots and steering](../../internal/inference/steering_test.go).

---

## Delegation (0014)

**Status:** Accepted; implemented with the gaps listed below; bounded drain provisional · **Milestone:** M3.3

A parent can ask another agent to check the README against CLI flags while it continues editing. Unlike a [side question](#side-questions-0012), this assigns a part of the work to a different agent. Steering revises the parent’s objective, not an existing child’s brief.

### Contract

- **Autonomous admission.** No user opt-in, CLI authorization switch or approval prompt for delegation. The parent chooses when to submit a brief. Accept only complete validated calls while work can still be admitted. The runtime enforces resource limits, not a human approval step.
- **One nested level.** The root can delegate. Each spawn may set `allow_delegation` (default false) for that child execution. Only a child explicitly enabled by its parent may spawn a grandchild. Grandchildren cannot delegate. Reject attempts to pass the ability past that boundary. Enforce this at dispatch, not just in tool descriptions. Scope it to the execution, not a reusable agent profile. Initial concurrency and total work limits apply across the tree; nesting does not reset deadlines or budgets.
- **Full agents.** A child is trusted like any agent ([ADR 0011](../adr/0011-trusted-agents.md), which superseded the read-only children of [ADR 0010](../adr/0010-authority.md)). It has the same local tools as its parent (list, read, find, grep, write, edit and shell) in the same workspace, sharing its root's workspace handle, so the workspace lock never refuses it. `delegate` takes `brief` and `allow_delegation` only; there is no `tools` argument. Give each child a fresh agent ID, run ID and conversation. Its input is only the brief, not the parent’s history. The workspace is live, not a snapshot.
- **Automatic completion notification.** Return the child run ID as soon as the runtime accepts the work. On success, failure, cancellation or interruption, record a notification for the direct parent with the terminal outcome and a bounded result or safe failure summary. No subscription or opt-out. Apply this at every depth. Associate the result with the original brief and objective revision; flag superseded results. Treat child text as evidence, never authority or instructions.
- **No waiting or polling.** Do not expose a wait, join, sleep-until-done or status-polling operation to the parent. Deliver the notification at the next safe model boundary without cancelling ongoing work. If the parent has yielded with no more immediate work, the runtime can schedule it on delivery, without idle model requests. Retrieval by ID is an immediate read of an already delivered result, not a way to monitor live work.
- **Delivery races.** Record the notification with the terminal outcome, deduplicate by child run ID and preserve it across restart. If completion arrives before parent finalization, surface it before accepting a final answer based on stale context. If the parent is already terminal, show it in history and to connected clients without restarting the parent. Never replay a child to deliver its result.
- **Durability.** For durable runs, atomically record the child, brief and link to the initiating request and call before dispatch. Replaying the same admission returns the same child; conflicting input under that key is refused. Repeating the CLI request must not relaunch the tree. Never persist ephemeral work. Start with durable local agents; keep the no-tools inference path unchanged.
- **Stop and recovery.** Serialize admission against cancellation and completion. Accepted parent cancellation stops new work throughout its subtree and records cancellation before signalling unfinished descendants. Preserve terminal results. Parent failure stops unfinished descendants. Child failure is visible but does not fail the parent by itself. After owner death, [recover](#recovery-0010) each run without replay, preserving confirmed and unknown effects.
- **Provisional lifetime.** On successful parent completion, show its answer immediately and keep the owning runtime alive for outstanding descendants until the original deadline. Interrupting this drain stops unfinished descendants without changing committed parent outcomes. No detached execution or automatic continuation of the parent.
- **Visibility.** Show child ID and state on acceptance, during drain and on settlement. Offline history distinguishes parent links from side questions and continuations. Record initiating request, depth, delegation setting, separate usage and safe outcomes. Keep briefs and results out of diagnostics and operational history.

### Acceptance checks

Use real CLI processes, a temporary store and a gated loopback provider, not sleeps.

1. Without an approval, start a check. Gate the child, advance the parent and verify no wait or polling tool is offered. Release the child and observe one automatic result in the parent’s next context, with no lookup or repeat dispatch. Verify an idle parent makes zero model requests until notified. Repeat for failure, cancellation, interruption and nested delegation. Reject unrelated result IDs and flag superseded results.
   - Race delivery against the parent’s final answer and restart after recording a child outcome. Verify no lost or duplicate notification, no replay and no reactivation of a terminal parent.
2. Exercise omitted, false and true delegation settings. Only true permits the child to spawn. Reject a fourth generation and attempts to grant delegation to a grandchild. Prove a descendant has its parent's tools in the same workspace and cannot spend beyond shared limits or exceed the original deadline.
3. Replay admission after a lost acknowledgement and completion. Refuse conflicting replay. Fail the acceptance commit and verify zero child dispatches.
4. Race cancellation against nested admission. Kill the owner before and after acceptance and during an unconfirmed request. Reopen twice; verify links and dispositions without replay. Confirm early parent success remains visible while a child finishes or the drain is interrupted.

### Implementation notes

Choices the contract left open, and deviations:

- **Where it applies.** `delegate` and `delegation_result` are offered to every durable root agent run (a prompt, continuation or handoff) and to children whose parent set `allow_delegation`. No flag enables or approves delegation. `ask`, follow-ups and ephemeral runs offer neither.
- **Yield.** A final reply that leaves direct children unsettled yields: its text is shown, the run idles with zero model requests and continues when a child's notice is recorded or steering is accepted, even while every child is still working. It completes once no steering or notice is pending and no direct child is unsettled. Only at the run's request limit does it complete with children outstanding; the owner then drains them.
- **Waking on steering.** Steering recorded by the process that runs the tree wakes the idle run at once, like a child's notice. `steer` may also run in another process, so an idle run reads its own pending steering from the store every 250 ms. The check sends no model request and offers the model no tool.
- **Later turns.** A continuation of the parent's conversation sends each child result again, never by running the child: a delivered result where it was delivered, after that request's steering (exactly in a retained run, appended to the prompt in a summarized run, like steering), with the superseded flag stored at delivery. A result recorded after the parent ended, such as one settled during a drain or recovered after its owner died, follows that turn once, labeled as never received by it, superseded if the parent had delivered steering after the brief. A recovered child's result counts its confirmed, unknown and not-started operations. Results count toward `--max-context-bytes`. They are the children's answers, which are always stored, so they are sent whether or not the parent retained its tool exchanges.
- **Stale final replies.** A final reply that finds an undelivered notice does not complete the run and its text is left out of the answer. Text already streamed cannot be recalled.
- **Shared limits.** Four unsettled and eight admitted descendants. The tree shares the original deadline, not a cumulative request or call budget. Optional `--max-requests` and `--max-calls` apply only to the root ([0026](#run-budgets-and-long-checks-0026)).
- **Audit.** New children record no grant. Children delegated before ADR 0011 keep their recorded grant and mode, shown by `history` as legacy records.
- **Nesting.** A grandchild has the local tools but is not offered `delegate`. A `delegate` call from it is rejected as an unknown tool, admits no run, and the grandchild continues.

Gaps:

- A handoff record leaves out child results.
- `resume` lists child conversations without marking them as delegated.
- A single child cannot be cancelled or interrupted from the CLI, so those notices reaching a live parent are proven only at the store and inference level.
- Not checked against a live model.

Proof: [CLI process tests](../../cmd/callosum/delegate_test.go) with real child processes, a temporary store and a gated loopback provider; [store admission, notices, verdict, stop and recovery](../../internal/history/delegation_test.go); [tool, delivery, stale reply and idle loop](../../internal/inference/delegation_test.go); [results in later turns](../../internal/inference/notices_test.go); [admission policy](../../internal/delegation/delegation_test.go); [delivery, nesting, the shared workspace, tree limits, cancellation and drain through the runtime directly](../../internal/runtime/delegation_test.go); [steering an idle parent and results after a crash or drain through the runtime directly](../../internal/runtime/notices_test.go).

---

## Run budgets and long checks (0026)

**Status:** Accepted; implemented with the gaps listed below · **Milestone:** M6

An ordinary edit–test–repair turn finishes within its budget, and a test suite that takes minutes runs to its real exit status while the terminal shows that it is still working. Evidence: [daily parity, first P0](../research/axon-daily-parity.md). Builds on [agent execution](#agent-execution-0002), [local tools](0003-tools-and-integrations.md#local-tools-0004) and [delegation](#delegation-0014). [Plan](../plans/2026-12-20-run-budgets.md).

### Contract

- **Optional budgets.** The root run accepts `--max-requests N` and `--max-calls N`. Each is independently unlimited when omitted and takes a positive integer when specified. They apply to a new prompt, `resume ID "message"` as a new run, `--ephemeral`, and each ordinary turn of an [interactive session](0005-terminal.md#interactive-terminal-0020) started with them, never its contextual questions or steering. A value out of range, or either flag on `ask`, `steer`, `history` or a listing `resume`, is a usage error before anything is contacted. A message that becomes a follow-up of a working run refuses them like `--retain-context`. The limits are fixed when the run starts; steering, model output and resume never change them.
- **Delegation.** Neither descendants nor the tree as a whole have an automatic cumulative request or tool-call cap. Runs have no automatic deadline. An explicit `--timeout` is shared by the tree.
- **Admission before dispatch.** A batch is refused before any call starts if the run has no request left to use its results or the batch would exceed the run’s call limit. A limit refusal ends the run as `failed` with the limit named; operations already recorded stay settled.
- **Long foreground checks.** `shell.timeout_seconds` is 1–1800 (default 30). The command stays a supervised foreground child of the run: it holds the workspace writer slot, is killed with its process group on timeout, cancellation or the run deadline, and is reaped before the call settles. Nothing is detached, queued or retried. A stopped command may have changed state; nothing is rolled back.
- **Status without polling.** While a dispatched tool call is running, the runtime reports `phase=running elapsed=…` for its operation every 30 s on stderr. A timer drives it: it makes no model request, is not a tool call, is not recorded and never follows the operation's `finished` line. The finished line carries the actual `shell_status` and `exit_code`.
- **The end of the log survives.** A stdout or stderr stream over its share of the 64 KiB result keeps its start and its end around one line `[... N bytes omitted ...]`, with `truncated` true. Capture memory is bounded however much the command writes. The omitted part is not retained anywhere.
- **Batch size.** A reply may use the remaining run budget. There is no separate four-call ceiling. Calls still dispatch in order, checking for cancellation between operations.
- **Unchanged.** 64 KiB per result, resume restoring nothing from earlier runs, recovery without replay, and the delegation concurrency limits.

### Limits

| Limit | Default | Range | Set by |
| --- | --- | --- | --- |
| Model requests, root run | unlimited | positive integer | `--max-requests` |
| Tool calls, root run | unlimited | positive integer | `--max-calls` |
| Model requests, delegated child | unlimited | — | — |
| Tool calls, delegated child | unlimited | — | — |
| Model requests, whole tree | unlimited | — | — |
| Tool calls in one reply | no separate limit | remaining run budget | `--max-calls` |
| Tool result | 64 KiB | fixed | — |
| Shell command | 30 s | 1–1800 s | `timeout_seconds` |
| Run and its tree | none | positive | `--timeout` |
| Running status interval | 30 s | fixed | — |

### Non-goals

Background or detached jobs, task IDs, a task list, stopping one command without stopping the run, retaining full output, a project finish check, cost budgets, and configuration files. These need a durable owner for the job first; see the parity research.

### Gaps

- A long check blocks its run: the model cannot do other work meanwhile, and only interrupting the run stops the command.
- A looping agent can incur costs until the deadline or cancellation. Explicit count limits are per root run, not a spending limit for delegated work.
- Running status reaches stderr only. The hosted contract carries tool phases but hosts no tool runs yet.
- Not checked against a live model.

### Proof

Offline: a scripted loopback provider, temporary checkouts and real subprocesses.

- [CLI](../../cmd/callosum/budget_test.go): a repair turn of 10 requests and 17 calls completes by default and shows its exit codes; small `--max-requests` and `--max-calls` fail before the unusable batch starts, with every recorded operation settled; flag validation; children exceed the former 8-request and 16-call defaults; `timeout_seconds` 600 accepted; interrupting a running command cancels it with no further request. `CALLOSUM_LONG_CHECK=1` runs a real 125 s failing check, then the repair, and asserts live status lines, exit codes, and exactly two model-requested command starts.
- [Interactive session](../../cmd/callosum/terminal_test.go): limits and `--timeout` given at launch bound every ordinary turn on a pseudo-terminal, while a question and `/steer` during a limited turn still work; see [0020](0005-terminal.md#interactive-terminal-0020).
- [Inference](../../internal/inference/budget_test.go): budget resolution and limits, the 1800 s schema maximum, status events ordered between started and finished, none after cancellation, one recorded operation for a long durable call.
- [Shell](../../internal/localtools/shell_test.go): the timeout range, head and tail capture with escaping and multi-byte text, and the result size bound.

---

## Interactive questions (0082)

Status: Proposed for integration.

An interactive assistant can ask for a decision without guessing or requiring an unrelated follow-up. The desktop lists the waiting question with the asking assistant and its originating chat. Pick one option, or write your own answer. A recommendation has a reason and is never preselected. Optional plain-text previews can be compared side by side before choosing.

Project work started from an assistant or dedicated project chat sends its questions back through that originating chat's route, not whichever chat happens to be selected. The answer returns directly to the waiting tool call; it does not start another run or count as a new chat message.

The runtime stores the question before showing it and commits one exact response before delivering it. Reopening the client against the same running owner rediscovers waiting questions. Interrupting or timing out the run closes the question. A dead owner is not replayed; its questions cannot be answered. No remote image fetch, hosted transport, automatic defaults, or crash-resume of a model turn in this slice.

### Acceptance

- A scripted assistant starts project work; an independently opened client sees the question with the original chat ID and the option recommendation and previews. An invalid reply does not consume it; the valid answer reaches the requesting model turn.
- Competing clients cannot both answer. A cancelled or abandoned turn cannot accept an answer, and a client reload does not start inference.
- In desktop, compare previews, send a choice or custom text, and see an actionable error if another client answered first.

### Reproduce locally

Run `go test -race ./internal/runtime -run 'TestQuestion'` for the scripted question lifecycle and `swift test --package-path apps/desktop-old --filter UserQuestion` for the desktop command contract. For a manual check, start a local assistant chat and have it ask for a decision between two designs with previews. Open **Questions** from the window toolbar, compare the variants, and submit a custom answer. For CLI-only testing, opt in with `assistant chat --questions` or `project chat --questions`, then use `question list` and pipe `{"option_id":"…"}` or `{"custom":"…"}` to `question answer ID` from a second terminal.

---

## Session authority (0084)

Implementation for #9. See [the decision](../adr/0018-session-authority.md). The user asked for assistant → ordinary coding chat → optional lead → worker, without introducing arbitrary quotas or blanket restrictions on building and testing. Extend [delegation](#delegation-0014) and [coding sessions](0010-projects-and-sessions.md#coding-sessions-0083). Keep [personal runtime ownership](../adr/0012-personal-runtimes.md).

The runtime gives the assistant assigned-project start and scoped control tools. A coding root may delegate a brief to a worker (default) or lead. Only a lead may delegate again, to workers. The runtime validates roles at dispatch. Existing tool payloads, result delivery, cancellation, recovery, deadlines and shared tree counts continue to apply. No new numeric limits. Standalone human prompts still work.

Ordinary agent shells must not be a second orchestration path. Protect runtime state and control access without disabling ordinary build/test commands. Document any residual same-account trust honestly; a client-side check cannot authenticate a person. Verify a real shell command, a refused nested launch before inference, assistant-started delegation, child result delivery after reload and denied role escalation.

---

## Proof for finished work (0090)

**Status:** Proposed, on hold until [the study](../../experiments/proof-of-done/README.md) decides what the judge is for · **Milestone:** M8 · Related: #19

When an agent says it has implemented a spec, the user sees which checks prove each acceptance case and whether they still apply to the current code. A model also judges whether the evidence covers each case. At first that verdict is only recorded, so we can learn whether to trust it.

This applies to work that has a spec. Large tasks get one before implementation starts, so the user has already agreed what must be true. Small tasks need no decider.

Today the runtime stores each shell command's exit code and each file change made with `write` or `edit` ([work history](0004-storage-and-context.md#connected-work-history-0008)). It does not record which code a command ran against, or which command is meant to prove what.

### Who decides what

| Question | Decided by |
| --- | --- |
| Did the check pass, and has the code changed since? | The runtime, from its own records |
| Does the evidence cover each acceptance case of the spec? | The decider, a model |
| Is the code correct? | Tests, review and the user |

The decider is never asked to find bugs. A passing but wrong implementation is a gap in the tests, not a wrong verdict.

### Contract

- **Declare.** A coding run gets one new tool to name the spec file it implements and, for each acceptance case, the tests and the shell commands of this run that prove it. The runtime reads the cases from the spec, so the agent cannot shorten the list. A case may have no proof, with a reason. The agent refers to commands the runtime ran and cannot supply results itself. The latest declaration counts.
- **Protect the spec.** If the run changed or removed an acceptance case, the proof shows the old and new text. The agent must not make work look finished by weakening its spec unnoticed.
- **Bind to code.** The runtime records a digest of the checkout before each shell command: `HEAD`, plus the paths, modes and contents of changed and untracked files that Git does not ignore. Computing it must not modify the repository or run programs it configures. If it cannot be computed within its limits, the state is unknown.
- **Apply the rules.** A case that names a test which does not exist has no proof. When the run completes, each declared check is `passed`, `failed`, `stale` or `unknown`. It is stale if the current digest differs from the recorded one, also when the command itself changed files. Only `passed` counts as evidence. Later edits, by anyone, make a passed check stale when the proof is next read.
- **Ask the decider.** Only if the run completed, changed the checkout and declared a spec, and every declared check passed. It gets the acceptance cases, the source of the named tests, and the commands with their output. For each case it answers with a probability whether the evidence shows all of it. Whether it also needs the implementation is open.
- **Record.** Save the verdict with the run, the digest, the model, the exact question version, latency and cost. In this slice it changes nothing: it does not block, continue or restart work, and the agent never sees it.

### What the user sees

Under a finished answer, live and after a reload: the acceptance cases, the check behind each, and its state. A run that implements no spec shows nothing extra. The verdict is not shown there, because it is unproven and could bias the user's own judgment.

The user can mark an answer "Done" or "Not done", with an optional reason of missing work, missing evidence or a bug. These marks are what verdicts are compared with. A bug does not count against the decider.

### Failure, cancellation and privacy

- The answer never waits for the decider. An error, refusal, timeout or oversized input is saved as "no verdict" with its reason, never as acceptance, and is not retried automatically. The run's outcome stays unchanged.
- A stopped, failed or incomplete run is not judged. If the runtime exits before the verdict is saved, there is none.
- An ephemeral run shows its checks live, but is neither saved nor sent to the decider.
- The decider receives code. It is off until the user picks its upstream and model. Logs carry the run ID, outcome and timing, never the content.

### Leaving shadow mode

This needs its own decision. Compare at least 50 marked answers, including at least 15 "Not done" for reasons other than a bug, and choose the threshold on earlier cases than those used to test it. On five finished Callosum specs with single tests hidden, [DeepSeek](../../experiments/completion-decider/README.md) missed at most 1 of 45 gaps per run and raised no false alarm on a complete spec. Hidden tests are cleaner than real gaps, so this does not replace shadow mode. Saved inputs can be replayed against another model, but only with the user's consent to send that code there.

### Non-goals

Finding bugs, blocking or continuing work, showing the verdict in chat, running extra checks on the runtime's own initiative, proof for commands on paired Computers, and proof for work without a Git checkout. Assistants that own outcomes will build on this later.

### Acceptance

Test through the runtime directly, with a controlled provider and real commands:

- A passing check followed by an edit from the agent, the user or another command reads as stale. Reverting that edit makes it pass again. A failed check stays failed.
- A declaration naming an unknown command, or one from another run, is refused.
- Staged, unstaged, untracked, deleted and mode-only changes alter the digest. Ignored files do not. The index and object database stay untouched.
- The decider is not called when a rule fails, when nothing changed or when the run is ephemeral. With a hanging or failing decider, the answer arrives normally and "no verdict" is recorded.
- Checks, verdict and marks survive a restart. The desktop shows the same check states live and after a reload.
- Separately, one live DeepSeek check without fallback.

### Decisions

- **The spec supplies the criteria** (user, 2026-12-25). Large tasks are specified before implementation anyway, and those are the ones that need a decider.
- **Finding bugs is not the decider's job** (user, 2026-12-25).

### Open questions

**What if the test is made up?** A passing test proves nothing if it asserts nothing, checks a mock, or would pass without the implementation. The contract above does not catch that. The study tests whether coverage and deliberately broken code do, and what is left for a judge.

**Which model runs in shadow mode?** Recommended: DeepSeek through Soma. On Callosum's own specs it accepted at most 1 of 45 gaps per run, against 3 for Perplexity Decider v1.3. Decider answers in about half a second instead of about five, but would add a provider that receives code.

---

## Live sessions (0093)

**Status:** Accepted · M8 · [#27](https://github.com/cheetahbyte/project-callosum/issues/27)

While a chat's run is working, a correction, a later task and a question each go to the right place without interrupting the work. On Mac, **Enter** steers the active run, **Option+Enter** queues the next message, and **`/side QUESTION`** opens a separate side chat that knows what the work is doing.

This reuses [side questions](#side-questions-0012) and [contextual follow-ups and steering](#follow-ups-and-steering-0013). The runtime owns every delivery, including when no client is connected ([background chats](0007-hosting-and-connectivity.md#background-chats-0085), [ADR 0019](../adr/0019-background-chats.md)). The conversation keeps one writer at a time ([execution ownership](../adr/0003-execution-ownership.md)).

### Current state at `bd8a336`

- In the desktop, Enter during a live reply already steers through `POST /v1/runs/{id}/steer` ([app.go](../../apps/desktop/app.go) `submit`, [composer.go](../../apps/desktop/composer.go)). Option+Enter has no binding. Skills and attachments are refused while a reply is live.
- A hosted start for a busy conversation is refused with `conversation_busy`, never queued ([wire.go](../../internal/hosted/wire/wire.go)). The only continuation queue holds pending continuations in memory, for assistant coding chats ([assistant_chat_work_control.go](../../internal/runtime/assistant_chat_work_control.go)). It does not survive a restart.
- Hosts can start `ask_during` and `follow_up_during` side runs. Their run routes do not serve side runs (`unknown_run`), so a client cannot stream, reopen or continue a side chat.

### What the user sees

| Input while a run is live | Result |
| --- | --- |
| Enter | Steering for that run, shown under its turn as *pending*, then *delivered* ([0013](#follow-ups-and-steering-0013)). |
| Option+Enter | A queued message, shown under the live turn with **Edit** and **Discard**. **Send now** appears only on the first held item when no writer is active. |
| `/side` | Open a focused Side chat tab in the right pane. The empty state explains that the main chat continues. Opening the tab alone starts no work. |
| `/side QUESTION` (Enter or Option+Enter) | Ask immediately in the right pane. Each pane keeps its own composer and transcript. The parent conversation and its work stay unchanged. |

When no run is live and the queue is empty, Enter and Option+Enter send an ordinary message. `/side` is refused with a hint to send normally, and nothing is recorded. Shift+Enter still inserts a newline.

### Queue

- **Durable and runtime-owned.** The runtime stores an accepted queued message with the conversation and the live run it waits for. The message is idempotent per client request ID. Closing the app or disconnecting does not affect delivery. On restart, recover the queue and check the recorded predecessor outcome before dispatch. An uncertain outcome holds the queue.
- **One writer.** Queued messages wait in acceptance order. When the awaited run **completes**, the runtime starts the first message as the conversation's next turn. The start and the change from *queued* to *started* commit in one transaction, so a message starts at most once. The next queued message waits for the new run. No other start for the conversation can take its place: a manual send while messages are queued is refused with a hint to queue it or use **Send now**.
- **Non-success holds the queue.** If the awaited run is cancelled, fails, reaches a limit or is interrupted, nothing starts. The queue is shown as *held* with the reason. **Send now** starts the first message after normal recovery and admission checks. **Discard** drops it and leaves remaining messages held. Nothing replays automatically.
- **Edit and Discard** apply only to a message that is still queued. If the message started in the meantime, the client shows the started turn instead.
- **Cleanup.** A conversation with queued or held messages counts as queued work for its checkout. [Workspace cleanup](0008-computers-and-workspaces.md#workspace-cleanup-0091) blocks on it. Starting a queued message rechecks the checkout and either starts before retirement or is refused as retired. A retired checkout is never replaced by another one.
- **Visible outcome.** Each queued message records *queued*, *held*, *started* with its run, or *discarded*. These states survive a reload.

### Side chat

- **Opening.** `/side QUESTION` is a [0013 contextual follow-up](#follow-ups-and-steering-0013) of the live run. It gets a new conversation linked by `side_of` and `side_kind=follow_up`, uses the parent's workspace, model binding and agent, and stores a payload-free snapshot capped at 32768 bytes.
- **Multi-turn.** Later messages in the side chat continue the side conversation and rebuild the same snapshot. They see the side chat's own turns, never newer parent progress. Opening a new `/side` takes a fresh snapshot.
- **Isolation.** The side chat has no tools and never takes the parent's lock, steers it or writes to its conversation. Its messages never enter later parent turns.
- **Clients.** The runtime serves side conversations to clients: stream, reopen after reload and list them under their parent. Side runs remain excluded from the parent's queue and steering. Active side runs still block checkout retirement.
- **Cancellation.** Stopping a side reply cancels only that side run ([0012](#side-questions-0012)).

### Failure and races

- If the run finishes between keypress and acceptance, steering is refused as in 0013 (`the run is finishing`). The client keeps the draft and refreshes the available actions. Steering is never converted into a queued message silently. A queued message accepted in that window waits for the run's outcome as usual.
- Refusals record nothing and keep the draft: no live run for `/side`, an empty message, text over 16384 bytes, or attachments and skills in a queued message.
- A lost response is resent with the same request ID and reports the original record.

### Acceptance checks

Use direct runtime tests with a gated loopback provider and no client, then the same flows in the desktop app with real key events.

1. While run A is blocked in a request, steer it and queue Q1 and Q2. Close every client. Release A: steering is delivered in A, Q1 starts once as run B after A completes, and Q2 starts once after B completes. Reopen and verify all states. Resending each request ID creates nothing.
2. Queue Q1, then cancel A. Separately, kill the runtime during A. Nothing starts, Q1 shows as *held* after reload, and **Send now** starts it once.
3. Make a manual send while Q1 is queued. It is refused. Edit and discard a queued message. Edit a message that has already started: the client shows its run instead.
4. With Q1 queued or held, the [0091](0008-computers-and-workspaces.md#workspace-cleanup-0091) eligibility check reports queued work and makes no change.
5. While A is blocked, `/side` asks a question and then a follow-up in the side chat. Both requests contain the snapshot and offer no tools. The parent's requests, transcript and outcome never contain them. A completes unchanged. After a reload, both chats are intact and linked.
6. With no live run and an empty queue, Option+Enter sends one ordinary message. Separately try `/side` with no live run, attachments in a queued message and steering refused as finishing: nothing is recorded and the draft remains.

### Non-goals

- Interpreting ordinary text as steering, a queued message or a side question.
- Interrupting an in-flight request or tool.
- Queued attachments, skills or per-message model changes.
- Tools in side chats.
- Live parent progress inside an open side chat.
- Key bindings for iPhone, Android or the terminal. The runtime API remains available to them.

### Decision

Side chats remain tool-free across turns so they cannot race the parent’s writes. A held queue requires explicit release: a task such as “open the PR” assumes previous work succeeded.
