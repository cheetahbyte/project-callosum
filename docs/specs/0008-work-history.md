# 0008 — Connected work history

**Status:** Proposed · **Milestone:** M2.3

Run an ordinary durable terminal execution, exit, and inspect it later by run ID. See what started it, which agent ran it under which authority, each model request and its usage, each tool operation and its authority decision and outcome, which files changed, and which effects remain unknown. For any changed file, find the run and instruction responsible. See the [roadmap](../roadmap.md), [evidence and M1 gaps](../research/work-history.md), [connected work history](../adr/0005-connected-work-history.md), [local storage](../adr/0008-local-storage.md), [recovery](../adr/0009-recovery.md) and [authority](../adr/0010-authority.md).

[Storage](0006-storage.md) (M2.1) owns the data directory, database, migrations and durability settings. [Conversations](0007-conversations.md) (M2.2) owns message text and reopening. The retention of tool payloads for [context reconstruction](0009-context-resume.md) is a separate choice; do not duplicate them in work history. [Recovery](0010-recovery.md) (M2.5) owns reconciliation and resumption. This spec owns the records that link them and the guarantees those two specs rely on.

## Contract

- **Durable by default.** Without `--ephemeral`, a run records work history in the installation's SQLite database. With `--ephemeral`, the run must not create or open the data directory or store, on success or on failure. If the store can't be opened or migrated, fail before the first model request with a safe message. Never fall back silently to ephemeral. Use the [0006](0006-storage.md) store. Don't add another one.
- **Records and links.** Each record has a 128-bit random ID and a per-run sequence number.
  - **Run:** its initiator kind and instruction reference (the M2.2 message ID once it exists, otherwise none). Also a temporary agent ID, the runtime instance ID, the computer (local), the workspace (resolved absolute root), the provider, upstream and model, its current state and a terminal outcome that never changes once set.
  - **Grant:** one per run. It records the mode (none, read-only, allow-write, allow-native), the scope (the workspace root, or unrestricted for native), the granter (the OS user, through a CLI flag), the duration (this run) and the time. A native grant is marked as not bounded by the file-tool scope.
  - **Model request:** its run, its number, the time it started, its outcome, the upstream outcome (not dispatched, reported or unknown), its finish reason and provider-reported usage per category. A missing value is stored as missing, never as zero.
  - **Tool operation:** the request whose reply proposed it, the model call ID (so M2.2 can pair it), the tool name, the authority decision (allowed, denied or rejected) with the grant ID, and the time it started and settled. It also records its outcome (ok, error, rejected, denied, cancelled before dispatch) and its effect (none, confirmed, unknown or untracked).
  - **Workspace change:** the operation, the workspace-relative path, whether the file was created or replaced, the SHA-256 digest and size of the content before (absent when the file was created) and after.
- **No payloads in the operational history.** Don't store prompt or answer text, tool arguments, file contents, shell commands or output, headers, credentials or provider error bodies. Store paths, digests, sizes, exit codes, safe failure categories and bounded messages that Callosum wrote itself. Work history can't contain what it never stored. That matters because SQLite deletion does not reliably erase data (see research).
- **Intent and atomicity.** Each step below is one transaction, committed with WAL and `synchronous=FULL` before the next step runs:
  1. The accepted message and run with its grant and bindings, before the first model request.
  2. A model request marked dispatching, before it is sent.
  3. An operation intent with its authority decision and, for a write, the expected before digest when known, before the handler runs.
  4. The operation's confirmation with its workspace change and the run's counters.
  5. The terminal outcome.

  If a write before dispatch fails, don't dispatch that action. Stop the run with a store failure, and leave confirmed records as they are. A missing confirmation leaves the operation's effect unknown. It must never read as failed or as no effect.
- **Effect classification.** Rejected, denied and cancelled-before-dispatch operations have no effect. A confirmed `write` or `edit` has a confirmed effect and a workspace change. A `write` or `edit` that was cancelled or broke after the handler started has an unknown effect, whatever M1 reported. A shell operation records its exit status, and its workspace effects are recorded as **untracked**, not none.
- **Inspection.** Show a run by ID in sequence order: run, grant, requests, operations, changes and outcome. Show which runs changed a given workspace path. Inspection never needs the transcript, works in a new process after a restart, and labels a run that has no terminal outcome as **incomplete record**, not stopped. It neither reconciles nor resumes (M2.5).

## Failure and cancellation

Cancellation follows [0002](0002-agent-execution.md). History records the stopping and stopped states and, for each operation, whether it never started, settled or has an unknown effect. A store failure in the middle of a run is a run failure with a safe category. If the store fails while writing the terminal outcome, the next inspection shows an incomplete record, not success. Later or duplicate stops never rewrite a stored terminal outcome.

## Acceptance cases

Use a scripted provider, a temporary data directory, a disposable workspace and an injectable store fault. Make no live model calls and use no sleeps.

- [ ] **Linked round trip.** Script a read, an edit and a shell test, then a final answer. Reopen the store from a new process. Assert one run with its agent, grant (allow-native, marked unbounded), workspace root and instruction reference. Assert the requests with usage as reported (present, zero and missing kept distinct), the operations with call IDs and allowed decisions in order, and one change whose after digest matches the file on disk. Assert the shell operation is marked untracked. A path query for the edited file returns this run.
- [ ] **Authority recorded.** In allow-write mode, request a path outside the workspace and an unoffered tool. Assert one denied and one rejected decision, both with the grant ID and with no effect. Assert read-only and no-tools runs record their grant.
- [ ] **Intent before dispatch.** Fail the operation intent write. Assert the handler never ran, the file is unchanged, and the run failed for a store reason. Fail the request intent write. Assert zero provider requests.
- [ ] **Unknown, not failed.** Kill the process (or inject a fault) after an edit handler returns and before its confirmation commits. Reopen and assert the operation's effect is unknown, earlier confirmations are intact, the run shows an incomplete record, and the edit was not repeated. Separately, cancel while an edit handler is blocked after its rename. Assert the effect is unknown, not none.
- [ ] **Secret minimization.** Put sentinel secrets in the prompt, file contents, edit arguments, shell commands and output, and in provider error text. Assert none of them appear anywhere in the data directory, including the WAL and any managed files.
- [ ] **Ephemeral leaves nothing.** Run `--ephemeral` successful and failing runs with tools. Assert that no data directory, database or WAL file is created.

## Non-goals

Storing or displaying conversation text and reopening a conversation (M2.2). Reconciling unknown effects, resumption and restart dispositions (M2.5). Content snapshots, restoring intermediate states, branching, and attributing shell changes or outside edits. Approvals beyond the run-scoped CLI grant, delegation, remote computers and multi-client access. Retention, export and deletion tooling. A table, ORM or event-sourcing framework: use plain SQL with versioned forward migrations. Search over history.

## Open questions

1. **What should the inspection commands be called?** We recommend `callosum history RUN_ID` and `callosum history --path PATH`. They are a read-only subcommand, so the bare prompt form stays unchanged. The alternative is a `--inspect` flag on the main command, which would mix prompts and queries in one argument list. For example, `callosum --inspect README.md` is ambiguous.
2. **Should shell runs record a coarse workspace fingerprint?** One option is Git `HEAD` and the tree digest of the working directory, captured before and after each shell operation. We recommend deferring it. It would turn "untracked" into "changed or unchanged" for Git checkouts, but it costs a `git` invocation per command and still misses changes outside the workspace.
