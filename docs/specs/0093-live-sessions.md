# 0093 — Steer, queue or ask aside during live work

**Status:** Accepted · M8 · [#27](https://github.com/cheetahbyte/project-callosum/issues/27)

While a chat's run is working, a correction, a later task and a question each go to the right place without interrupting the work. On Mac, **Enter** steers the active run, **Option+Enter** queues the next message, and **`/side QUESTION`** opens a separate side chat that knows what the work is doing.

This reuses [side questions](0012-side-questions.md) and [contextual follow-ups and steering](0013-follow-ups-and-steering.md). The runtime owns every delivery, including when no client is connected ([background chats](0085-background-chats.md), [ADR 0019](../adr/0019-background-chats.md)). The conversation keeps one writer at a time ([execution ownership](../adr/0003-execution-ownership.md)).

## Current state at `bd8a336`

- In the desktop, Enter during a live reply already steers through `POST /v1/runs/{id}/steer` ([app.go](../../apps/desktop/app.go) `submit`, [composer.go](../../apps/desktop/composer.go)). Option+Enter has no binding. Skills and attachments are refused while a reply is live.
- A hosted start for a busy conversation is refused with `conversation_busy`, never queued ([wire.go](../../internal/hosted/wire/wire.go)). The only continuation queue holds pending continuations in memory, for assistant coding chats ([assistant_chat_work_control.go](../../internal/runtime/assistant_chat_work_control.go)). It does not survive a restart.
- Hosts can start `ask_during` and `follow_up_during` side runs. Their run routes do not serve side runs (`unknown_run`), so a client cannot stream, reopen or continue a side chat.

## What the user sees

| Input while a run is live | Result |
| --- | --- |
| Enter | Steering for that run, shown under its turn as *pending*, then *delivered* ([0013](0013-follow-ups-and-steering.md#steering)). |
| Option+Enter | A queued message, shown under the live turn with **Edit** and **Discard**. **Send now** appears only on the first held item when no writer is active. |
| `/side` | Open a focused Side chat tab in the right pane. The empty state explains that the main chat continues. Opening the tab alone starts no work. |
| `/side QUESTION` (Enter or Option+Enter) | Ask immediately in the right pane. Each pane keeps its own composer and transcript. The parent conversation and its work stay unchanged. |

When no run is live and the queue is empty, Enter and Option+Enter send an ordinary message. `/side` is refused with a hint to send normally, and nothing is recorded. Shift+Enter still inserts a newline.

## Queue

- **Durable and runtime-owned.** The runtime stores an accepted queued message with the conversation and the live run it waits for. The message is idempotent per client request ID. Closing the app or disconnecting does not affect delivery. On restart, recover the queue and check the recorded predecessor outcome before dispatch. An uncertain outcome holds the queue.
- **One writer.** Queued messages wait in acceptance order. When the awaited run **completes**, the runtime starts the first message as the conversation's next turn. The start and the change from *queued* to *started* commit in one transaction, so a message starts at most once. The next queued message waits for the new run. No other start for the conversation can take its place: a manual send while messages are queued is refused with a hint to queue it or use **Send now**.
- **Non-success holds the queue.** If the awaited run is cancelled, fails, reaches a limit or is interrupted, nothing starts. The queue is shown as *held* with the reason. **Send now** starts the first message after normal recovery and admission checks. **Discard** drops it and leaves remaining messages held. Nothing replays automatically.
- **Edit and Discard** apply only to a message that is still queued. If the message started in the meantime, the client shows the started turn instead.
- **Cleanup.** A conversation with queued or held messages counts as queued work for its checkout. [Workspace cleanup](0091-workspace-cleanup.md#no-lost-work) blocks on it. Starting a queued message rechecks the checkout and either starts before retirement or is refused as retired. A retired checkout is never replaced by another one.
- **Visible outcome.** Each queued message records *queued*, *held*, *started* with its run, or *discarded*. These states survive a reload.

## Side chat

- **Opening.** `/side QUESTION` is a [0013 contextual follow-up](0013-follow-ups-and-steering.md#contextual-follow-up) of the live run. It gets a new conversation linked by `side_of` and `side_kind=follow_up`, uses the parent's workspace, model binding and agent, and stores a payload-free snapshot capped at 32768 bytes.
- **Multi-turn.** Later messages in the side chat continue the side conversation and rebuild the same snapshot. They see the side chat's own turns, never newer parent progress. Opening a new `/side` takes a fresh snapshot.
- **Isolation.** The side chat has no tools and never takes the parent's lock, steers it or writes to its conversation. Its messages never enter later parent turns.
- **Clients.** The runtime serves side conversations to clients: stream, reopen after reload and list them under their parent. Side runs remain excluded from the parent's queue and steering. Active side runs still block checkout retirement.
- **Cancellation.** Stopping a side reply cancels only that side run ([0012](0012-side-questions.md#contract)).

## Failure and races

- If the run finishes between keypress and acceptance, steering is refused as in 0013 (`the run is finishing`). The client keeps the draft and refreshes the available actions. Steering is never converted into a queued message silently. A queued message accepted in that window waits for the run's outcome as usual.
- Refusals record nothing and keep the draft: no live run for `/side`, an empty message, text over 16384 bytes, or attachments and skills in a queued message.
- A lost response is resent with the same request ID and reports the original record.

## Acceptance checks

Use direct runtime tests with a gated loopback provider and no client, then the same flows in the desktop app with real key events.

1. While run A is blocked in a request, steer it and queue Q1 and Q2. Close every client. Release A: steering is delivered in A, Q1 starts once as run B after A completes, and Q2 starts once after B completes. Reopen and verify all states. Resending each request ID creates nothing.
2. Queue Q1, then cancel A. Separately, kill the runtime during A. Nothing starts, Q1 shows as *held* after reload, and **Send now** starts it once.
3. Make a manual send while Q1 is queued. It is refused. Edit and discard a queued message. Edit a message that has already started: the client shows its run instead.
4. With Q1 queued or held, the [0091](0091-workspace-cleanup.md) eligibility check reports queued work and makes no change.
5. While A is blocked, `/side` asks a question and then a follow-up in the side chat. Both requests contain the snapshot and offer no tools. The parent's requests, transcript and outcome never contain them. A completes unchanged. After a reload, both chats are intact and linked.
6. With no live run and an empty queue, Option+Enter sends one ordinary message. Separately try `/side` with no live run, attachments in a queued message and steering refused as finishing: nothing is recorded and the draft remains.

## Non-goals

- Interpreting ordinary text as steering, a queued message or a side question.
- Interrupting an in-flight request or tool.
- Queued attachments, skills or per-message model changes.
- Tools in side chats.
- Live parent progress inside an open side chat.
- Key bindings for iPhone, Android or the terminal. The runtime API remains available to them.

## Decision

Side chats remain tool-free across turns so they cannot race the parent’s writes. A held queue requires explicit release: a task such as “open the PR” assumes previous work succeeded.
