# 0012 — Side questions during active work

**Status:** Accepted; implemented · **Milestone:** M3.1

While a durable execution is working, ask its agent a separate text-only question from another terminal and get the answer right away. The primary execution keeps running: it does not wait, see the question or change. See the [roadmap](../roadmap.md), [execution ownership](../adr/0003-execution-ownership.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [recovery](0010-recovery.md).

## Contract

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

## Visible behavior

The answer streams to stdout. stderr shows `conversation=... run=...`, then `side_of=RUN_ID`, then the usual run report. A refusal names the reason and ends with `nothing was sent` (exit 1; usage errors exit 2). `history SIDE_RUN` shows `side_of=` and the shared `agent=`; other runs show `side_of=none`. The side conversation appears in `resume` and can be continued explicitly like any conversation; that continuation is not linked to the primary.

## Acceptance cases

Run real child processes with a loopback provider. Synchronize with gates on provider requests, not sleeps.

- [x] **Concurrent answer.** While the primary (an agent run started without flags) is blocked inside a model request, `ask` completes with exit 0. The side request contains only the question and no tools. Then the primary is released and completes with its own answer; its request never contains the question.
- [x] **Isolation in history.** The side run is in another conversation, shares the primary's agent ID, records `side_of` and no grant, and the primary's transcript excludes the question.
- [ ] **Refusals send nothing.** A finished run, an unknown run, another workspace, a different model, a request ID already used by another command, the removed grant flags, and context, retention or ephemeral flags are refused before any request.
- [x] **Dedupe.** Resending an accepted `ask` request ID after the primary finished reports the original side run without a request.
- [x] **Cancellation.** Interrupting a blocked `ask` stops only the side run (`cancelled`, exit 130); the primary then completes.

## Non-goals

- answering from the primary's progress or context (inspect progress with `history RUN_ID`)
- steering, redirecting or stopping the primary
- delegation, automatic continuation, or answers injected into the primary
- tools for side questions
- a daemon, IPC to the owning process or multiple clients
- `--ephemeral` side questions

## Decisions

1. **New conversation, not a turn of the primary's.** The primary holds its conversation lock for the whole run, and its continuation context is rebuilt from its conversation. A separate conversation gives independent ownership and keeps the question out of the primary's context without new locking.
2. **Liveness from the owner lock, at acceptance only.** The same non-blocking probe as `history` decides "active", before the side run is accepted and outside its transaction. If the primary finishes in that gap, or is dead while a newer turn holds its conversation lock before recording recovery, the side question is still accepted. Both windows are milliseconds; the only consequence is a side answer linked to a run that has already ended.
3. **Agent identity by copy.** The side run records the primary's agent ID. There is no agent registry yet; this is attribution, not shared memory.
4. **Question only.** A separate context means no primary context. Progress questions are served deterministically by `history`; answering from live progress needs IPC and is deferred.
5. **Run IDs resolve store-wide,** like `history RUN_ID`, then the workspace is checked. A prefix can therefore be ambiguous because of a run in another workspace; use more characters.

These choices were made under the user's instruction to pick the simplest coherent CLI after M2; no open question blocked acceptance.

Proof: [CLI concurrent answer, isolation, dedupe, refusals and cancellation](../../cmd/callosum/ask_test.go) with real child processes and gated loopback requests; [`ask` while the workspace is busy](../../internal/runtime/workspace_test.go) through the runtime directly; [migration of an earlier store](../../internal/history/recovery_test.go).
