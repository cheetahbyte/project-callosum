# 0008 — Connected work history

**Status:** Accepted; first slice implemented ([plan](../plans/2026-12-20-work-history.md)) · **Milestone:** M2.3

Run an ordinary durable terminal execution, exit, and inspect it later by run ID. See what started it, which agent ran it, each model request and its usage, each tool operation and its dispatch decision and outcome, which files changed, and which effects remain unknown. For any changed file, find the run and instruction responsible. See the [roadmap](../roadmap.md), [evidence and M1 gaps](../research/work-history.md), [connected work history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), [recovery](../adr/0009-recovery.md) and [trusted agents](../adr/0011-trusted-agents.md). ADR 0011 superseded [authority](../adr/0010-authority.md): new runs record no grant.

[Storage](0006-storage.md) (M2.1) owns the data directory, database, migrations and durability settings. [Conversations](0007-conversations.md) (M2.2) owns message text and reopening. The retention of tool payloads for [context reconstruction](0009-context-resume.md) is a separate choice; do not duplicate them in work history. [Recovery](0010-recovery.md) (M2.5) owns reconciliation and resumption. This spec owns the records that link them and the guarantees those two specs rely on.

## Contract

- **Durable by default.** Without `--ephemeral`, a run records work history in the installation's SQLite database. With `--ephemeral`, the run must not create or open the data directory or store, on success or on failure. If the store can't be opened or migrated, fail before the first model request with a safe message. Never fall back silently to ephemeral. Use the [0006](0006-storage.md) store. Don't add another one.
- **Records and links.** Each record has a 128-bit random ID and a per-run sequence number.
  - **Run:** its initiator kind and instruction reference (the M2.2 message ID once it exists, otherwise none). Also a temporary agent ID, the runtime instance ID, the computer (local), the workspace (resolved absolute root), the provider, upstream and model, its current state and a terminal outcome that never changes once set.
  - **Legacy grant:** runs saved before ADR 0011 have one each, recording the mode (none, read-only, allow-write, allow-native), the scope, the granter, the duration and the time; delegated children also record their mode. New runs record none: because operations and delegations reference a grants row, a new run stores a placeholder row with an empty granter, which never reads as a grant. The schema is unchanged and no migration rewrites stored grants.
  - **Model request:** its run, its number, the time it started, its outcome, the upstream outcome (not dispatched, reported or unknown), its finish reason and provider-reported usage per category. A missing value is stored as missing, never as zero.
  - **Tool operation:** the request whose reply proposed it, the model call ID (so M2.2 can pair it), the tool name, the dispatch decision (allowed or rejected), and the time it started and settled. It also records its outcome (ok, error, rejected, cancelled) and its effect (none, confirmed, unknown or untracked). Legacy operations may also show `denied` as decision and outcome, with their grant ID.
  - **Workspace change:** the operation, the workspace-relative path, whether the file was created or replaced, the SHA-256 digest and size of the content before (absent when the file was created) and after.
- **No payloads in the operational history.** The prompt and the final answer belong to the conversation transcript ([0007](0007-conversations.md)) and are kept there only; operational records refer to them by reference and never copy them. Don't store prompt or answer text, tool arguments, file contents, shell commands or output, headers, credentials or provider error bodies. Store paths, digests, sizes, exit codes, safe failure categories and bounded messages that Callosum wrote itself. Work history can't contain what it never stored. That matters because SQLite deletion does not reliably erase data (see research).
- **Intent and atomicity.** Each step below is one transaction, committed with WAL and `synchronous=FULL` before the next step runs:
  1. The accepted message and run with its bindings, before the first model request.
  2. A model request marked dispatching, before it is sent.
  3. An operation intent with its dispatch decision and, for a write, the expected before digest when known, before the handler runs.
  4. The operation's confirmation with its workspace change and the run's counters.
  5. The terminal outcome.

  If a write before dispatch fails, don't dispatch that action. Stop the run with a store failure, and leave confirmed records as they are. A missing confirmation leaves the operation's effect unknown. It must never read as failed or as no effect.
- **Effect classification.** Rejected, legacy denied and cancelled-before-dispatch operations have no effect. A confirmed `write` or `edit` has a confirmed effect and a workspace change. A call cancelled while its handler runs has an unknown effect, for every tool. A `write` or `edit` that breaks after the handler starts also has an unknown effect unless the target digest is unchanged. Shell records its exit status when known; for a settled shell call without an unknown effect, workspace effects are **untracked**, not none.
- **Inspection.** Show a run by ID in sequence order: run, legacy grant (if stored), requests, operations, changes and outcome. The run line shows `tools=agent` for an agent run and `tools=none` for a text-only run. A stored grant shows as a `legacy_grant ID mode=…` line, and its operations and child links name it with `legacy_grant=`; new runs show no grant. Show which runs changed a given workspace path. Inspection works in a new process after a restart without showing transcript payloads. It shows derived call states, liveness and the recorded recovery decision, if any. An unfinished run without a recovery decision shows **incomplete record**. Inspection neither records a recovery nor resumes anything.

