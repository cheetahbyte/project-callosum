# 0025 — Context headroom and explicit handoff

**Status:** Accepted; implemented · **Milestone:** M6 · Everyday use (P0 "Resume without losing the evidence or hitting a dead end")

A long conversation reaches the continuation cap of [0009](0009-context-resume.md) and `resume ID "msg"` is refused with nothing sent. Today that is a dead end: the user cannot see how close they are, and the only advice is to start over. This spec lets the user see the headroom, and, when needed, start a new conversation explicitly from a deterministic record of the old one, without losing the standing instructions, the effects whose outcome is unknown or the latest working state, and without resending payloads the user chose not to retain. Evidence: [daily parity research](../research/axon-daily-parity.md) (P0 and acceptance scenario 2), [context management experiment](0011-context-management.md) (compaction measured and rejected for cached upstreams), [follow-ups and steering](0013-follow-ups-and-steering.md) (payload-free snapshots), [delegation](0014-delegation.md), [recovery](../adr/0009-recovery.md), [trusted agents](../adr/0011-trusted-agents.md).

## Contract

```sh
callosum [--max-context-bytes N] resume --context ID
callosum [WORK FLAGS] handoff ID "prompt"
```

### Headroom view

- **Offline and read-only.** `resume --context ID` (or a unique prefix) contacts no model, needs no Soma settings, records nothing and takes no flag other than `--max-context-bytes`. An unknown, foreign or unreadable conversation fails like `resume ID`, with exit 1.
- **Report.** The first line is `conversation=ID context_bytes=N limit=L headroom=H`. `N` is what a continuation sends for the earlier turns now, counted exactly as the cap counts it (every text block and tool argument), so a continuation with prompt `P` sends `N + len(P)`, plus any labeled [project guidance](0024-project-guidance.md), which counts separately against the cap. `L` is `--max-context-bytes` or 262144, and `H = max(L - N, 0)` is the largest prompt that still fits.
- **Per turn,** in order: `turn=K outcome=O bytes=B mode=retained|summary unknown=U`, where `mode` says whether the turn is sent with its exact replies, calls and results or as its answer with a labeled summary, and `U` counts its calls with an unknown effect. No prompt, answer or payload text is shown.
- **No room.** When `N >= L` a line says so plainly and names `callosum handoff ID "prompt"`. Since [0032](0032-context-masking-and-recall.md) the view also counts masked results, and names the handoff only when masking older tool results cannot make room. An unfinished turn gets a note that recovery may change its ending note by a few bytes, since the view itself recovers nothing.
- **Over-limit continuation.** The existing refusal of `resume ID "msg"` (still exit 1, `nothing was sent`) now also names `callosum resume --context ID` and `callosum handoff ID "prompt"`.

### Handoff

- **New conversation.** `handoff ID "prompt"` starts a new durable conversation in the same workspace and Soma binding (endpoint, upstream, model), unless an explicit `--model M` changes the new conversation’s model ([0027](0027-configuration-and-model-selection.md)). Its first run is sent one user message: the **handoff record** of conversation `ID`, then the prompt. The record is stored with that run (as follow-up snapshots are), so a later continuation of the new conversation sends the same bytes again from storage, not a rebuilt record.
- **The record** is built by Callosum, deterministically, from the committed rows of conversation `ID` inside the acceptance transaction. No model writes or edits it.
  - A fixed header naming the conversation and the number of turns. It states that assistant answers other than the latest (with their byte count), tool arguments, tool results and file contents are omitted, even where a run retained them; that the record is history only; that nothing from the earlier conversation will run again; and that the workspace state must be verified rather than assumed.
  - Per turn, in order: `Earlier turn K [outcome]`; the context that turn was itself sent with, verbatim, if any (an earlier handoff record or follow-up snapshot, so a chain of handoffs keeps its first instructions); `user:` and the prompt verbatim; `steer:` and each delivered steering message verbatim (undelivered steering never); one line per call of each committed, non-aborted reply in the format summarized continuations already use (`- tool=T state=S` with a changed path, exit code, shell status or refusal outcome, and for unknown calls the exact wording `this call started but how it ended was not recorded; it may have taken effect, verify before retrying`); and the fixed ending note for a turn that did not complete.
  - `Latest answer (turn K, outcome):` and that turn's answer verbatim, or a fixed note when none was recorded.
  - Prompts and steering are never dropped or cut. Delegate calls appear as tool lines like any other call. Delivered child notices are not part of continuations today ([0014](0014-delegation.md) gap), so they are not part of the record either.
