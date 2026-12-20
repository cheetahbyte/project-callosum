# 0013 — Contextual follow-ups and steering

**Status:** Accepted; implemented · **Milestone:** M3.2

While a durable execution is working, send its conversation an ordinary follow-up and get an answer that knows what the work is doing, without changing it. To change the work instead, steer it explicitly: the run takes the correction at its next safe boundary, and a reply based on the old objective cannot complete the revised work. Builds on [side questions](0012-side-questions.md); see the [roadmap](../roadmap.md), [run lifecycle](../adr/0006-run-lifecycle.md), [trusted agents](../adr/0011-trusted-agents.md) and [recovery](0010-recovery.md).

## Contract

```sh
callosum [--request-id ID] [--timeout 30m] [--max-context-bytes N] resume CONVERSATION "message"
callosum [--request-id ID] steer RUN_ID "message"
```

### Contextual follow-up

- **Routing.** `resume CONVERSATION "message"` checks, before acceptance, whether the conversation's latest run is live (unfinished, undecided, owner lock held; the same non-blocking probe as `ask`). If not, it is an ordinary continuation, unchanged. If it is, the message becomes a **contextual follow-up**: never steering, whatever it says.
- **Separate execution.** Like `ask`: a new tracked run in a new conversation with the same workspace, binding and agent, linked by `side_of=RUN_ID` with `side_kind=follow_up` (`ask` records `side_kind=question`). It is not an agent run, so it offers no tools and records no grant; this is not a permission ([ADR 0011](../adr/0011-trusted-agents.md) superseded the grant `none` of [ADR 0010](../adr/0010-authority.md)). `--retain-context` and the budget flags are refused while the conversation is live, before anything is sent, with a hint to drop them or to use `steer`.
- **Snapshot.** In its acceptance transaction the follow-up records a snapshot of the primary as committed at that moment, and the model receives the snapshot, then the message. The snapshot holds: the earlier turns of the primary's conversation (prompts, answers and the safe tool summary that continuations already use), the live run's objective (its prompt), its steering messages with their states, and its progress as metadata only (requests sent, and per operation: tool, decision, outcome, effect, changed path, shell status and exit code, or `in progress`). It never holds tool arguments, tool results, file contents, commands or output, or the live run's reply text, even for a run that retains context. It is capped at 32768 bytes: the oldest earlier turns are dropped first with a fixed omission note, then long texts are cut on a rune boundary with a fixed marker. `--max-context-bytes` bounds snapshot plus message as usual.
- **Non-interference.** The primary's lock is only probed; the follow-up writes short SQLite transactions and never waits for, signals or changes the primary. The message and answer never enter the primary's conversation or its later continuations.
- **Durability.** The snapshot is stored with the follow-up run, so continuing the follow-up conversation later rebuilds the same context. `history` shows `side_kind=follow_up snapshot_bytes=N`.
- **Idempotency, recovery, cancellation** as for `ask`. Resending the request ID after the primary finished reports the original follow-up and sends nothing.

### Steering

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

## Acceptance cases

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

## Non-goals

- interpreting ordinary messages as corrections, stops or progress questions
- steering a finished, recovered or remote run, or changing tools, model or limits by steering
- interrupting an in-flight request or tool to apply steering sooner
- live reply text or tool payloads in snapshots
- delegation (M3.3), a daemon or IPC to the owning process

## Decisions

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
