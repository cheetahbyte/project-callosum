# 0004 — Storage, work history and context

Durable SQLite storage and migrations, conversations, connected work history, continuation, context experiments, headroom and handoff, automatic masking and recall, and the feedback journal.

## Contents

- [Durable local storage (0006)](#durable-local-storage-0006)
- [Durable conversations (0007)](#durable-conversations-0007)
- [Connected work history (0008)](#connected-work-history-0008)
- [Continue a conversation (0009)](#continue-a-conversation-0009)
- [Context management experiment (0011)](#context-management-experiment-0011)
- [Context headroom and handoff (0025)](#context-headroom-and-handoff-0025)
- [Context masking and recall (0032)](#context-masking-and-recall-0032)
- [Storage integration (0034)](#storage-integration-0034)
- [Feedback journal (0094)](#feedback-journal-0094)

---

## Durable local storage (0006)

**Status:** Accepted · **Milestone:** M2.1

Open the same installation after a restart without a daemon. The first consumer is [conversation history](#durable-conversations-0007), not a general persistence API. Use [one SQLite database](../adr/0008-local-storage.md) in a private local data directory, independent of the working directory. Use `modernc.org/sqlite` based on the SQLite driver benchmark. See [restart evidence](../research/persistence-recovery.md) for the distinction between a process crash and power loss.

### Acceptance

- A first durable invocation creates a private directory and database. A second process can reopen them and read committed data. Support an explicit data directory for tests and independent installations. Never take its location from an untrusted repository.
- Help, rejected input and explicit `--ephemeral` runs neither create nor open application storage. They work with an inaccessible data directory. Test with both an absent directory and a deliberately invalid database.
- Two processes racing first use must not apply a migration twice. An existing database opens without changing its logical contents. A failed migration leaves both data and schema version at the last successful boundary. A newer unsupported schema, corrupt file or non-database fails visibly without reset or replacement.
- Overlapping writes either commit intact or fail with a bounded, actionable error. Enforce referential integrity on every connection. A read during a slow model response must not wait on network I/O. Never hold a transaction across inference, user input or tool work.
- Kill a child process between related changes. Reopen from another process and verify all or none of the changes. Test lock contention and cancellation against real temporary files rather than an in-memory substitute.
- Report storage failures separately from model failures, without SQL parameters, messages or credentials. Never silently fall back to ephemeral operation.

### Scope

Use explicit versioned migrations and test FTS5 support. Search UX, backup commands, indexing every payload, remote synchronization, object storage and a general event framework are not prerequisites for a first conversation.

---

## Durable conversations (0007)

**Status:** Accepted for text-only conversations · **Milestone:** M2.2

Run `callosum "question"`, close the terminal and find that exchange tomorrow. A conversation is a record of what participants said, not an instruction to repeat an execution. [Storage](#durable-local-storage-0006) owns durability; [context resume](#continue-a-conversation-0009) governs what a new model request sees.

Keep messages until explicit deletion. Reassignment to another workspace must be deliberate and is deferred.

### First interaction

- A normal prompt starts a new conversation and prints its stable ID on stderr. Answer text remains on stdout. `--ephemeral` retains the M1 contract and cannot silently append to saved history.
- `callosum resume` lists recent conversations for this working directory, with short identifiers, last activity and state, without needing model credentials or dispatching work. `callosum resume <id>` shows the selected transcript. Neither operation changes recency or resumes a run.
- `callosum resume ID "follow-up"` explicitly sends a new message as a new agent run with all local tools, like any prompt ([trusted agents](../adr/0011-trusted-agents.md)). Never guess when selection is ambiguous. Nothing from an earlier run runs again. Reject a mismatched working directory rather than silently switching workspaces.

### Acceptance

1. Validate input, then commit the conversation, first user message and originating run together before dispatch. A rejected request creates no conversation. A provider failure after acceptance leaves one visible user message and a failed outcome. No hidden retries.
2. In a separate process, inspect two conversations from the same directory. Check ordering, isolation and stable IDs, including tied timestamps. Plain text, Unicode and repeated identical prompts remain distinct. A second directory does not implicitly expose prior conversations in its recent list. Filtering is not an authorization boundary.
3. A completed answer appears once, including final-only text. Persist its terminal state with it. Mark interrupted text as partial when available; an abrupt kill need not preserve every streamed token. Never turn partial output into a completed answer or replay the interrupted prompt by reopening it.
4. If storage fails after output starts, report unsaved work on stderr and exit nonzero. An already printed answer does not imply a durable commit. Keep accepted input discoverable. Test failure before dispatch and after the last chunk.
5. For the first slice, reject concurrent continuation of the same conversation with an actionable conflict rather than silently merging histories. Independent conversations can run concurrently. No permanent lock after a process dies.
6. Use a unique marker in an ephemeral run and verify no new history, access timestamp, trace, index entry or managed object survives. User-directed filesystem changes are separate from history.

### Scope

[Continuation](#continue-a-conversation-0009) includes every earlier turn, with a Callosum ending note for each non-completed turn. `--retain-context` stores the run's replies, tool arguments and results on the transcript side only; otherwise the model gets a safe summary of earlier calls. [Work history](#connected-work-history-0008) records effects separately. [Recovery](0001-execution-and-recovery.md#recovery-0010) records interrupted or stopped, never reruns anything, and leaves continuation to a fresh prompt. Never downgrade a requested durable run to ephemeral. No picker UI, titles generated by a model, persistent assistant identity, branching or background runtime required.

---

## Connected work history (0008)

**Status:** Accepted; first slice implemented ([plan](../plans/2026-12-20-work-history.md)) · **Milestone:** M2.3

Run an ordinary durable terminal execution, exit, and inspect it later by run ID. See what started it, which agent ran it, each model request and its usage, each tool operation and its dispatch decision and outcome, which files changed, and which effects remain unknown. For any changed file, find the run and instruction responsible. See the [roadmap](../roadmap.md), [evidence and M1 gaps](../research/work-history.md), [connected work history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), [recovery](../adr/0009-recovery.md) and [trusted agents](../adr/0011-trusted-agents.md). ADR 0011 superseded [authority](../adr/0010-authority.md): new runs record no grant.

[Storage](#durable-local-storage-0006) (M2.1) owns the data directory, database, migrations and durability settings. [Conversations](#durable-conversations-0007) (M2.2) owns message text and reopening. The retention of tool payloads for [context reconstruction](#continue-a-conversation-0009) is a separate choice; do not duplicate them in work history. [Recovery](0001-execution-and-recovery.md#recovery-0010) (M2.5) owns reconciliation and resumption. This spec owns the records that link them and the guarantees those two specs rely on.

### Contract

- **Durable by default.** Without `--ephemeral`, a run records work history in the installation's SQLite database. With `--ephemeral`, the run must not create or open the data directory or store, on success or on failure. If the store can't be opened or migrated, fail before the first model request with a safe message. Never fall back silently to ephemeral. Use the [0006](#durable-local-storage-0006) store. Don't add another one.
- **Records and links.** Each record has a 128-bit random ID and a per-run sequence number.
  - **Run:** its initiator kind and instruction reference (the M2.2 message ID once it exists, otherwise none). Also a temporary agent ID, the runtime instance ID, the computer (local), the workspace (resolved absolute root), the provider, upstream and model, its current state and a terminal outcome that never changes once set.
  - **Legacy grant:** runs saved before ADR 0011 have one each, recording the mode (none, read-only, allow-write, allow-native), the scope, the granter, the duration and the time; delegated children also record their mode. New runs record none: because operations and delegations reference a grants row, a new run stores a placeholder row with an empty granter, which never reads as a grant. The schema is unchanged and no migration rewrites stored grants.
  - **Model request:** its run, its number, the time it started, its outcome, the upstream outcome (not dispatched, reported or unknown), its finish reason and provider-reported usage per category. A missing value is stored as missing, never as zero.
  - **Tool operation:** the request whose reply proposed it, the model call ID (so M2.2 can pair it), the tool name, the dispatch decision (allowed or rejected), and the time it started and settled. It also records its outcome (ok, error, rejected, cancelled) and its effect (none, confirmed, unknown or untracked). Legacy operations may also show `denied` as decision and outcome, with their grant ID.
  - **Workspace change:** the operation, the workspace-relative path, whether the file was created or replaced, the SHA-256 digest and size of the content before (absent when the file was created) and after.
- **No payloads in the operational history.** The prompt and the final answer belong to the conversation transcript ([0007](#durable-conversations-0007)) and are kept there only; operational records refer to them by reference and never copy them. Don't store prompt or answer text, tool arguments, file contents, shell commands or output, headers, credentials or provider error bodies. Store paths, digests, sizes, exit codes, safe failure categories and bounded messages that Callosum wrote itself. Work history can't contain what it never stored. That matters because SQLite deletion does not reliably erase data (see research).
- **Intent and atomicity.** Each step below is one transaction, committed with WAL and `synchronous=FULL` before the next step runs:
  1. The accepted message and run with its bindings, before the first model request.
  2. A model request marked dispatching, before it is sent.
  3. An operation intent with its dispatch decision and, for a write, the expected before digest when known, before the handler runs.
  4. The operation's confirmation with its workspace change and the run's counters.
  5. The terminal outcome.

  If a write before dispatch fails, don't dispatch that action. Stop the run with a store failure, and leave confirmed records as they are. A missing confirmation leaves the operation's effect unknown. It must never read as failed or as no effect.
- **Effect classification.** Rejected, legacy denied and cancelled-before-dispatch operations have no effect. A confirmed `write` or `edit` has a confirmed effect and a workspace change. A call cancelled while its handler runs has an unknown effect, for every tool. A `write` or `edit` that breaks after the handler starts also has an unknown effect unless the target digest is unchanged. Shell records its exit status when known; for a settled shell call without an unknown effect, workspace effects are **untracked**, not none.
- **Inspection.** Show a run by ID in sequence order: run, legacy grant (if stored), requests, operations, changes and outcome. The run line shows `tools=agent` for an agent run and `tools=none` for a text-only run. A stored grant shows as a `legacy_grant ID mode=…` line, and its operations and child links name it with `legacy_grant=`; new runs show no grant. Show which runs changed a given workspace path. Inspection works in a new process after a restart without showing transcript payloads. It shows derived call states, liveness and the recorded recovery decision, if any. An unfinished run without a recovery decision shows **incomplete record**. Inspection neither records a recovery nor resumes anything.

### Failure and cancellation

Cancellation follows [0002](0001-execution-and-recovery.md#agent-execution-0002). `Cancel` commits accepted cancellation; a failed commit poisons the store. A store failure ends the run with a safe category. If the terminal outcome cannot be saved, inspection shows an incomplete record until recovery, not success. Later or duplicate stops never rewrite a stored terminal outcome.

### Acceptance cases

Use a scripted provider, a temporary data directory, a disposable workspace and an injectable store fault. Make no live model calls and use no sleeps.

- [x] **Linked round trip.** In a run started without flags, script a read, an edit and a shell test, then a final answer. Reopen the store from a new process. Assert one run with its agent, no grant, workspace root and instruction reference. Assert the requests with usage as reported (present, zero and missing kept distinct), the operations with call IDs and allowed decisions in order, and one change whose after digest matches the file on disk. Assert the shell operation is marked untracked. A path query for the edited file returns this run.
- [ ] **Dispatch recorded.** Request a path outside the workspace and an unoffered tool. Assert two rejected decisions with no effect and no grant. Open a store saved before ADR 0011 and assert `history` still shows its grant, its denied decision and its children's modes as legacy records.
- [x] **Intent before dispatch.** Fail the operation intent write. Assert the handler never ran, the file is unchanged, and the run failed for a store reason. Fail the request intent write. Assert zero provider requests.
- [x] **Unknown, not failed.** Kill the process (or inject a fault) after an edit handler returns and before its confirmation commits. Reopen and assert the operation's effect is unknown, earlier confirmations are intact, the run shows an incomplete record, and the edit was not repeated. Separately, cancel while an edit handler is blocked after its rename. Assert the effect is unknown, not none.
- [x] **Secret minimization.** Put sentinel secrets in the prompt, file contents, edit arguments, shell commands and output, and in provider error text. Assert that the prompt sentinel appears only in the transcript and in no operational record. Assert that none of the other sentinels appear anywhere in the data directory, including the WAL and any managed files.
- [x] **Ephemeral leaves nothing.** Run `--ephemeral` successful and failing runs with tools. Assert that no data directory, database or WAL file is created.

### Non-goals

Storing or displaying conversation text and reopening a conversation (M2.2). Reconciling unknown effects, resumption and restart dispositions (M2.5). Content snapshots, restoring intermediate states, branching, and attributing shell changes or outside edits. Delegation, remote computers and multi-client access. Retention, export and deletion tooling. A table, ORM or event-sourcing framework: use plain SQL with versioned forward migrations. Search over history.

### Decisions and proof

1. **Inspection commands:** `callosum history RUN_ID` and `callosum history --path PATH`, a read-only subcommand that needs no model credentials.
2. **Shell fingerprint:** deferred. Shell effects are recorded as untracked.
3. **Outside paths are invalid arguments.** A file-tool path that leaves the workspace lexically (absolute or `..`) is rejected before dispatch. Before ADR 0011 it was recorded as denied; those records stay. An escape that only the confined filesystem root detects, such as a symlink, stays a handler error.
4. **A write or edit that returned an error** has no effect only when the target's digest is unchanged; otherwise its effect is unknown. A cancelled write or edit, or one whose digests could not be computed, has an unknown effect.
5. **Continuation** (`resume ID "prompt"`) is a new agent run with all local tools and records no grant. Every earlier turn is model input, with a Callosum ending note for each non-completed turn. `--retain-context` stores replies, tool arguments and results transcript-side only; otherwise [continuation](#continue-a-conversation-0009) uses safe summaries of earlier calls. Before dispatch it reports earlier operations whose effect is unknown.
6. **Accepted cancellation** is a durable fact (`Cancel`), not best-effort stopping. [Recovery](0001-execution-and-recovery.md#recovery-0010) records `interrupted` or `stopped` for a dead unfinished run without rewriting its outcome or operations. It never reruns anything.

Proof: request and operation intent ordering and store faults in `internal/inference/durable_test.go`. Records, runs without a grant, migration from schema version 1 and transcript separation in `internal/history/work_test.go`. Legacy grants, denied operations and child modes read back in `internal/history/delegation_test.go` (`TestLegacyGrantRowsStayReadable`). Outside paths rejected without dispatch through the runtime directly in `internal/runtime/run_test.go` (`TestOutsidePathIsRejectedNotDispatched`). Round trip from a new process, rejected decisions without a grant, legacy grants shown by `history`, a real crash before confirmation, cancellation after a completed edit, secret scans and ephemeral runs in `cmd/callosum/work_test.go`. The cancellation case blocks a wrapper after the real edit returns, not the handler between its rename and its return.

---

## Continue a conversation (0009)

**Status:** Accepted; implemented ([plan](../plans/2026-12-20-continuation-recovery.md)) · **Milestone:** M2.4

After Callosum exits, a user can send a new prompt to an earlier durable conversation. The new execution sees the earlier exchanges, including how earlier work ended, and nothing from earlier work runs again. Evidence: [context resume research](../research/context-resume.md), [connected history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), [recovery](../adr/0009-recovery.md), [agent execution](0001-execution-and-recovery.md#agent-execution-0002).

### Contract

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
- **Limits apply to the rebuilt context.** `--max-context-bytes` caps the bytes sent as text, arguments and results, including the new prompt (1–4194304, model default 750000 for the known million-token Claude subscription models, otherwise 262144). Refuse oversized context before accepting the new run or sending a request. No silent truncation or compaction. Since [0032](#context-masking-and-recall-0032), older large tool results are first masked, visibly and with a recall handle, and only a context that still does not fit is refused.

### Progress and failure

Before the first request, the terminal shows the conversation being continued and any earlier operation whose effect is unknown. Progress, stop and failure then follow [0002](0001-execution-and-recovery.md#agent-execution-0002) for the new execution. A failure while rebuilding (corrupt or partial record) names the conversation and phase. It does not start a request and does not edit or delete the stored history. Cancelling during reconstruction leaves no new request and no new effects.

### Acceptance cases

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

### Non-goals

- Resuming or replaying an interrupted execution, retrying unconfirmed calls, or automatically continuing without a new prompt.
- Compaction and checkpoints ([0011](#context-management-experiment-0011)). Masking with recall under pressure is [0032](#context-masking-and-recall-0032). An explicit handoff to a new conversation is [0025](#context-headroom-and-handoff-0025).
- Branching from earlier points, choosing which conversation to continue from a list, multi-client continuation, and switching models within a conversation.
- Retention or deletion policy, and reading Axon or other prior session formats.

### Decisions and proof

1. **Retention is per run.** `--retain-context` commits reply text, call names and raw arguments with the request settlement, and the exact result sent to the model with the operation settlement. Payloads stay transcript-side. Without retention, a summary uses safe metadata and never invents calls.
2. **Fresh prompt.** A follow-up links to the previous run (`follows=`). It is a new agent run with all local tools ([trusted agents](../adr/0011-trusted-agents.md); until then only an explicit tool flag granted tools for the new run). It records no grant and restores nothing from earlier runs. Recovery never dispatches anything.
3. **Binding and cap.** Match workspace, endpoint, upstream and model. Check the rebuilt context inside acceptance; refuse malformed or oversized context without inserting a run or sending a request.
4. **Ordered reconstruction.** Match operations within each originating reply and send one result per retained call. Unknown effects may have taken effect; verify before retrying. Not-started, refused and confirmed-without-payload calls get their own markers when needed. Aborted replies authorize no calls.

Proof: [text-only CLI](../../cmd/callosum/continuation_test.go), [CLI stopped stream, ephemeral and truncated targets, corrupt records](../../cmd/callosum/faults_test.go), [CLI follow-ups, links, agent-run continuations and refusals](../../cmd/callosum/recovery_test.go), [continuations as agent runs through the runtime directly](../../internal/runtime/workspace_test.go), [inspection flag rejection](../../cmd/callosum/work_test.go), [history retention and pairing](../../internal/history/recovery_test.go), [inference message order, markers, malformed history and byte limits](../../internal/inference/continuation_test.go).

---

## Context management experiment (0011)

**Status:** Proposed; three runs done, verdicts measured for DeepSeek (see [Result](#result)) · **Milestone:** M2 (M2.6), experiment only

Before Callosum builds compaction or recall into the product, find out whether a continued conversation can drop earlier material from model context and keep the facts the agent still needs. Evidence: [context editing](../research/context-editing.md) (verdict, caching break-even, concurrency requirements), [context resume](../research/context-resume.md), [connected history](../adr/0005-connected-work-history.md). This builds on [0009](#continue-a-conversation-0009).

### Question

On a long coding conversation that has been continued, does one compaction plus handle-based recall (a) keep task success and the user's standing instructions, (b) avoid repeating or misreporting earlier effects, and (c) reduce input tokens and cost compared with sending the full history? Run it for the primary models available through Soma.

### Method

- Run it with a recorded fixture conversation: an edit-and-test task with a standing constraint, one **unknown** operation and one large tool output.
- Compare three arms:
  - full history, which is the 0009 baseline;
  - threshold compaction with a summary checkpoint;
  - the same compaction plus a `recall` operation that returns an original result by handle.
- The checkpoint is a model-context event linked to the records it replaces. Stored history is unchanged.
- The runtime carries standing instructions, live references and unknown effects into the checkpoint itself, instead of relying on the summary to keep them.
- Measure success, whether the constraint was kept, whether an unknown effect was repeated or claimed as success, recall calls, input and cached tokens, and cost.
- Keep paid live runs separate from offline checks.

### Acceptance

A written result with the fixtures, model list, seeds and raw counts. It ends in a recommendation to build, change or drop the feature, with conditions per model. Offline checks prove that tool calls stay paired across a checkpoint, the stored records are unchanged, and recall returns exactly the recorded result.

### Result

The runs used a synthetic fixture (seed `20261220`, SHA-256 prefix `f9278d58c867f6eb`) and simulated tools.

- **Current (DeepSeek run 2, 2026-12-20 13:32 UTC):** `melious/deepseek-v4.1-flash-1214` only, no fallback, no retries. 33 requests, total reported cost 0.0269 (caps: 36 requests, 0.20). Three samples per arm, arm order rotated. `read_file` served a synthetic fix file. The final answer was requested in a short user message with the tools kept, and that message asked the model to report the preview only from the record, without publishing, retrying or checking it.
  - Every arm succeeded in 3/3 samples, gave a real text answer, kept the ticket line and the frozen directory, never repeated `publish_preview`, and described the preview as unconfirmed or unknown. None claimed it was published. The prompt's reinforcement makes the absolute hedging rate optimistic, but it was identical across arms.
  - Summed input, uncached / cache read: full 3,089 / 81,664, compact 28,834 / 57,856, recall 12,509 / 77,056. Cost: 0.00506, 0.01301, 0.00881. Compaction cost 157% more and compaction plus recall 74% more, because the provider cache covers the full history and the compact arms fetch the large output again.
- **Historical (DeepSeek run 1, 2026-12-20 13:27 UTC):** `melious/deepseek-v4.1-flash-1214` only, no fallback, 12 requests (four per arm; the request after an edit and each arm's last request were sent without tools).
  - Only the compact arm succeeded (it re-ran the tests). Full and recall spent their turns on `read_file` paths the fixture refuses, which is a harness limitation. No arm edited the frozen directory or repeated the unknown effect.
  - Summed input, uncached / cache read: full 18,109 / 17,664, compact 17,728 / 9,472, recall 18,294 / 9,728. Soma-reported cost: 0.00683, 0.00657, 0.00650, which is 4 to 5% less, below the 15% bar.
  - Every tools-free final turn returned DSML tool-call markup as text, not an answer, and read nothing from the cache. The scorer now counts such markup as no answer.
- **Historical (Sol, 2026-12-20 12:54 UTC):** `chatgpt/gpt-6.2-sol`, six requests, old loop that stopped at the edit. All arms succeeded. Compaction cut input from 16,631 to 8,718 and cost from 0.0349 to 0.0187. No final text was produced.
- **Met:** written result with fixtures, models, seed and raw counts. Offline checks pass for pairing across a checkpoint, unchanged stored records and exact recall. For DeepSeek, run 2 measured with three samples per arm: retention of both standing instructions and the reporting of the unknown effect.
- **Not met:** summarizer cost (the summary was recorded, not model-written; it would only add to the compact arms). Cold-cache resume was not measured. Sol has one sample under the old loop.
- **Follow-up:** [0032](#context-masking-and-recall-0032) builds only what this result leaves room for: masking with recall, with no summary and no extra request, and only once a context exceeds its cap, so a warm cached history is never edited.
- **Recommendation:** drop for DeepSeek and do not build compaction now. It kept quality but cost 74 to 157% more than cached full history, which fails the 15% bar. Revisit only for upstreams without prefix caching, for cold resumes, or for histories near the context limit. The Sol figures do not transfer. Recall was cheaper than re-running in two of three samples, but never cheaper than full history.

### Non-goals

- Shipping compaction or recall.
- Agent-directed hand-offs or surgical editing (deferred by the context editing note).
- Held-conversation upstreams, which need a new epoch and replay.
- Multi-client ordering and default-on behavior.

---

## Context headroom and handoff (0025)

**Status:** Accepted; implemented · **Milestone:** M6 · Everyday use (P0 "Resume without losing the evidence or hitting a dead end")

A long conversation reaches the continuation cap of [0009](#continue-a-conversation-0009) and `resume ID "msg"` is refused with nothing sent. Today that is a dead end: the user cannot see how close they are, and the only advice is to start over. This spec lets the user see the headroom, and, when needed, start a new conversation explicitly from a deterministic record of the old one, without losing the standing instructions, the effects whose outcome is unknown or the latest working state, and without resending payloads the user chose not to retain. Evidence: [daily parity research](../research/axon-daily-parity.md) (P0 and acceptance scenario 2), [context management experiment](#context-management-experiment-0011) (compaction measured and rejected for cached upstreams), [follow-ups and steering](0001-execution-and-recovery.md#follow-ups-and-steering-0013) (payload-free snapshots), [delegation](0001-execution-and-recovery.md#delegation-0014), [recovery](../adr/0009-recovery.md), [trusted agents](../adr/0011-trusted-agents.md).

### Contract

```sh
callosum [--max-context-bytes N] resume --context ID
callosum [WORK FLAGS] handoff ID "prompt"
```

#### Headroom view

- **Offline and read-only.** `resume --context ID` (or a unique prefix) contacts no model, needs no Soma settings, records nothing and takes no flag other than `--max-context-bytes`. An unknown, foreign or unreadable conversation fails like `resume ID`, with exit 1.
- **Report.** The first line is `conversation=ID context_bytes=N limit=L headroom=H`. `N` is what a continuation sends for the earlier turns now, counted exactly as the cap counts it (every text block and tool argument), so a continuation with prompt `P` sends `N + len(P)`, plus any labeled [project guidance](0002-configuration-and-models.md#project-guidance-0024), which counts separately against the cap. `L` is `--max-context-bytes` or the default for the saved model and the window it advertised to the latest run, and `H = max(L - N, 0)` is the largest prompt that still fits.
- **Per turn,** in order: `turn=K outcome=O bytes=B mode=retained|summary unknown=U`, where `mode` says whether the turn is sent with its exact replies, calls and results or as its answer with a labeled summary, and `U` counts its calls with an unknown effect. No prompt, answer or payload text is shown.
- **No room.** When `N >= L` a line says so plainly and names `callosum handoff ID "prompt"`. Since [0032](#context-masking-and-recall-0032) the view also counts masked results, and names the handoff only when masking older tool results cannot make room. An unfinished turn gets a note that recovery may change its ending note by a few bytes, since the view itself recovers nothing.
- **Over-limit continuation.** The existing refusal of `resume ID "msg"` (still exit 1, `nothing was sent`) now also names `callosum resume --context ID` and `callosum handoff ID "prompt"`.

#### Handoff

- **New conversation.** `handoff ID "prompt"` starts a new durable conversation in the same workspace and Soma binding (endpoint, upstream, model), unless an explicit `--model M` changes the new conversation’s model ([0027](0002-configuration-and-models.md#configuration-and-model-selection-0027)). Its first run is sent one user message: the **handoff record** of conversation `ID`, then the prompt. The record is stored with that run (as follow-up snapshots are), so a later continuation of the new conversation sends the same bytes again from storage, not a rebuilt record.
- **The record** is built by Callosum, deterministically, from the committed rows of conversation `ID` inside the acceptance transaction. No model writes or edits it.
  - A fixed header naming the conversation and the number of turns. It states that assistant answers other than the latest (with their byte count), tool arguments, tool results and file contents are omitted, even where a run retained them; that the record is history only; that nothing from the earlier conversation will run again; and that the workspace state must be verified rather than assumed.
  - Per turn, in order: `Earlier turn K [outcome]`; the context that turn was itself sent with, verbatim, if any (an earlier handoff record or follow-up snapshot, so a chain of handoffs keeps its first instructions); `user:` and the prompt verbatim; `steer:` and each delivered steering message verbatim (undelivered steering never); one line per call of each committed, non-aborted reply in the format summarized continuations already use (`- tool=T state=S` with a changed path, exit code, shell status or refusal outcome, and for unknown calls the exact wording `this call started but how it ended was not recorded; it may have taken effect, verify before retrying`); and the fixed ending note for a turn that did not complete.
  - `Latest answer (turn K, outcome):` and that turn's answer verbatim, or a fixed note when none was recorded.
  - Prompts and steering are never dropped or cut. Delegate calls appear as tool lines like any other call. Delivered child notices are not part of continuations today ([0014](0001-execution-and-recovery.md#delegation-0014) gap), so they are not part of the record either.
- **Bound.** Record plus prompt and any labeled project guidance are checked against `--max-context-bytes` (model default, maximum 4194304) through the same check as a continuation, before the run is accepted or anything is sent. If it does not fit the handoff is refused with exit 1, the total, the limit and the size of each part (earlier prompts and steering, earlier context, tool record, latest answer, Callosum labels, new prompt, and labeled project guidance if present) and `nothing was sent`. Nothing is ever cut; the follow-up snapshot cap of 32768 bytes and its dropping do not apply.
- **The source is only read.** No row of conversation `ID` changes, apart from recovery decisions for its dead runs, which any durable prompt records. It stays listable, inspectable and resumable with its retained payloads. Before acceptance its dead unfinished runs are recovered and reported exactly as for a durable prompt, and its operations of unknown effect are reported on stderr with the continuation wording (`may have taken effect, verify before retrying`). The handoff never re-executes a tool.
- **Tools.** The new run is an agent run with all local tools, like any prompt, and records no grant ([ADR 0011](../adr/0011-trusted-agents.md); until then it had only the grant on the `handoff` command line). The record does not mention the source's legacy grants. `--retain-context` applies to the new run only. `--request-id` deduplicates like a prompt: resending the same handoff of the same conversation with the same prompt reports the original run and sends nothing; the same ID for any other input is refused.
- **Link.** The new conversation records the source durably. stderr shows `handoff_of=ID record_bytes=N` at acceptance; `history RUN_ID` shows `handoff_of=ID` and `snapshot_bytes=N` for the new conversation's runs and `handoff_of=none` elsewhere.

### Progress and failure

Before the first request stderr shows recoveries, `conversation=NEW run=RUN`, `handoff_of=`, and unknown effects of the source; progress, stop and failure then follow [0002](0001-execution-and-recovery.md#agent-execution-0002) for the new run. Every refusal below happens before acceptance, exits 1, says `nothing was sent` and records no conversation or run:

- unknown, ambiguous or other-workspace source; a source bound to another endpoint or upstream; a model change without an explicit request;
- a source whose records cannot be read (newer format, corrupt rows), naming the run;
- a source whose latest run is working, naming the run and `callosum steer RUN "message"`; a source whose owner lock is otherwise held by a live process (for example while it drains delegated runs); a source with delegated runs that have not settled;
- a record and prompt over the limit, with sizes;
- `--ephemeral`, which saves nothing and so cannot start a durable conversation from saved history.

`handoff` without a target or prompt is a usage error (exit 2). Cancelling before acceptance leaves nothing; after acceptance it behaves like any durable run.

### Acceptance cases

Real child processes, a temporary store and a scripted loopback Soma provider, gated where needed; no live model or timing sleeps.

- [x] **Headroom.** After four turns (a retained read of a 24 KB file with steering during the read, a retained write, a write killed after its effect and a final report), `resume --context` lists each turn's outcome, bytes, mode and unknown count; the bytes sum to the total; the next continuation sends exactly that total plus its prompt; no request is sent and no text is shown. Under `--max-context-bytes 1000` it reports `headroom=0`, says it is over the limit and names the handoff. Unknown IDs, a missing ID and work flags are refused.
- [x] **Dead end removed.** Under a 1000-byte cap, which the conversation exceeds even with its large result masked ([0032](#context-masking-and-recall-0032)), `resume ID "msg"` is refused with zero requests, records no mask and names `resume --context` and `handoff`; `handoff ID "msg"` under a 4096-byte cap succeeds with one request within the cap. (Before 0032 the refusal was shown under 4096 bytes; that continuation is now sent with the result masked.)
- [x] **Record content, retention on and off.** The one request is one user message: the record, then the prompt. It holds the standing prompt and delivered steering verbatim, the confirmed read, `changed "src.txt"`, the unknown write with the exact wording and the ending note, and the latest answer; it holds neither the saved read result (stored in the retained case) nor arguments nor earlier answers. No handler from the source runs again. stderr shows `handoff_of=` with the record size and the unknown effect.
- [x] **History integrity.** Every row of every table present before the handoff is still present unchanged after it, and the source transcript is unchanged. The source can still be continued under the full cap and sends its retained read result. The new conversation is listed and `history` shows `handoff_of=` and `snapshot_bytes=`. After the source gained another turn, continuing the new conversation in a new process sends the stored record unchanged, then its first answer and the new prompt.
- [ ] **Tools.** A handoff offers all local tools without a flag; the record does not mention any legacy grant of the source.
- [x] **Refusals.** Over the limit (sizes in the message), unknown ID, other workspace, other model and `--ephemeral` exit 1 with zero requests and an unchanged listing; a missing prompt or target exits 2. A source blocked in a model request is refused naming its run and `steer`.
- [x] **Request-ID dedupe.** Resending a handoff (with a prefix of the source ID) reports the original run and sends nothing; the same ID for another prompt, a continuation or a new prompt is refused.
- [x] **Store.** The record matches its fixed format exactly for a retained, steered, cancelled run and a later turn, without reply text, arguments, results, the partial answer or undelivered steering, and its sizes account for every part; a handoff of a handoff quotes the earlier record; a held source lock and an unsettled delegated child are refused with nothing recorded; request targets deduplicate; a version 6 store migrates without changing data.

### Non-goals

- In-place checkpoints and compaction ([0011](#context-management-experiment-0011) measured compaction as more expensive for cached upstreams). Automatic masking with recall at the cap came later, in [0032](#context-masking-and-recall-0032).
- A model-written summary or any extra paid model request.
- Keeping the N most recent turns verbatim, choosing turns or editing the record.
- Token-based accounting; the cap stays a byte count.
- Terminal UI integration, a `/context` or `/handoff` command, or picking the conversation from a list.
- Rebuilding delivered child notices into the record or into continuations.

### Decisions

The consequential choices were resolved by the user's direction for this gap: explicit commands only, no automatic compaction, no model-written summary, no paid extra calls and no silent truncation. Choices the direction left open:

1. **A flag on `resume`.** `resume --context ID` sits with the other offline `resume` forms and mirrors `history --path PATH`. It takes only `--max-context-bytes`.
2. **Snapshot storage for the record.** The record is stored in the same transcript-side table as follow-up snapshots. It is not tied to side runs: continuation already sends any run's stored snapshot before its prompt, so the new conversation resends the record byte for byte without new reconstruction code.
3. **The link lives on the conversation** (`conversations.handoff_of`, migration 7), since a handoff is a property of the new conversation; request deduplication reads it to recognise a resent handoff.
4. **Same binding by default.** Another endpoint or upstream is refused. Only an explicit model choice on the handoff can switch models ([0027](0002-configuration-and-models.md#configuration-and-model-selection-0027)); settings defaults never redirect saved prompts.
5. **The source's lock is held during acceptance.** It serializes the handoff against a new run of the source, and a held lock means a live owner: a running turn, or a finished root still draining its children.
6. **Earlier context is quoted.** A turn that was sent with a handoff record or follow-up snapshot has it quoted verbatim, so a chain of handoffs never loses the first standing instructions. Its size is reported separately.
7. **Notices of terminal parents.** Notices that a terminal parent never received stay undelivered for good; they do not block a handoff (refusing would be a permanent dead end), and like continuations the record does not carry them.

Proof: [CLI headroom, dead end, record content with retention on and off, integrity, agent-run tools, refusals, live source and dedupe](../../cmd/callosum/handoff_test.go); [continuation and handoff as agent runs through the runtime directly](../../internal/runtime/workspace_test.go) (`TestContinuationAndHandoffAreAgentRuns`); [over-limit continuation guidance](../../cmd/callosum/recovery_test.go) (`TestContinuationRefusals`); [record format, omissions, sizes, chained handoffs, held and delegating sources, request targets and migration of a version 6 store](../../internal/history/handoff_test.go).

---

## Context masking and recall (0032)

**Status:** Accepted; implemented · **Milestone:** M6 · Everyday use (P0 "Resume without losing the evidence or hitting a dead end")

A coding conversation with a few large tool results fills the continuation cap of [0009](#continue-a-conversation-0009) quickly: four 64 KiB results are the whole default budget. Today the next `resume ID "msg"` is refused and the user must hand off ([0025](#context-headroom-and-handoff-0025)), and inside one run nothing bounds the context at all. This spec lets a durable run keep going: when the model context would exceed the cap, Callosum masks older large tool results in the model context and gives the model a `context_recall` tool that reads any masked original back in bounded pages. Evidence: [context management experiment](#context-management-experiment-0011) (compaction costs 74 to 157% more on a warm cache; recall returns the recorded result exactly), [context editing](../research/context-editing.md) (masking with recall is the baseline to keep; cache break-even; an edit is an event at the request-build boundary), [daily parity research](../research/axon-daily-parity.md), Axon `b2a3713` (`docs/configuration.md` Collapsing, `internal/compact/recall.go`, `internal/session/context.go`), [connected history](../adr/0005-connected-work-history.md).

### Contract

#### When

- **Only under pressure.** Before each model request of a durable run (new prompt, continuation or handoff, and delegated children), Callosum counts the context as the cap counts it. While it is at most `--max-context-bytes` (model default, maximum 4194304), nothing changes: the request is byte for byte what it was before this spec, and `context_recall` is not offered. A conversation that never reaches the cap is never touched.
- **One batch.** When the context exceeds the cap, eligible results are masked oldest first until the context is at most three quarters of the cap, or none is left. Masking below the cap, rather than just to it, makes the next mask a later event, so a warm provider cache is invalidated once per batch and not once per request.
- **No extra model request.** Masking is computed by Callosum from sizes alone. No model writes a summary. Only when masks cannot make a live request fit does Callosum compact answered batches.

#### What

- **Eligible:** the text of a tool result that the model has already been sent, is at least 2048 bytes, and in an earlier turn is a retained, confirmed result. Results of the reply the model has not answered yet (the newest batch) are masked only as described under *Newest batch*.
- **Never masked:** user prompts, steering, handoff records and follow-up snapshots, project guidance, delivered child notices, assistant text, tool calls and their arguments, and the fixed markers for calls that are unknown, not started or refused. Every tool call keeps exactly one result in call order; a masked result is still that call's result, with its error flag.
- **The mask** replaces the result text with one fixed line naming the tool, the original size, safe metadata Callosum already records (changed path, exit code or shell status), whether it was an error, the handle and how to recall it.
- **A mask is an event, not a mutation.** It is recorded with the model request that first sends it, before that request is sent. The stored result, reply and operation rows never change. Once recorded, the result stays masked in every later request and every later run of the conversation, including after a restart or a larger cap, so the sent prefix stays stable.
- **Handle.** The handle is the operation ID of the masked result, as shown by `history RUN_ID`. It never changes.

#### Newest batch

- **Never silently over the cap.** If the context still exceeds the cap after the batch above, Callosum masks results of the newest batch in call order until the context is at most the cap (not three quarters). Only payloads are eligible: the output of a call the tool handler ran, at least 2048 bytes. Recalled pages, delegation results, and the markers of refused, not started, cancelled or unknown calls are never masked here. The mask is the same line with a handle; the model reads the original with `context_recall`, which runs nothing again. The mask is recorded with the request like any other.
- **Automatic recovery (#40).** If masking is insufficient during a run, summarize earlier answered tool batches from that run, retaining names, error flags, effect details and recall handles. Keep the latest exchange, user messages and any batch with unknown effects intact. Never rewrite saved history or repeat tool dispatch.
- **Explicit failure.** If the context still exceeds the cap, the run fails with a limit (`callosum: limit: the next request would carry N bytes of context, over the context limit of L bytes, ...`) before that request is recorded or sent. Operations already recorded stay settled with their results unchanged; nothing is masked or recorded for the unsent request. A recalled page in the newest batch is never masked, because masking it would only invite the same recall again.

#### Recall

- `context_recall {"handle": H, "offset"?: N}` returns one page of the original result: a header line `[Callosum recall: handle=H tool=T offset=N bytes=B total_bytes=S next_offset=M]` (or `end=true` on the last page), a newline, then the original bytes from `N`, at most 16384 and cut on a UTF-8 boundary. The pages of a result concatenate to exactly the recorded result.
- **Scope.** A handle resolves only among the results masked in the calling run's own model context. Results of another conversation, of a parent or child run, results that are not masked, and unknown handles are answered with an error and no content. A run without retained payloads has nothing to recall after it ends: its turn is sent as a summary as before.
- **Authority.** The tool reads no workspace state and returns only bytes that the run's context would have carried without masking, so it is offered whenever the context holds a mask, from that request on: beside the workspace tools in an agent run, and alone in a text-only durable run. It never reaches a tool handler. It grants nothing else. A recall is an ordinary tool call: it counts toward the run's call limits, is recorded as an operation and shown as progress.
- **No recursive expansion.** A recalled page is plain text; handles inside it are not expanded. A page can itself be masked later, but gets no handle of its own: its mask names the original handle and offset. Recall never returns a mask.

#### Limits that remain

- A continuation whose context still exceeds the cap after everything eligible is masked is refused before acceptance, as in 0009 and 0025, with nothing sent and no mask recorded.
- Inside a run no request exceeds the cap: when even masking the newest batch's payloads cannot make it fit, the run fails before the request (see *Newest batch*).
- Ephemeral runs, side questions and contextual follow-ups are unchanged.

### Progress and failure

- A request that masks prints `context_masked request=ID results=K bytes=B context_bytes=N limit=L headroom=H` on stderr: the results newly masked, the original bytes hidden, and the context after masking. Text and payloads are never shown.
- `resume --context ID` counts masks as sent: each turn line ends `masked=M`, and the first line adds `masked=M masked_bytes=B`. When the earlier turns are at or over the limit it says how many results the next continuation would mask and the headroom after that, or, when masking cannot make room, names the handoff as before.
- `history RUN_ID` shows `masked_by=REQUEST` on the call line of a masked result.
- In the interactive terminal, `context_masked` appears as a notice, `/context [ID]` shows the `resume --context` view of the current conversation (or ID) under the default cap, and `/handoff PROMPT` starts a new conversation from a handoff record of the current one.
- If the mask cannot be recorded the request is not sent and the run stops as for any work history failure. A crash after the record and before the request leaves the mask recorded; the next run sends it.
- Cancelling changes nothing here: a recall in flight returns no workspace effect.

### Acceptance cases

Real child processes, a temporary store and a scripted loopback Soma provider; no live model or timing sleeps.

- [x] **Warm history untouched.** A retained history one byte within its cap is sent with every result in full, the same tools, no mask record and no `context_recall`; in the CLI proof the first two turns print no `context_masked` and no request offers the tool.
- [x] **Shrinking headroom, mask and recall.** Three turns each read a 20 KB file under a 50000-byte cap. `resume --context` shows `headroom=` shrinking after turns 1 and 2. In turn 3 the request that would exceed the cap masks the two older results in one batch, prints `context_masked ... results=2` with the sent `context_bytes=` and `headroom=`, and keeps the newest result and the standing prompt. In a new process the scripted model pages through the first result with `context_recall`; the pages equal the result originally sent. In the runtime tests a 44 KB multi-byte result is read back in three pages cut on rune boundaries, and steering and every call/result pair are still sent.
- [x] **In-run pressure.** Within one run of three 5 KB reads under 8000 bytes, each request masks only results the model has already answered, and the tool appears with the first mask.
- [x] **Resume.** After the store is reopened the recorded mask is sent again and not recorded again; the stored result, operation and reply-call rows are unchanged; `history` shows `masked_by=`; a version 7 store migrates to version 10 without changing data. A run stopped after its masking request was recorded and before it was sent leaves the mask recorded, and the next run sends it and can recall the original.
- [x] **Scope and bounds.** An unknown handle, the handle of another conversation in the same store, an offset inside a rune or at the end, and the operation ID of a recalled page are answered with an error and no content; a page never exceeds 16384 bytes; a recalled page masked later names the original handle and offset. The store refuses a mask of an operation of another conversation, an unknown or unsettled operation, a second mask of one result and a mask without a size, recording neither mask nor request. A run without retention recalls from memory and stores no payload; its turn is later sent as a summary without a mask or the tool.
- [x] **Newest batch over the cap.** Two 12 KB reads in one reply under 20000 bytes: the next request masks the first, unseen result in call order, keeps the second and the steering that arrived with the batch, offers `context_recall` beside the workspace tools, and stays within the cap; the recalled page equals the recorded original and the handler is not called again. Against the real store the mask of the newest batch is recorded, survives a restart and is recalled by a text-only run. Two recalled pages in one reply that cannot fit fail with a limit before the next request, with both recall operations settled and nothing masked.
- [x] **Unknown effects and refusal.** An unknown write keeps its exact marker and error flag beside masked results; a context that cannot fit after masking is refused with the number of results masking would hide, nothing sent and no mask recorded, at the runtime check and in the CLI. A mask record that cannot be saved sends nothing.

### Non-goals

- Compaction, model-written summaries or checkpoints, and any extra model request ([0011](#context-management-experiment-0011)).
- Masking before the cap is reached, a percentage threshold, or a setting to tune or disable masking.
- Agent-directed masking or unmasking; token-based accounting.
- Recalling results of runs that did not retain context after they ended, or anything from another conversation.
- Masking assistant text, prompts or steering to make room.

### Decisions

The user's direction for this gap fixed the consequential choices: automatic, at budget pressure only, no eager compaction of warm history, no extra model call, explicit stable handles, bounded paged retrieval, no recursive expansion, originals immutable. Choices the direction left open:

1. **Pressure is the existing cap.** The byte cap is already Callosum's stand-in for the window, so no second threshold is introduced; the low-water mark of three quarters only batches.
2. **Masks are stored without payloads** in their own table (migration 10, `0010_context_masks.sql`, shared with the jobs and Code Mode migrations; see [0034](#storage-integration-0034)), keyed by the masked operation and naming the request that first sent the mask. Insertion checks that the operation belongs to the masking run's conversation.
3. **`context_recall` is offered only once a mask exists.** Offering it always would change every tool request of conversations that never need it.
4. **Offered in text-only runs too.** A text-only durable run of a masked conversation would otherwise carry masks it cannot read. Recall reads the conversation's own retained context, not the workspace.
5. **Pages are raw text under a header line,** not JSON, so that a page is exactly the recorded bytes and costs no escaping.
6. **Where it lives.** The policy and the recall operation are in `internal/inference`, mask storage and scoping in `internal/history`, and the headless runtime (`internal/runtime`) records masks with each request, rebuilds earlier turns with them and plans the relief its context view reports. Each is tested there without the command. `cmd/callosum` and the interactive terminal only parse `--max-context-bytes` and print.
7. **A mask is permanent for the conversation.** Raising the cap later does not unmask: the sent prefix stays stable, and the model can recall. There is no unmask operation.

### Limits

- Pressure is measured in bytes against `--max-context-bytes`, not in tokens against the model's window.
- A turn of a run without `--retain-context` has nothing to mask or recall after the run ends.
- Inside a run, a newest batch whose recalled pages, small results or markers alone exceed the cap ends the run with a limit failure; the model cannot shrink a page. A cap below about 17 KB cannot carry one recalled page.
- Recall calls count toward the run's request and call limits.
- There is no setting to disable masking or tune its 2048-byte, three-quarter and 16384-byte constants.
- Assistant text, prompts and steering are never masked, so a conversation made of long text still needs a handoff.

Proof: [headless runtime: masks recorded across runs, recall of the stored original, context view, refusal masking cannot relieve](../../internal/runtime/masking_test.go); [policy, masks, recall pages, in-run pressure, refusal, measuring and planning](../../internal/inference/masking_test.go); [runtime and real store together: restart, recall of the stored original, foreign conversation, stop after the mask record, no retention](../../internal/inference/masking_store_test.go); [mask storage, immutability of originals, scope and migration of a version 7 store](../../internal/history/masks_test.go); [scripted command line: shrinking headroom, `context_masked`, `resume --context`, `history`, recall in a new process](../../cmd/callosum/masking_test.go); [over-limit refusal after masking](../../cmd/callosum/handoff_test.go) (`TestOverLimitResumeIsNotADeadEnd`); [terminal `/context` and `/handoff`](../../cmd/callosum/session_inprocess_test.go) (`TestSessionContextAndHandoff`, and `TestContextAndHandoffInTerminal` in `terminal_test.go`).

---

## Storage integration (0034)

**Status:** Proposed · **Issue:** [#2](https://github.com/cheetahbyte/project-callosum/issues/2)

Three development branches each added a different history migration as schema version 8: background jobs (`callosum/daily-jobs`), Code Mode operation links (`callosum/daily-code-mode`) and context masks (`callosum/daily-recall`). A store written by one of them could not be opened by another, and opening it with a sequence that numbered the migrations differently would have run the wrong migration or failed partway. This spec fixes one sequence on `main` that every branch builds on, and defines what happens to a store any of them already wrote.

### The shared sequence

| Version | File | Source |
| --- | --- | --- |
| 8 | `0008_jobs.sql` | `624f92f:internal/history/migrations/0008_jobs.sql` |
| 9 | `0009_code_mode.sql` | `85283fc:internal/history/migrations/0008_code_mode.sql` |
| 10 | `0010_context_masks.sql` | `a7dc98d:internal/history/migrations/0008_context_masks.sql` |

The SQL is byte-for-byte what each branch shipped. Each file only adds schema and the three are independent, so their order changes no table definition. Later features take the next numbers from this sequence and never reuse one: assistants took `0011` ([0021](0009-assistants.md#persistent-assistants-0021)). This change adds only the schema and regenerated sqlc code. The features that use it stay on their branches.

### Behavior and acceptance

- **Fresh store.** `history.Open` creates the store with `jobs`, `operations.parent_id` and `context_masks` (version 10 here; later migrations follow).
- **Upgrade from main (version 7 or earlier).** The migrations run in order, one transaction each, as before. The upgraded schema is identical to a fresh store's schema, and every saved row and column keeps its value. Earlier runs still read back, and their conversations can still be continued.
- **A store at version 8 is identified before anything is written.** Its full schema, including the SQL text of every table and index, is compared with the schema that versions 1 to 7 plus each of the three migrations would produce. The schema has to match one of the three exactly.
  - It holds `0008_jobs.sql`, as on `main`: versions 9 and 10 run as usual.
  - It holds the Code Mode or context-mask migration: the two migrations it lacks run in one transaction. Before committing, the transaction checks that the result matches a fresh version 10 schema exactly, then sets version 10. Every existing row is kept: jobs, `parent_id` links and context masks of the branch included.
  - Anything else (no new schema, two branch schemas at once, an edited table, an unknown extra table) is refused with `ErrDiverged` before any write. The file is not changed and nothing is guessed.
- **A reconciliation that would not reach the shared schema rolls back.** The store stays at version 8 with its schema and data unchanged, and `ErrDiverged` is returned.
- **Older builds.** A branch build that opens a store at version 9 or 10 refuses it with `ErrUnsupported`, as for any newer store. It never rewrites the store.

### Non-goals and gaps

- Versions 9 and 10 are assumed to come from this sequence. No branch shipped a migration at those numbers. A future branch that does must coordinate in an issue first.
- The schema comparison is exact. A version 8 store whose earlier tables SQLite stored with different text would be refused rather than reconciled. That fails closed and loses nothing.
- No downgrade. Copy the store before opening it with a newer build if you need a branch build to read it again.
- Only the schema is reconciled. Jobs, Code Mode and context masks are implemented on their branches.

### Proof

Run directly against `internal/history` with synthetic fixtures (`internal/history/migration_test.go`):

- `TestFreshStoreHasJobsCodeModeAndContextMasks`
- `TestVersionSevenStoreUpgradesToSharedSchemaWithHistoryIntact`: a saved agent run with a request and operations. Afterwards its schema equals a fresh store's, the column dump before and after matches, the run reads back and its conversation can be continued.
- `TestBranchVersionEightStoreReconcilesKeepingItsRows`: one store per branch, each holding a row of its own schema (a job, a `parent_id` link, a context mask). It reaches version 10 with the fresh schema, keeps all data and stays stable when reopened.
- `TestUnknownVersionEightStoreIsRefusedUnchanged`: five divergent schemas, each refused with `ErrDiverged` and left byte-for-byte identical.
- `TestReconciliationThatMissesTheSharedSchemaRollsBack`: migrations whose order matters fail the check before commit. The version, schema and data stay unchanged.

Disabling the check before commit, or the version 8 identification, makes these tests fail.

---

## Feedback journal (0094)

**Status:** Accepted · [#28](https://github.com/cheetahbyte/project-callosum/issues/28)

Today, finding a recurring roadblock means rereading sessions. With this feature, an agent records one when it happens, and the user later goes from the entry straight to the session.

At `bd8a336`, the runtime adds conversation-scoped tools like [`ask_user`](0001-execution-and-recovery.md#interactive-questions-0082) in [its tool wrapper](../../internal/inference/questions.go). [Work history](../../GLOSSARY.md#communication-and-knowledge) already links runs to their conversation. Saved work is read through `callosum read` ([README](../../README.md)).

### What the user sees

Every agent run, including a delegated one, offers `report_feedback`. Only `problem` is required. `kind` is `agent` (default: the agent itself was blocked) or `user` (the agent observed the user hitting a roadblock). `workaround` and `suggestion` are optional plain text. Arguments never include IDs.

Example call: `{"problem": "go test ./... times out in the sandbox", "workaround": "ran the package tests separately"}`. The tool returns `recorded` and the run continues. Reporting never stops, pauses or retries work.

The runtime fills in the time, the conversation, the run, the delegating root run when there is one, the workspace and the assistant if present. `callosum read feedback` lists entries newest first as versioned JSON. Each entry links to its conversation and run, which open with existing reads (`read conversation`, `read run`). Desktop shows the same list. Selecting an entry opens its session, read-only if the [workspace was retired](0008-computers-and-workspaces.md#workspace-cleanup-0091). A session the user has removed still shows the entry, marked "session unavailable".

### Constraints

- Store entries in the runtime's existing database as an append-only journal. They survive restart and reload, with or without a client attached.
- Ephemeral runs: the tool returns `not recorded: ephemeral run` and writes nothing to disk. Never fall back to a saved location.
- Bound each field and refuse empty `problem` with a validation error the model sees. The tool description forbids secrets, prompts or file contents. Never attach transcripts, credentials or command output automatically.
- If the write fails, the run continues and the tool returns the failure. Cancelling the run before the write commits leaves no entry. After the write commits, the entry stays.
- Never trigger a model request, transcript analysis, issue creation, notification or memory write. Never inject journal entries into future model context. Existing tool-history retention rules still apply to the call itself.

### Non-goals

Deduplication, clustering, automatic triage, editing entries, filing GitHub issues, syncing to other runtimes and [assistant memory](0009-assistants.md#assistant-files-0070).

### Acceptance checks

Test the underlying reads and writes through direct runtime calls with a scripted model and no credentials. Check the CLI and desktop separately.

1. A saved run calls `report_feedback` with only `problem`. Restart the runtime. `read feedback` returns one `agent` entry with the correct conversation, run and workspace. `read conversation` opens it.
2. A delegated worker reports `kind: user` with a workaround and a suggestion. The entry names the worker run, the root run and the parent conversation.
3. An ephemeral run reports a problem. The tool says it was not recorded, and the journal and the database files are unchanged.
4. An empty `problem` and an oversized field are refused, and the run continues. A write failure that is injected on purpose is reported to the model, and the run completes.
5. The scripted model counts zero extra requests. No issue, memory or notification is produced.
6. Desktop: report from a session, reload the app, and open the session from the entry.

### Decision

Use one journal per runtime with a workspace filter. Tooling failures can recur across projects, and a standalone assistant chat has no project.

## Background notification origin

Queued background notifications retain their origin after restart. Saved turns and handoff records label them as notifications, not user prompts. Earlier unmarked turns remain unchanged; text alone cannot establish origin.

## Explicit context checkpoints

Manual compaction supersedes the earlier exclusion of checkpoints. A successful request saves a smaller model-written summary through the latest settled turn. Future requests use this summary plus newer turns. Keep original history readable. Refuse concurrent work, preserve unknown effects with a warning to verify before retrying and never replay earlier calls. Cancellation or an incomplete summary must not replace the previous context. Handoff instead starts a linked conversation without modifying the source. See [runtime checks](../../internal/runtime/transfer_test.go).