- **Bound.** Record plus prompt and any labeled project guidance are checked against `--max-context-bytes` (default and maximum 262144) through the same check as a continuation, before the run is accepted or anything is sent. If it does not fit the handoff is refused with exit 1, the total, the limit and the size of each part (earlier prompts and steering, earlier context, tool record, latest answer, Callosum labels, new prompt, and labeled project guidance if present) and `nothing was sent`. Nothing is ever cut; the follow-up snapshot cap of 32768 bytes and its dropping do not apply.
- **The source is only read.** No row of conversation `ID` changes, apart from recovery decisions for its dead runs, which any durable prompt records. It stays listable, inspectable and resumable with its retained payloads. Before acceptance its dead unfinished runs are recovered and reported exactly as for a durable prompt, and its operations of unknown effect are reported on stderr with the continuation wording (`may have taken effect, verify before retrying`). The handoff never re-executes a tool.
- **Tools.** The new run is an agent run with all local tools, like any prompt, and records no grant ([ADR 0011](../adr/0011-trusted-agents.md); until then it had only the grant on the `handoff` command line). The record does not mention the source's legacy grants. `--retain-context` applies to the new run only. `--request-id` deduplicates like a prompt: resending the same handoff of the same conversation with the same prompt reports the original run and sends nothing; the same ID for any other input is refused.
- **Link.** The new conversation records the source durably. stderr shows `handoff_of=ID record_bytes=N` at acceptance; `history RUN_ID` shows `handoff_of=ID` and `snapshot_bytes=N` for the new conversation's runs and `handoff_of=none` elsewhere.

## Progress and failure

Before the first request stderr shows recoveries, `conversation=NEW run=RUN`, `handoff_of=`, and unknown effects of the source; progress, stop and failure then follow [0002](0002-agent-execution.md) for the new run. Every refusal below happens before acceptance, exits 1, says `nothing was sent` and records no conversation or run:

- unknown, ambiguous or other-workspace source; a source bound to another endpoint or upstream; a model change without an explicit request;
- a source whose records cannot be read (newer format, corrupt rows), naming the run;
- a source whose latest run is working, naming the run and `callosum steer RUN "message"`; a source whose owner lock is otherwise held by a live process (for example while it drains delegated runs); a source with delegated runs that have not settled;
- a record and prompt over the limit, with sizes;
- `--ephemeral`, which saves nothing and so cannot start a durable conversation from saved history.

`handoff` without a target or prompt is a usage error (exit 2). Cancelling before acceptance leaves nothing; after acceptance it behaves like any durable run.

## Acceptance cases

Real child processes, a temporary store and a scripted loopback Soma provider, gated where needed; no live model or timing sleeps.