## Failure and cancellation

Cancellation follows [0002](0002-agent-execution.md). `Cancel` commits accepted cancellation; a failed commit poisons the store. A store failure ends the run with a safe category. If the terminal outcome cannot be saved, inspection shows an incomplete record until recovery, not success. Later or duplicate stops never rewrite a stored terminal outcome.

## Acceptance cases

Use a scripted provider, a temporary data directory, a disposable workspace and an injectable store fault. Make no live model calls and use no sleeps.

- [x] **Linked round trip.** In a run started without flags, script a read, an edit and a shell test, then a final answer. Reopen the store from a new process. Assert one run with its agent, no grant, workspace root and instruction reference. Assert the requests with usage as reported (present, zero and missing kept distinct), the operations with call IDs and allowed decisions in order, and one change whose after digest matches the file on disk. Assert the shell operation is marked untracked. A path query for the edited file returns this run.
- [ ] **Dispatch recorded.** Request a path outside the workspace and an unoffered tool. Assert two rejected decisions with no effect and no grant. Open a store saved before ADR 0011 and assert `history` still shows its grant, its denied decision and its children's modes as legacy records.
- [x] **Intent before dispatch.** Fail the operation intent write. Assert the handler never ran, the file is unchanged, and the run failed for a store reason. Fail the request intent write. Assert zero provider requests.
- [x] **Unknown, not failed.** Kill the process (or inject a fault) after an edit handler returns and before its confirmation commits. Reopen and assert the operation's effect is unknown, earlier confirmations are intact, the run shows an incomplete record, and the edit was not repeated. Separately, cancel while an edit handler is blocked after its rename. Assert the effect is unknown, not none.
- [x] **Secret minimization.** Put sentinel secrets in the prompt, file contents, edit arguments, shell commands and output, and in provider error text. Assert that the prompt sentinel appears only in the transcript and in no operational record. Assert that none of the other sentinels appear anywhere in the data directory, including the WAL and any managed files.
- [x] **Ephemeral leaves nothing.** Run `--ephemeral` successful and failing runs with tools. Assert that no data directory, database or WAL file is created.

## Non-goals

Storing or displaying conversation text and reopening a conversation (M2.2). Reconciling unknown effects, resumption and restart dispositions (M2.5). Content snapshots, restoring intermediate states, branching, and attributing shell changes or outside edits. Delegation, remote computers and multi-client access. Retention, export and deletion tooling. A table, ORM or event-sourcing framework: use plain SQL with versioned forward migrations. Search over history.

## Decisions and proof

1. **Inspection commands:** `callosum history RUN_ID` and `callosum history --path PATH`, a read-only subcommand that needs no model credentials.
2. **Shell fingerprint:** deferred. Shell effects are recorded as untracked.
3. **Outside paths are invalid arguments.** A file-tool path that leaves the workspace lexically (absolute or `..`) is rejected before dispatch. Before ADR 0011 it was recorded as denied; those records stay. An escape that only the confined filesystem root detects, such as a symlink, stays a handler error.
4. **A write or edit that returned an error** has no effect only when the target's digest is unchanged; otherwise its effect is unknown. A cancelled write or edit, or one whose digests could not be computed, has an unknown effect.
5. **Continuation** (`resume ID "prompt"`) is a new agent run with all local tools and records no grant. Every earlier turn is model input, with a Callosum ending note for each non-completed turn. `--retain-context` stores replies, tool arguments and results transcript-side only; otherwise [continuation](0009-context-resume.md) uses safe summaries of earlier calls. Before dispatch it reports earlier operations whose effect is unknown.
6. **Accepted cancellation** is a durable fact (`Cancel`), not best-effort stopping. [Recovery](0010-recovery.md) records `interrupted` or `stopped` for a dead unfinished run without rewriting its outcome or operations. It never reruns anything.

Proof: request and operation intent ordering and store faults in `internal/inference/durable_test.go`. Records, runs without a grant, migration from schema version 1 and transcript separation in `internal/history/work_test.go`. Legacy grants, denied operations and child modes read back in `internal/history/delegation_test.go` (`TestLegacyGrantRowsStayReadable`). Outside paths rejected without dispatch through the runtime directly in `internal/runtime/run_test.go` (`TestOutsidePathIsRejectedNotDispatched`). Round trip from a new process, rejected decisions without a grant, legacy grants shown by `history`, a real crash before confirmation, cancellation after a completed edit, secret scans and ephemeral runs in `cmd/callosum/work_test.go`. The cancellation case blocks a wrapper after the real edit returns, not the handler between its rename and its return.