- [x] **Headroom.** After four turns (a retained read of a 24 KB file with steering during the read, a retained write, a write killed after its effect and a final report), `resume --context` lists each turn's outcome, bytes, mode and unknown count; the bytes sum to the total; the next continuation sends exactly that total plus its prompt; no request is sent and no text is shown. Under `--max-context-bytes 1000` it reports `headroom=0`, says it is over the limit and names the handoff. Unknown IDs, a missing ID and work flags are refused.
- [x] **Dead end removed.** Under a 1000-byte cap, which the conversation exceeds even with its large result masked ([0032](0032-context-masking-and-recall.md)), `resume ID "msg"` is refused with zero requests, records no mask and names `resume --context` and `handoff`; `handoff ID "msg"` under a 4096-byte cap succeeds with one request within the cap. (Before 0032 the refusal was shown under 4096 bytes; that continuation is now sent with the result masked.)
- [x] **Record content, retention on and off.** The one request is one user message: the record, then the prompt. It holds the standing prompt and delivered steering verbatim, the confirmed read, `changed "src.txt"`, the unknown write with the exact wording and the ending note, and the latest answer; it holds neither the saved read result (stored in the retained case) nor arguments nor earlier answers. No handler from the source runs again. stderr shows `handoff_of=` with the record size and the unknown effect.
- [x] **History integrity.** Every row of every table present before the handoff is still present unchanged after it, and the source transcript is unchanged. The source can still be continued under the full cap and sends its retained read result. The new conversation is listed and `history` shows `handoff_of=` and `snapshot_bytes=`. After the source gained another turn, continuing the new conversation in a new process sends the stored record unchanged, then its first answer and the new prompt.
- [ ] **Tools.** A handoff offers all local tools without a flag; the record does not mention any legacy grant of the source.
- [x] **Refusals.** Over the limit (sizes in the message), unknown ID, other workspace, other model and `--ephemeral` exit 1 with zero requests and an unchanged listing; a missing prompt or target exits 2. A source blocked in a model request is refused naming its run and `steer`.
- [x] **Request-ID dedupe.** Resending a handoff (with a prefix of the source ID) reports the original run and sends nothing; the same ID for another prompt, a continuation or a new prompt is refused.
- [x] **Store.** The record matches its fixed format exactly for a retained, steered, cancelled run and a later turn, without reply text, arguments, results, the partial answer or undelivered steering, and its sizes account for every part; a handoff of a handoff quotes the earlier record; a held source lock and an unsettled delegated child are refused with nothing recorded; request targets deduplicate; a version 6 store migrates without changing data.

## Non-goals

- In-place checkpoints and compaction ([0011](0011-context-management.md) measured compaction as more expensive for cached upstreams). Automatic masking with recall at the cap came later, in [0032](0032-context-masking-and-recall.md).
- A model-written summary or any extra paid model request.
- Keeping the N most recent turns verbatim, choosing turns or editing the record.
- Token-based accounting; the cap stays a byte count.
- Terminal UI integration, a `/context` or `/handoff` command, or picking the conversation from a list.
- Rebuilding delivered child notices into the record or into continuations.

## Decisions

The consequential choices were resolved by the user's direction for this gap: explicit commands only, no automatic compaction, no model-written summary, no paid extra calls and no silent truncation. Choices the direction left open:

1. **A flag on `resume`.** `resume --context ID` sits with the other offline `resume` forms and mirrors `history --path PATH`. It takes only `--max-context-bytes`.
2. **Snapshot storage for the record.** The record is stored in the same transcript-side table as follow-up snapshots. It is not tied to side runs: continuation already sends any run's stored snapshot before its prompt, so the new conversation resends the record byte for byte without new reconstruction code.
3. **The link lives on the conversation** (`conversations.handoff_of`, migration 7), since a handoff is a property of the new conversation; request deduplication reads it to recognise a resent handoff.
4. **Same binding by default.** Another endpoint or upstream is refused. Only an explicit model choice on the handoff can switch models ([0027](0027-configuration-and-model-selection.md)); settings defaults never redirect saved prompts.
5. **The source's lock is held during acceptance.** It serializes the handoff against a new run of the source, and a held lock means a live owner: a running turn, or a finished root still draining its children.
6. **Earlier context is quoted.** A turn that was sent with a handoff record or follow-up snapshot has it quoted verbatim, so a chain of handoffs never loses the first standing instructions. Its size is reported separately.
7. **Notices of terminal parents.** Notices that a terminal parent never received stay undelivered for good; they do not block a handoff (refusing would be a permanent dead end), and like continuations the record does not carry them.

Proof: [CLI headroom, dead end, record content with retention on and off, integrity, agent-run tools, refusals, live source and dedupe](../../cmd/callosum/handoff_test.go); [continuation and handoff as agent runs through the runtime directly](../../internal/runtime/workspace_test.go) (`TestContinuationAndHandoffAreAgentRuns`); [over-limit continuation guidance](../../cmd/callosum/recovery_test.go) (`TestContinuationRefusals`); [record format, omissions, sizes, chained handoffs, held and delegating sources, request targets and migration of a version 6 store](../../internal/history/handoff_test.go).
